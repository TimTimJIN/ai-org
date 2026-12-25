"""External issuer tests with temporary data and an offline signing key."""
import asyncio
import copy
import hashlib
import json
import httpx
import time
from unittest.mock import AsyncMock, patch

import jwt
from cryptography.hazmat.primitives.asymmetric import rsa
from starlette.testclient import TestClient

from auth0_owner import OwnerVerifier
from server import build_app
from test_mcp import Fixture


class OwnerTests(Fixture):
    def setUp(self):
        super().setUp()
        self.owner = "google-oauth2|1234567890"
        self.config["auth0"] = {
            "domain": "test.invalid.auth0.com", "client_id": "only-this-client",
            "owner_hash": hashlib.sha256(self.owner.encode()).hexdigest(),
            "local_client": "alpha", "scopes": ["cases:read"]}
        self.verifier = OwnerVerifier(self.config)
        with patch("auth0_owner.OwnerVerifier", return_value=self.verifier):
            self.external, self.shared, self.legacy = build_app(self.config, start_worker=False)
        self.key = rsa.generate_private_key(public_exponent=65537, key_size=2048)
        self.verifier.signing_key = AsyncMock(return_value=self.key.public_key())

    def issue(self, **changes):
        now = int(time.time())
        claims = dict(sub=self.owner, iat=now, exp=now + 300, iss=self.verifier.issuer,
                      aud=self.verifier.resource, scope="cases:read", azp=self.verifier.client)
        claims.update(changes)
        return jwt.encode(claims, self.key, algorithm="RS256", headers={"kid": "fake"})

    def test_pinned_permissions(self):
        result = asyncio.run(self.verifier.verify_token(self.issue(scope="cases:read pc:run cases:write")))
        self.assertEqual(result.scopes, ["cases:read"])
        self.assertEqual(result.subject, "alpha")
        self.assertEqual(result.client_id, "alpha")
        for delta in [dict(iss="https://other.invalid/"), dict(aud="urn:other"), dict(exp=1),
                      dict(azp="other"), dict(client_id="other"), dict(sub="google-oauth2|99999999"),
                      dict(scope="pc:run"), dict(scope=["cases:read"])]:
            with self.subTest(delta=delta):
                self.assertIsNone(asyncio.run(self.verifier.verify_token(self.issue(**delta))))

    def test_key_cache_and_network_error(self):
        verifier = OwnerVerifier(self.config)
        jwk = json.loads(jwt.algorithms.RSAAlgorithm.to_jwk(self.key.public_key()))
        jwk.update(use="sig", kid="fake", alg="RS256")
        calls = []

        def reply(request):
            calls.append(str(request.url))
            return httpx.Response(200, json={"keys": [jwk]})

        async def check():
            client = httpx.AsyncClient(transport=httpx.MockTransport(reply))
            with patch("auth0_owner.httpx.AsyncClient", return_value=client):
                self.assertIsNotNone(await verifier.verify_token(self.issue()))
                self.assertIsNotNone(await verifier.verify_token(self.issue()))
            self.assertEqual(calls, [verifier.issuer + ".well-known/jwks.json"])
            verifier.expires = verifier.retry = 0
            with patch("auth0_owner.httpx.AsyncClient", side_effect=httpx.ConnectError("offline")):
                self.assertIsNone(await verifier.verify_token(self.issue()))
            self.assertIsNone(await verifier.verify_token(self.issue()))

        asyncio.run(check())

    def test_configuration_fails_closed(self):
        for change in [dict(scopes=["pc:run"]), dict(domain="attacker.invalid"),
                       dict(local_client="missing"), dict(owner_hash=""), dict(scopes=[])]:
            config = copy.deepcopy(self.config)
            config["auth0"].update(change)
            with self.assertRaises(ValueError):
                OwnerVerifier(config)
        self.config["clients"]["alpha"]["enabled"] = False
        with self.assertRaises(ValueError):
            OwnerVerifier(self.config)

    def test_external_mcp(self):
        with TestClient(self.external, base_url=self.config["public_url"]) as client:
            legacy = client.get("/.well-known/oauth-protected-resource/mcp").json()
            self.assertEqual(legacy["resource"], self.legacy.resource)
            self.assertEqual(client.get("/.well-known/oauth-authorization-server").status_code, 200)
            meta = client.get("/.well-known/oauth-protected-resource/mobile/mcp").json()
            self.assertEqual(meta["authorization_servers"], [self.verifier.issuer])
            self.assertEqual(meta["scopes_supported"], ["cases:read"])
            body = {"jsonrpc": "2.0", "id": 1, "method": "tools/call",
                    "params": {"name": "list_cases", "arguments": {"project_id": "alpha"}}}
            headers = {"accept": "application/json, text/event-stream"}
            self.assertEqual(client.post("/mobile/mcp", json=body, headers=headers).status_code, 401)
            headers["authorization"] = "Bearer " + self.issue(exp=1)
            self.assertEqual(client.post("/mobile/mcp", json=body, headers=headers).status_code, 401)
            headers["authorization"] = "Bearer " + self.issue()
            self.assertEqual(client.post("/mcp", json=body, headers=headers).status_code, 401)
            self.assertEqual(client.post("/mobile/mcp", json=body,
                                         headers={**headers, "authorization": "Bearer legacy-only"}).status_code, 401)
            response = client.post("/mobile/mcp", json=body, headers=headers)
            self.assertEqual(response.status_code, 200)
            self.assertIn(self.case, response.text)
            body["params"]["arguments"]["project_id"] = "beta"
            result = client.post("/mobile/mcp", json=body, headers=headers).json()
            self.assertTrue(result["result"]["isError"])
            self.assertNotIn(self.case, str(result))

    def test_dual_pc_consent(self):
        from oauth import SCOPES, PC_SCOPE
        self.config["clients"].pop("beta")
        self.config["pc"] = {"client": "alpha", "operations": ["excel"]}
        scopes = [*SCOPES, PC_SCOPE]
        self.config["clients"]["alpha"]["scopes"] = scopes
        with patch("auth0_owner.OwnerVerifier", return_value=self.verifier):
            app, service, legacy = build_app(self.config, start_worker=False)
        with service.state.connect() as db:
            approved = legacy.issue(db, "alpha", "alpha", scopes, "yes", pc_operations=["excel"])
            denied = legacy.issue(db, "alpha", "alpha", scopes, "no")
        with TestClient(app, base_url=self.config["public_url"]) as client:
            def send(path, token, method, **params):
                headers = {"accept": "application/json, text/event-stream",
                           "authorization": "Bearer " + token}
                return client.post(path, headers=headers, json={
                    "jsonrpc": "2.0", "id": 1, "method": method, "params": params})
            mobile = self.issue(scope="cases:read pc:run")
            self.assertEqual(send("/mobile/mcp", approved.access_token, "tools/list").status_code, 401)
            self.assertNotIn("request_pc_task", send("/mobile/mcp", mobile, "tools/list").text)
            self.assertIn("request_pc_task", send("/mcp", approved.access_token, "tools/list").text)
            params = dict(name="request_pc_task", arguments=dict(project_id="alpha", case_id=self.case,
                          operation="excel", task='[["test"]]', request_key="local-consent"))
            for path, token in [("/mobile/mcp", mobile), ("/mcp", denied.access_token)]:
                self.assertTrue(send(path, token, "tools/call", **params).json()["result"]["isError"])
            self.assertIn("job_id", send("/mcp", approved.access_token, "tools/call", **params).text)

    def test_remote_one_job(self):
        from oauth import SCOPES, PC_SCOPE
        import remote_pc
        import pc_tasks
        self.config["clients"].pop("beta")
        self.config["remote_only"] = True
        self.config["pc"] = {"client": "alpha", "operations": ["excel"], "remote_approval": True}
        self.config["clients"]["alpha"]["scopes"] = [*SCOPES, PC_SCOPE]
        self.config["auth0"]["scopes"] = list(SCOPES)
        verifier = OwnerVerifier(self.config)
        verifier.signing_key = self.verifier.signing_key
        with patch("auth0_owner.OwnerVerifier", return_value=verifier):
            app, service, legacy = build_app(self.config, start_worker=False)
        token = self.issue(scope=" ".join(SCOPES))
        args = dict(project_id="alpha", case_id=self.case, operation="excel", task='[["test"]]', request_key="one")
        with TestClient(app, base_url=self.config["public_url"]) as client:
            self.assertEqual(client.post("/mcp").status_code, 404)
            self.assertEqual(client.get("/authorize").status_code, 404)
            self.assertEqual(client.get("/health").status_code, 200)
            def call(**changes):
                headers = {"accept": "application/json, text/event-stream", "authorization": "Bearer " + token}
                return client.post("/mobile/mcp", headers=headers, json={
                    "jsonrpc": "2.0", "id": 1, "method": "tools/call",
                    "params": {"name": "request_pc_task", "arguments": {**args, **changes}}}).json()["result"]
            for bad in (dict(project_id="beta"), dict(operation="browser", task="python"),
                        dict(operation="shell"), dict(task="text"), dict(case_id="bad")):
                self.assertTrue(call(**bad)["isError"])
            result = call()
            self.assertFalse(result["isError"], result)
            def payload(reply):
                return json.loads(reply["content"][0]["text"])
            code = payload(result)["code"]
            self.assertEqual(payload(call())["code"], code)
            self.assertTrue(call(task='[["different"]]')["isError"])
            with service.state.connect() as db:
                self.assertFalse(db.execute("SELECT 1 FROM jobs").fetchone())
                reviewed = remote_pc.pending(service, db, code)
            with self.assertRaises(ValueError):
                remote_pc.approve(service, code, {})
            with patch("remote_pc.time.time", return_value=time.time()+310), self.assertRaises(ValueError):
                remote_pc.approve(service, code, reviewed)
            job = remote_pc.approve(service, code, reviewed)["job_id"]
            with self.assertRaises(ValueError):
                remote_pc.approve(service, code, reviewed)
            self.assertEqual(payload(call())["job_id"], job)
            with service.state.connect() as db:
                row = dict(db.execute("SELECT * FROM jobs WHERE id=?", (job,)).fetchone())
                self.assertTrue(pc_tasks.authorized(db, self.config, row))
                for bad in (dict(task="other"), dict(profile="pc:browser"), dict(id="other")):
                    self.assertFalse(pc_tasks.authorized(db, self.config, {**row, **bad}))
                with patch("remote_pc.time.time", return_value=time.time()+3700):
                    self.assertFalse(pc_tasks.authorized(db, self.config, row))
                changed = copy.deepcopy(self.config)
                changed["auth0"]["owner_hash"] = "0" * 64
                self.assertFalse(pc_tasks.authorized(db, changed, row))
            service.run_job(row)
            with service.state.connect() as db:
                self.assertEqual(db.execute("SELECT status FROM jobs WHERE id=?", (job,)).fetchone()[0], "completed")
            code = payload(call(request_key="revoke"))["code"]
            with service.state.connect() as db:
                reviewed = remote_pc.pending(service, db, code)
            job = remote_pc.approve(service, code, reviewed)["job_id"]
            with service.state.connect() as db:
                row = dict(db.execute("SELECT * FROM jobs WHERE id=?", (job,)).fetchone())
            legacy.revoke_client("alpha")
            with service.state.connect() as db:
                self.assertFalse(pc_tasks.authorized(db, self.config, row))
                self.assertEqual(db.execute("SELECT status FROM jobs WHERE id=?", (job,)).fetchone()[0], "cancelled")
