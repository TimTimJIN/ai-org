"""Offline end-to-end checks. No external requests, real seeds or real cases."""
import base64
import json
import os
import secrets
import time
import unittest
from unittest.mock import AsyncMock, patch

from cryptography.hazmat.primitives import hashes
from cryptography.hazmat.primitives.asymmetric import padding
from mcp.server.auth.provider import AccessToken
from starlette.testclient import TestClient
from server import build_app
from test_mcp import Fixture
from oauth import SCOPES, PC_SCOPE
import approval
import remote_pc
from storage import digest


@unittest.skipUnless(os.name == "nt", "Windows DPAPI")
class ApprovalTests(Fixture):
    def setUp(self):
        super().setUp()
        c = self.config
        c["remote_only"] = True
        c["clients"].pop("beta")
        c["pc"] = dict(client="alpha", operations=["excel"], remote_approval=True, authenticator=True)
        c["clients"]["alpha"]["scopes"] = [*SCOPES, PC_SCOPE]
        c["auth0"] = dict(domain="x.invalid.auth0.com", client_id="demo-client",
                          local_client="alpha", scopes=list(SCOPES), owner_hash="a"*64)
        approval.initialize(self.state.directory)
        self.factor = approval.Factor(self.service)
        self.seed = secrets.token_bytes(20)
        self.factor.seed.write_bytes(approval.protect(json.dumps(dict(binding=remote_pc.binding(c),
            seed=base64.b32encode(self.seed).decode(), step=-1)).encode()))
        self.bearer = AccessToken(token="fixture", client_id="alpha", subject="alpha", scopes=list(SCOPES),
            resource=c["public_url"]+"/mobile/mcp", expires_at=int(time.time())+3600)
        for method in ("verify_token", "load_access_token"):
            self.enterContext(patch("auth0_owner.OwnerVerifier."+method, AsyncMock(return_value=self.bearer)))
        app, self.service, _ = build_app(c, start_worker=False)
        self.client = self.enterContext(TestClient(app, base_url=c["public_url"]))
        self.args = dict(project_id="alpha", case_id=self.case, operation="excel", task='[["監査"]]', request_key="sample")

    def rpc(self, method, **kwargs):
        res = self.client.post("/mobile/mcp", json={"jsonrpc":"2.0","id":1,"method":method,"params":kwargs},
            headers={"accept":"application/json, text/event-stream","authorization":"Bearer fixture"})
        self.assertEqual(res.status_code, 200)
        return res.json()["result"]

    def tool(self, name, **kwargs):
        return self.rpc("tools/call", name=name, arguments=kwargs)

    def prepare(self):
        result = self.tool("request_pc_task", **self.args)
        self.assertFalse(result["isError"], result)
        return result["_meta"]["review"]

    def proof(self, text, wrong=False):
        otp = approval.TOTP(self.seed,6,hashes.SHA1(),30).generate(int(time.time())).decode()
        msg = json.dumps(dict(code=text.split("\n")[3],hash=digest(text),otp="invalid" if wrong else otp))
        return base64.b64encode(self.factor.key.public_key().encrypt(msg.encode(),
            padding.OAEP(mgf=padding.MGF1(hashes.SHA256()),algorithm=hashes.SHA256(),label=None))).decode()

    def test_widget(self):
        tools = {x["name"]: x for x in self.rpc("tools/list")["tools"]}
        self.assertEqual(tools["confirm_sealed_request"]["_meta"]["ui"]["visibility"],["app"])
        uri = tools["request_pc_task"]["_meta"]["ui"]["resourceUri"]
        page = self.rpc("resources/read",uri=uri)["contents"][0]
        self.assertEqual(page["mimeType"],"text/html;profile=mcp-app")
        self.assertIn(self.factor.public,page["text"])
        self.assertNotIn(base64.b32encode(self.seed).decode(),page["text"])
        text = self.prepare()
        packet = self.proof(text)
        response = self.tool("confirm_sealed_request",sealed=packet)
        self.assertIn("queued",str(response))
        self.assertNotIn(packet,str(response))
        self.assertIn("denied",str(self.tool("confirm_sealed_request",sealed=packet)))
        with self.state.connect() as db:
            rows = db.execute("SELECT * FROM jobs").fetchall()
            self.assertEqual(len(rows),1)
        self.service.run_job(dict(rows[0]))
        with self.state.connect() as db:
            self.assertEqual(db.execute("SELECT status FROM jobs").fetchone()[0],"completed")
        self.assertIn("job_id",str(self.tool("request_pc_task", **self.args)))

    def test_limits(self):
        text = self.prepare()
        good = self.proof(text)
        for bad in (self.proof(text+"!"),self.proof(text,True),"", "1"*512, "x"):
            self.assertEqual(self.factor.submit(self.bearer,bad)["status"],"denied")
        self.assertEqual(approval.Factor(self.service).submit(self.bearer,good)["status"],"locked")
        with self.state.connect() as db:
            self.assertFalse(db.execute("SELECT 1 FROM jobs").fetchone())
            self.assertNotIn(good,str([tuple(r) for r in db.execute("SELECT * FROM audit")]))

    def test_research_and_expiry(self):
        result=self.tool("request_research",project_id="alpha",case_id=self.case,task="offline",request_key="new")
        self.assertIn("pending_approval",str(result))
        text=self.prepare()
        with self.state.connect() as db:
            self.assertFalse(db.execute("SELECT 1 FROM jobs").fetchone())
            db.execute("UPDATE oauth SET expires=0 WHERE kind='pc_pending'")
        self.assertEqual(self.factor.submit(self.bearer,self.proof(text))["status"],"denied")

    def test_disabled_and_wrong_owner(self):
        text=self.prepare()
        packet=self.proof(text)
        self.assertEqual(self.factor.submit(self.token,packet)["status"],"denied")
        self.factor.seed.unlink()
        self.assertEqual(self.factor.submit(self.bearer,packet)["status"],"denied")
        self.assertIn("pending_local_approval",str(self.tool("request_pc_task",**self.args)))

    def test_one_time_across_jobs(self):
        first = self.prepare()
        self.args["request_key"] = "another"
        second = self.prepare()
        with patch("approval.time.time", return_value=time.time()):
            self.assertEqual(self.factor.submit(self.bearer,self.proof(first))["status"],"queued")
            self.assertEqual(self.factor.submit(self.bearer,self.proof(second))["status"],"denied")
        with self.state.connect() as db:
            self.assertEqual(db.execute("SELECT COUNT(*) FROM jobs").fetchone()[0],1)

    def test_wrong_subject_and_local_fallback(self):
        text=self.prepare()
        other=self.bearer.model_copy(update={"subject":"foreign"})
        self.assertEqual(self.factor.submit(other,self.proof(text))["status"],"denied")
        code=text.split("\n")[3]
        with self.state.connect() as db:
            record=remote_pc.pending(self.service,db,code)
        self.assertEqual(remote_pc.approve(self.service,code,record)["status"],"queued")
        self.assertEqual(self.factor.submit(self.bearer,self.proof(text))["status"],"denied")
