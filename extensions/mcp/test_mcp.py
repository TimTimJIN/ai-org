"""No API calls. Real HTTP/OAuth/MCP + isolated filesystem and research adapter tests."""
import asyncio
import base64
from hashlib import sha256
import json
from pathlib import Path
import secrets
import socket
import tempfile
import threading
import time
import unittest
from unittest.mock import patch
from urllib.parse import parse_qs, urlsplit

import httpx
import uvicorn
from mcp import ClientSession
from mcp.client.streamable_http import streamable_http_client
from mcp.server.auth.provider import AccessToken, TokenError
from server import build_app, load_config
from oauth import SCOPES
from storage import digest
from service import Denied
from session import Session
from relay import CHATGPT, CLAUDE_CHAT


class Fixture(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        (self.root / "cases").mkdir()
        self.config = {"data": str(self.root), "state": str(self.root / "private"),
                       "public_url": "http://127.0.0.1:8766", "port": 8766,
                       "projects": {"alpha": {"profiles": ["claude"]}, "beta": {"profiles": ["claude"]}},
                       "profiles": {"claude": {"enabled": True, "author": {"mode": "claude-cli"},
                                                "reviewer": {"mode": "claude-cli"}}},
                       "clients": {name: {"project": name, "enabled": True, "scopes": SCOPES,
                                           "redirect_uris": ["https://chatgpt.com/connector_platform_oauth_redirect"]}
                                   for name in ("alpha", "beta")}}
        self.app, self.service, self.auth = build_app(self.config, start_worker=False)
        self.state = self.service.state
        self.case = self.service.store.create("Example", "Research", "Review approved")["id"]
        self.token = AccessToken(token="test-only", client_id="alpha", subject="alpha", scopes=SCOPES,
                                 resource=self.auth.resource)
        with self.state.connect() as db:
            db.execute("INSERT INTO cases VALUES(?,?)", (self.case, "alpha"))

    def call(self, action, **args):
        return self.service.call(self.token, "alpha", action, args)


class ServiceTests(Fixture):
    def test_transaction_preserves_frozen_oauth_error_and_rolls_back(self):
        error = TokenError("invalid_grant", "Already consumed")
        with self.assertRaises(TokenError) as caught:
            with self.state.connect() as db:
                db.execute("INSERT INTO cases VALUES(?,?)", ("rollback-test", "alpha"))
                raise error
        self.assertIs(caught.exception, error)
        with self.state.connect() as db:
            self.assertIsNone(db.execute("SELECT 1 FROM cases WHERE case_id='rollback-test'").fetchone())

    def test_local_stop_cannot_be_resumed_remotely(self):
        from case_editing import CaseEditing
        editing = CaseEditing(self.service.store, self.case)
        control = editing.request_pause()
        self.call("pause_case", case_id=self.case)
        with self.assertRaises(ValueError):
            self.call("resume_case", case_id=self.case, request_id=control["request_id"], direction="Remote")

    def test_queued_job_cancelled_after_local_stop_cycle_or_revoke(self):
        from case_editing import CaseEditing
        job_id = self.call("request_research", case_id=self.case, task="test", profile="claude", request_key="old")["job_id"]
        editing = CaseEditing(self.service.store, self.case)
        stop = editing.request_pause()
        editing.resume(stop["request_id"], "Local policy")
        with self.state.connect() as db:
            job = dict(db.execute("SELECT * FROM jobs WHERE id=?", (job_id,)).fetchone())
        self.service.run_job(job, lambda: self.fail("Stale job executed"))
        self.assertEqual(self.call("get_job", job_id=job_id)["status"], "cancelled")
        new_id = self.call("request_research", case_id=self.case, task="test", profile="claude", request_key="new")["job_id"]
        self.auth.revoke_client("alpha")
        self.assertEqual(self.call("get_job", job_id=new_id)["status"], "cancelled")

    def test_remote_resume_preserves_local_policy(self):
        from case_editing import CaseEditing
        editing = CaseEditing(self.service.store, self.case)
        local = editing.request_pause()
        editing.resume(local["request_id"], "Preserve this local policy")
        remote = self.call("pause_case", case_id=self.case)
        self.call("resume_case", case_id=self.case, request_id=remote["request_id"], direction="Remote addition")
        self.assertIn("Preserve this local policy", editing.control_view()["direction"])

    def test_cross_project_rejected(self):
        with self.assertRaises(Denied):
            self.service.call(self.token, "beta", "list_cases", {})
        beta = self.token.model_copy(update={"subject": "beta", "client_id": "beta"})
        with self.assertRaises(ValueError):
            self.service.call(beta, "beta", "get_progress", {"case_id": self.case})
        self.assertEqual(self.service.call(beta, "beta", "list_cases", {})["cases"], [])

    def test_no_auth_or_scope(self):
        for token in (None, self.token.model_copy(update={"scopes": []})):
            with self.assertRaises(Denied):
                self.service.call(token, "alpha", "list_cases", {})

    def test_case_registration_idempotent_and_not_execution(self):
        args = dict(title="New", objective="Research", acceptance="Sources", request_key="registration-1")
        first = self.call("register_case", **args)
        self.assertEqual(first, self.call("register_case", **args))
        self.assertFalse(self.service.store.folder("case-" + first["draft_id"]).exists())
        self.assertEqual(len(list(self.service.store.inbox.glob("*.json"))), 1)
        with self.assertRaises(ValueError):
            self.call("register_case", **{**args, "title": "Changed"})

    def test_research_idempotent_and_busy(self):
        args = dict(case_id=self.case, task="Compare", profile="claude", request_key="job-1")
        first = self.call("request_research", **args)
        self.assertEqual(first, self.call("request_research", **args))
        with self.assertRaises(ValueError):
            self.call("request_research", **{**args, "request_key": "job-2"})
        self.assertEqual(self.call("get_job", job_id=first["job_id"])["status"], "queued")

    def test_unconfigured_paid_profile_rejected(self):
        with self.assertRaises(ValueError):
            self.call("request_research", case_id=self.case, task="Compare", profile="gemini", request_key="x")

    def test_pause_resume_no_job_resend(self):
        job = self.call("request_research", case_id=self.case, task="Compare", profile="claude", request_key="x")
        pause = self.call("pause_case", case_id=self.case)
        self.assertEqual(pause, self.call("pause_case", case_id=self.case))
        self.assertEqual(self.call("get_job", job_id=job["job_id"])["status"], "cancelled")
        with self.assertRaises(ValueError):
            self.call("resume_case", case_id=self.case, request_id="stale", direction="New")
        self.call("resume_case", case_id=self.case, request_id=pause["request_id"], direction="New")
        self.assertEqual(self.call("get_job", job_id=job["job_id"])["status"], "cancelled")

    def test_resume_requires_owner_ack(self):
        token = self.root / "owner.token"
        session = Session(self.case, self.service.store)
        session.start("Test owner", token)
        pause = self.call("pause_case", case_id=self.case)
        with self.assertRaises(ValueError):
            self.call("resume_case", case_id=self.case, request_id=pause["request_id"], direction="New")
        session.pause_ack(token)
        session.finish(token, status_unchanged=True)

    def test_artifact_only_published_and_hash_checked(self):
        folder = self.service.store.folder(self.case)
        (folder / "outputs" / "memo.txt").write_text("hello", encoding="utf-8")
        self.assertEqual(self.call("list_artifacts", case_id=self.case)["artifacts"], [])
        with self.state.connect() as db:
            identifier = self.service.publish(db, "alpha", self.case, "memo.txt")
        result = self.call("get_artifact", artifact_id=identifier, offset=0)
        self.assertEqual(base64.b64decode(result["data"]), b"hello")
        self.assertIsNone(result["next_offset"])
        (folder / "outputs" / "memo.txt").write_text("changed", encoding="utf-8")
        with self.assertRaises(ValueError):
            self.call("get_artifact", artifact_id=identifier, offset=0)

    def test_traversal_and_stream_names_rejected(self):
        for name in ("../TASK.json", "..\\TASK.json", "C:\\secret", "x:stream", ".token"):
            with self.assertRaises(ValueError):
                self.service.output_path(self.service.store.folder(self.case), name)

    def test_audit_no_input_or_tokens(self):
        self.call("register_case", title="secret-title", objective="private-task", acceptance="", request_key="key")
        with self.state.connect() as db:
            raw = json.dumps([dict(r) for r in db.execute("SELECT * FROM audit")])
            with self.assertRaises(Exception):
                db.execute("UPDATE audit SET actor='changed'")
        for forbidden in ("secret-title", "private-task", "test-only"):
            self.assertNotIn(forbidden, raw)
        self.assertGreater(self.state.verify_audit()["events"], 0)

    def test_audit_archive_keeps_chain_and_append_only(self):
        self.call("list_cases")
        before = self.state.verify_audit()
        archived = self.state.archive_audit()
        self.assertEqual(archived["archived"], before["events"])
        self.assertEqual(self.state.verify_audit()["head"], before["head"])
        self.call("list_cases")
        after = self.state.verify_audit()
        self.assertEqual(after["events"], before["events"] + 2)
        self.assertEqual(after["segments"], 1)
        with self.state.connect() as db:
            with self.assertRaises(Exception):
                db.execute("DELETE FROM audit")

    def test_online_audit_rotation_never_stops_authenticated_work(self):
        self.state.ROTATE_AFTER = 3
        for _ in range(6):
            self.call("list_cases")
        result = self.state.verify_audit()
        self.assertEqual(result["events"], 12)
        self.assertGreaterEqual(result["segments"], 3)

    def test_status_text_is_opt_in_and_existing_notes_preserved(self):
        status = self.service.store.folder(self.case) / "STATUS.md"
        status.write_text("private internal note", encoding="utf-8")
        self.assertNotIn("private internal note", str(self.call("get_progress", case_id=self.case)))
        self.config["projects"]["alpha"]["share_status_text"] = True
        self.assertIn("private internal note", str(self.call("get_progress", case_id=self.case)))

    def test_registration_and_daily_research_quotas(self):
        self.config["projects"]["alpha"]["max_jobs_per_day"] = 0
        with self.assertRaises(ValueError):
            self.call("request_research", case_id=self.case, task="Compare", profile="claude", request_key="quota")

    def test_init_rejects_nonempty_directory_before_acl_change(self):
        from manage import main
        from unittest.mock import patch
        with patch("manage.protect", side_effect=AssertionError("Must not alter existing directory ACL")):
            with self.assertRaises(ValueError):
                main(["--config", str(self.root / "new-config.json"), "init", "--data", str(self.root)])

    def test_artifact_publish_is_idempotent(self):
        folder = self.service.store.folder(self.case)
        (folder / "outputs" / "memo.txt").write_text("hello", encoding="utf-8")
        with self.state.connect() as db:
            first = self.service.publish(db, "alpha", self.case, "memo.txt")
            second = self.service.publish(db, "alpha", self.case, "memo.txt")
        self.assertEqual(first, second)

    def test_research_approved_output_and_claim_cleanup(self):
        seen = []
        private = "PRIVATE_LOCAL_CASE_OBJECTIVE_42"
        task_path = self.service.store.folder(self.case) / "TASK.json"
        case_data = json.loads(task_path.read_text(encoding="utf-8"))
        case_data["objective"] = private
        task_path.write_text(json.dumps(case_data), encoding="utf-8")
        class Fake:
            def check(self):
                pass
            def describe(self):
                return "Fake"
            def send(self, prompt, role, should_stop=None):
                seen.append(prompt)
                if should_stop:
                    should_stop()
                # Same nonce framing used by ResearchRelay.ask; match existing adapter contract.
                nonce = prompt.splitlines()[0].split(": ", 1)[1]
                marker = "APPROVED" if role == "reviewer" else "READY_FOR_REVIEW"
                return f"RESEARCH_BEGIN {nonce}\nApproved research content\nRELAY: {marker} {nonce}"
        identifier = self.call("request_research", case_id=self.case, task="Compare", profile="claude", request_key="x")["job_id"]
        with self.state.connect() as db:
            job = dict(db.execute("SELECT * FROM jobs WHERE id=?", (identifier,)).fetchone())
        self.service.run_job(job, lambda: {CHATGPT: Fake(), CLAUDE_CHAT: Fake()})
        result = self.call("get_job", job_id=identifier)
        self.assertEqual(result["status"], "completed")
        self.assertEqual(len(self.call("list_artifacts", case_id=self.case)["artifacts"]), 1)
        self.assertIsNone(Session(self.case, self.service.store).editing.current())
        self.assertTrue(seen)
        self.assertNotIn(private, "\n".join(seen))

    def test_restart_marks_interrupted_never_recovers_claim(self):
        identifier = self.call("request_research", case_id=self.case, task="Compare", profile="claude", request_key="x")["job_id"]
        with self.state.connect() as db:
            db.execute("UPDATE jobs SET status='running' WHERE id=?", (identifier,))
        self.service.start_worker()
        self.service.close()
        self.assertEqual(self.call("get_job", job_id=identifier)["status"], "interrupted")

    def test_registration_confirmation_returns_case_id(self):
        from manage import main
        config_path = self.root / "config.json"
        config_path.write_text(json.dumps(self.config), encoding="utf-8")
        draft = self.call("register_case", title="New", objective="Research", acceptance="", request_key="draft")
        self.assertEqual(self.call("get_registration", draft_id=draft["draft_id"])["status"], "pending_local_confirmation")
        content = {"title": "New", "objective": "Research", "acceptance": ""}
        proof = digest(json.dumps(content, sort_keys=True, ensure_ascii=True))
        main(["--config", str(config_path), "confirm-case", "--draft", draft["draft_id"], "--project", "alpha", "--accept-digest", proof])
        result = self.call("get_registration", draft_id=draft["draft_id"])
        self.assertEqual(result["status"], "confirmed")
        self.assertIn(result["case_id"], str(self.call("list_cases")))

    def test_remote_confirm_case_creates_case_and_is_idempotent(self):
        draft = self.call("register_case", title="Remote", objective="Plan", acceptance="Done", request_key="rc")
        beta = self.token.model_copy(update={"subject": "beta", "client_id": "beta"})
        with self.assertRaises(ValueError):
            self.service.call(beta, "beta", "confirm_case", {"draft_id": draft["draft_id"]})
        with self.assertRaises(ValueError):
            self.call("confirm_case", draft_id="../" + draft["draft_id"])
        result = self.call("confirm_case", draft_id=draft["draft_id"])
        self.assertEqual(result, {"draft_id": draft["draft_id"], "case_id": "case-" + draft["draft_id"], "status": "confirmed"})
        self.assertEqual(self.call("confirm_case", draft_id=draft["draft_id"]), result)
        task = self.service.store.read(result["case_id"])
        self.assertEqual((task["title"], task["objective"], task["acceptance"]), ("Remote", "Plan", "Done"))
        self.assertTrue(task["confirmed_by"]["agent"].startswith("MCP alpha"))
        self.assertEqual(task["confirmed_by"]["via"], "mcp confirm_case")
        for bad in (None, 12345, ["x"]):
            with self.assertRaises(ValueError):
                self.call("confirm_case", draft_id=bad)
        self.assertEqual(self.call("get_registration", draft_id=draft["draft_id"])["status"], "confirmed")
        self.assertIn(result["case_id"], str(self.call("list_cases")))
        self.assertEqual(self.service.call(beta, "beta", "list_cases", {})["cases"], [])
        no_write = self.token.model_copy(update={"scopes": ["cases:read"]})
        with self.assertRaises(Denied):
            self.service.call(no_write, "alpha", "confirm_case", {"draft_id": draft["draft_id"]})

    def test_confirm_case_after_local_or_concurrent_confirm_binds_once(self):
        draft = self.call("register_case", title="Raced", objective="Plan", acceptance="", request_key="race")
        # Local confirm (CLI/window) wins first; the remote confirm then binds the same case.
        self.service.store.confirm_draft(draft["draft_id"], "Claude Code local")
        result = self.call("confirm_case", draft_id=draft["draft_id"])
        self.assertEqual(result["case_id"], "case-" + draft["draft_id"])
        self.assertEqual(self.service.store.read(result["case_id"])["confirmed_by"]["agent"], "Claude Code local")
        # Lost rename race: folder appears between the existence check and the rename.
        raced = self.call("register_case", title="Raced2", objective="Plan", acceptance="", request_key="race2")
        real = self.service.store.confirm_draft

        def lose(draft_id, agent, **kwargs):
            real(draft_id, "Claude Code other")
            return real(draft_id, agent, **kwargs)
        with patch.object(self.service.store, "confirm_draft", side_effect=lose):
            self.assertEqual(self.call("confirm_case", draft_id=raced["draft_id"])["status"], "confirmed")
        self.assertIn("case-" + raced["draft_id"], str(self.call("list_cases")))

    def test_cross_project_jobs_and_artifacts(self):
        job = self.call("request_research", case_id=self.case, task="Compare", profile="claude", request_key="x")
        beta = self.token.model_copy(update={"subject": "beta", "client_id": "beta"})
        with self.assertRaises(ValueError):
            self.service.call(beta, "beta", "get_job", {"job_id": job["job_id"]})
        with self.assertRaises(ValueError):
            self.service.call(beta, "beta", "get_artifact", {"artifact_id": "missing", "offset": 0})

    def test_concurrent_submission_has_one_job(self):
        from concurrent.futures import ThreadPoolExecutor
        args = dict(case_id=self.case, task="Compare", profile="claude", request_key="concurrent")
        with ThreadPoolExecutor(max_workers=4) as pool:
            results = list(pool.map(lambda _: self.call("request_research", **args), range(4)))
        self.assertEqual(len({r["job_id"] for r in results}), 1)

    def test_paid_profile_never_enabled_implicitly(self):
        from worker import adapters_for
        from relay import RelayStopped
        profile = {"author": {"mode": "api", "provider": "gemini", "model": "fake"},
                   "reviewer": {"mode": "claude-cli"}}
        with self.assertRaises(RelayStopped):
            adapters_for(profile, self.root)

    def test_stop_during_model_wait_no_final_and_claim_returned(self):
        class Stop:
            def send(inner, prompt, role, should_stop=None):
                self.call("pause_case", case_id=self.case)
                should_stop(waiting=True)
                raise AssertionError("Stop must prevent continuation")
        identifier = self.call("request_research", case_id=self.case, task="Compare", profile="claude", request_key="stop")["job_id"]
        with self.state.connect() as db:
            job = dict(db.execute("SELECT * FROM jobs WHERE id=?", (identifier,)).fetchone())
        self.service.run_job(job, lambda: {CHATGPT: Stop(), CLAUDE_CHAT: Stop()})
        self.assertEqual(self.call("get_job", job_id=identifier)["status"], "stopped")
        self.assertEqual(list((self.service.store.folder(self.case) / "outputs").iterdir()), [])
        session = Session(self.case, self.service.store)
        self.assertIsNone(session.editing.current())
        self.assertEqual(session.editing.control_view()["phase"], "acknowledged")
        # Existing user notes survive the worker's status update.
        self.assertIn("未着手", (self.service.store.folder(self.case) / "STATUS.md").read_text(encoding="utf-8"))

    def test_corrupt_case_job_is_terminal_without_worker_crash(self):
        identifier = self.call("request_research", case_id=self.case, task="Compare", profile="claude", request_key="corrupt")["job_id"]
        with self.state.connect() as db:
            job = dict(db.execute("SELECT * FROM jobs WHERE id=?", (identifier,)).fetchone())
        (self.service.store.folder(self.case) / "TASK.json").write_text("broken", encoding="utf-8")
        self.service.run_job(job, lambda: {})
        self.assertEqual(self.call("get_job", job_id=identifier)["status"], "failed")


class HTTPTests(Fixture):
    def setUp(self):
        super().setUp()
        # Real sockets test the SDK transport and lifecycle (not a mocked JSON-RPC server).
        listener = socket.socket()
        listener.bind(("127.0.0.1", 0))
        port = listener.getsockname()[1]
        self.config.update(port=port, public_url=f"http://127.0.0.1:{port}")
        self.app, self.service, self.auth = build_app(self.config, start_worker=False)
        self.base = self.config["public_url"]
        self.http_server = uvicorn.Server(uvicorn.Config(self.app, log_level="critical", access_log=False, limit_concurrency=32))
        self.thread = threading.Thread(target=lambda: self.http_server.run(sockets=[listener]), daemon=True)
        self.thread.start()
        for _ in range(100):
            if self.http_server.started:
                break
            time.sleep(0.02)
        self.addCleanup(self.shutdown)
        self.http = httpx.Client(base_url=self.base, follow_redirects=False, trust_env=False)
        self.addCleanup(self.http.close)

    def shutdown(self):
        self.http_server.should_exit = True
        self.thread.join(timeout=10)

    def grant(self, pc=False):
        verifier = secrets.token_urlsafe(48)
        challenge = base64.urlsafe_b64encode(sha256(verifier.encode()).digest()).decode().rstrip("=")
        response = self.http.get("/authorize", params={"response_type": "code", "client_id": "alpha",
            "redirect_uri": self.config["clients"]["alpha"]["redirect_uris"][0], "scope": " ".join(SCOPES),
            "state": "test-state", "code_challenge": challenge, "code_challenge_method": "S256", "resource": self.auth.resource})
        self.assertEqual(response.status_code, 302, response.text)
        consent = response.headers["location"]
        self.assertEqual(self.http.get(consent).status_code, 200)
        with self.state.connect() as db:
            row = db.execute("SELECT proof FROM oauth WHERE kind='pending'").fetchone()
        self.auth.approve(row[0], "alpha", digest("approve:" + urlsplit(consent).path.rsplit("/", 1)[1])[:8].upper(), pc=pc)
        redirect = self.http.get(consent)
        self.assertEqual(redirect.status_code, 303)
        query = parse_qs(urlsplit(redirect.headers["location"]).query)
        self.assertEqual(query["state"], ["test-state"])
        return {"grant_type": "authorization_code", "code": query["code"][0], "code_verifier": verifier,
                "redirect_uri": self.config["clients"]["alpha"]["redirect_uris"][0], "client_id": "alpha", "resource": self.auth.resource}

    def test_metadata_and_unauthenticated(self):
        response = self.http.post("/mcp", json={"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
        self.assertEqual(response.status_code, 401)
        self.assertIn("resource_metadata", response.headers["www-authenticate"])
        response = self.http.get("/.well-known/oauth-protected-resource/mcp")
        self.assertEqual(response.status_code, 200, response.text)
        self.assertEqual(response.json()["resource"], self.auth.resource)
        self.assertEqual(self.http.get("/.well-known/oauth-authorization-server").status_code, 200)

    def test_metadata_trailing_slash_needs_no_redirect_for_tunnel(self):
        path = "/.well-known/oauth-authorization-server"
        canonical = self.http.get(path)
        alias = self.http.get(path + "/")
        self.assertEqual(alias.status_code, 200)
        self.assertNotIn("location", alias.headers)
        self.assertEqual(alias.json(), canonical.json())
        self.assertIn("no-store", alias.headers["cache-control"])
        self.assertEqual(self.http.get(path + "/", headers={"Host": "attacker.example"}).status_code, 403)

    def test_host_origin_body_limits(self):
        self.assertEqual(self.http.get("/health", headers={"Host": "attacker.example"}).status_code, 403)
        self.assertEqual(self.http.get("/health", headers={"Origin": "https://attacker.example"}).status_code, 403)
        token = self.http.post("/token", data=self.grant()).json()["access_token"]
        self.assertEqual(self.http.post("/mcp", content=b"x" * 65537, headers={"Authorization": "Bearer " + token}).status_code, 413)

    def test_slow_unauthed_bodies_do_not_occupy_consent_or_all_slots(self):
        port = self.config["port"]
        sockets = []
        try:
            for index in range(5):
                conn = socket.create_connection(("127.0.0.1", port), timeout=1)
                sockets.append(conn)
                conn.sendall(f"POST /token HTTP/1.1\r\nHost: 127.0.0.1:{port}\r\nContent-Length: 100\r\nContent-Type: application/x-www-form-urlencoded\r\n\r\n".encode())
                time.sleep(0.02)
            self.assertIn(b"429", sockets[-1].recv(4096).split(b"\r\n")[0])
            for path, method, expected in (("/connect/x", "POST", b"405"), ("/health", "GET", b"200")):
                with socket.create_connection(("127.0.0.1", port), timeout=1) as conn:
                    conn.sendall(f"{method} {path} HTTP/1.1\r\nHost: 127.0.0.1:{port}\r\nContent-Length: 100\r\n\r\n".encode())
                    self.assertIn(expected, conn.recv(4096).split(b"\r\n")[0])
        finally:
            for conn in sockets:
                conn.close()

    def test_held_unauthed_connections_cannot_fill_server_slots(self):
        sockets, errors = [], []
        port = self.config["port"]
        def attack():
            try:
                for index in range(120):
                    conn = socket.create_connection(("127.0.0.1", port), timeout=1)
                    sockets.append(conn)
                    path = ("/connect/x", "/token", "/mcp")[index % 3]
                    conn.sendall(f"POST {path} HTTP/1.1\r\nHost: 127.0.0.1:{port}\r\nContent-Length: 100\r\n\r\n".encode())
                    time.sleep(0.1)
            except Exception as error:
                errors.append(error)
        attacker = threading.Thread(target=attack)
        attacker.start()
        try:
            for _ in range(20):
                time.sleep(0.6)
                response = self.http.get("/health")
                self.assertEqual(response.status_code, 200)
                self.assertEqual(response.headers["connection"], "close")
        finally:
            attacker.join(timeout=5)
            for conn in sockets:
                conn.close()
        self.assertFalse(errors)
        self.assertFalse(attacker.is_alive())

    def test_bad_redirect_and_pkce(self):
        response = self.http.get("/authorize", params={"response_type": "code", "client_id": "alpha",
            "redirect_uri": "https://attacker.example", "code_challenge": "abc", "code_challenge_method": "S256"})
        self.assertEqual(response.status_code, 400)
        data = self.grant()
        self.assertEqual(self.http.post("/token", data={**data, "code_verifier": "wrong"}).status_code, 400)
        self.assertEqual(self.http.post("/token", data=data).status_code, 200)
        self.assertEqual(self.http.post("/token", data=data).status_code, 400)

    def test_resource_and_cross_client_token_exchange(self):
        data = self.grant()
        self.assertEqual(self.http.post("/token", data={**data, "resource": "https://other.example/mcp"}).status_code, 400)
        self.assertEqual(self.http.post("/token", data={**data, "client_id": "beta"}).status_code, 400)
        self.assertEqual(self.http.post("/token", data=data).status_code, 200)

    def test_explicit_pc_consent_only_for_new_family(self):
        self.config["clients"]["alpha"]["scopes"] = [*SCOPES, "pc:run"]
        self.config["pc"] = {"client":"alpha", "operations":["excel"]}
        old = self.http.post("/token", data=self.grant()).json()
        new = self.http.post("/token", data=self.grant(pc=True)).json()
        args = dict(case_id=self.case, operation="excel", task='[["cell"]]', request_key="phone")
        def call(pair):
            token = asyncio.run(self.auth.load_access_token(pair["access_token"]))
            self.assertEqual(set(token.scopes), set(SCOPES))
            return self.service.call(token, "alpha", "request_pc_task", args)
        with self.assertRaises(ValueError):
            call(old)
        rotated = self.http.post("/token", data={"grant_type":"refresh_token", "refresh_token":new["refresh_token"],
            "client_id":"alpha","resource":self.auth.resource}).json()
        self.assertEqual(call(rotated)["status"], "queued")
        self.config["pc"]["operations"].append("browser")
        args.update(operation="browser", task="example", request_key="browse")
        with self.assertRaises(ValueError):
            call(rotated)

    def test_token_rotation_revocation_and_storage(self):
        data = self.grant()
        token = self.http.post("/token", data=data).json()
        refreshed = self.http.post("/token", data={"grant_type": "refresh_token", "refresh_token": token["refresh_token"],
            "client_id": "alpha", "resource": self.auth.resource})
        self.assertEqual(refreshed.status_code, 200, refreshed.text)
        self.assertIsNone(asyncio.run(self.auth.load_access_token(token["access_token"])))
        fresh = refreshed.json()
        self.assertNotEqual(fresh["refresh_token"], token["refresh_token"])
        self.auth.revoke_client("alpha")
        self.assertIsNone(asyncio.run(self.auth.load_access_token(fresh["access_token"])))
        self.assertNotIn(token["access_token"].encode(), self.state.path.read_bytes())

    def test_continuous_refresh(self):
        settings = self.config["clients"]["alpha"]
        old = self.http.post("/token", data=self.grant()).json()
        settings["continuous_refresh"] = True
        token = self.http.post("/token", data=self.grant()).json()
        self.assertLessEqual(token["expires_in"], 900)
        def rotate(t):
            return self.http.post("/token", data={"grant_type": "refresh_token",
                "refresh_token": t["refresh_token"], "client_id": "alpha", "resource": self.auth.resource})
        start = time.time()
        with patch("oauth.time.time", return_value=start + 100 * 86400):
            self.assertEqual(rotate(old).status_code, 400)
            fresh = rotate(token).json()
        with patch("oauth.time.time", return_value=start + 200 * 86400):
            renewed = rotate(fresh).json()
            settings["continuous_refresh"] = False
            self.assertEqual(rotate(renewed).status_code, 400)
            settings["continuous_refresh"] = True
            self.auth.revoke_client("alpha")
            self.assertEqual(rotate(renewed).status_code, 400)

    def test_continuous_idle_expiry_and_replay(self):
        self.config["clients"]["alpha"]["continuous_refresh"] = True
        self.test_refresh_replay_revokes_new_family()
        token = self.http.post("/token", data=self.grant()).json()
        with patch("oauth.time.time", return_value=time.time() + 181 * 86400):
            self.assertIsNone(self.auth.load("refresh", token["refresh_token"]))

    def test_refresh_replay_revokes_new_family(self):
        token = self.http.post("/token", data=self.grant()).json()
        form = {"grant_type": "refresh_token", "refresh_token": token["refresh_token"],
                "client_id": "alpha", "resource": self.auth.resource}
        fresh = self.http.post("/token", data=form).json()
        self.assertEqual(self.http.post("/token", data=form).status_code, 400)
        self.assertIsNone(asyncio.run(self.auth.load_access_token(fresh["access_token"])))

    def test_expiry_and_disabled_client(self):
        token = self.http.post("/token", data=self.grant()).json()["access_token"]
        self.config["clients"]["alpha"]["enabled"] = False
        self.assertIsNone(asyncio.run(self.auth.load_access_token(token)))
        self.config["clients"]["alpha"]["enabled"] = True
        with self.state.connect() as db:
            db.execute("UPDATE oauth SET expires=0 WHERE kind='access'")
        self.assertIsNone(asyncio.run(self.auth.load_access_token(token)))

    def test_connection_requires_local_consent_and_project_match(self):
        from mcp.server.auth.provider import AuthorizationParams
        client = asyncio.run(self.auth.get_client("alpha"))
        params = AuthorizationParams(state="x", scopes=["cases:read"], code_challenge="x" * 43,
            redirect_uri=self.config["clients"]["alpha"]["redirect_uris"][0],
            redirect_uri_provided_explicitly=True, resource=self.auth.resource)
        url = asyncio.run(self.auth.authorize(client, params))
        self.assertEqual(self.http.get(url).status_code, 200)
        with self.state.connect() as db:
            row = db.execute("SELECT proof FROM oauth WHERE kind='pending'").fetchone()
            self.assertEqual(db.execute("SELECT COUNT(*) FROM oauth WHERE kind='code'").fetchone()[0], 0)
        with self.assertRaises(ValueError):
            self.auth.approve(row[0], "beta", "wrong")
        with self.assertRaises(ValueError):
            self.auth.approve(row[0], "alpha", "wrong")

    def test_refresh_scope_expansion_rejected(self):
        token = self.http.post("/token", data=self.grant()).json()
        response = self.http.post("/token", data={"grant_type": "refresh_token", "refresh_token": token["refresh_token"],
            "client_id": "alpha", "scope": "admin:all", "resource": self.auth.resource})
        self.assertEqual(response.status_code, 400)

    def test_unauthenticated_flood_does_not_consume_authorized_quota(self):
        token = self.http.post("/token", data=self.grant()).json()["access_token"]
        denied = []
        for _ in range(65):
            # This test isolates quota separation. On Windows, sending a body
            # after an early Connection: close denial can cause TCP RST instead
            # of delivering the response; slow/oversized bodies are tested above.
            denied.append(self.http.post("/mcp", content=b"").status_code)
        self.assertEqual(denied.count(401), 60)
        self.assertEqual(denied.count(429), 5)
        self.assertEqual(self.http.post("/mcp", json={}, headers={"Authorization": "Bearer " + token,
            "Accept": "application/json, text/event-stream"}).status_code, 400)
        # Malformed JSON-RPC is 400, not the unauthenticated lane's 429.
        with self.state.connect() as db:
            self.assertLessEqual(db.execute("SELECT COUNT(*) FROM audit WHERE action LIKE 'http.%'").fetchone()[0], 3)

    def test_concurrent_code_exchange_one_winner(self):
        from concurrent.futures import ThreadPoolExecutor
        data = self.grant()
        # Force both requests to validate the code before either consumes it.
        # Otherwise scheduling can miss the provider's already-consumed branch.
        original_load = self.auth.load_authorization_code
        both_loaded = asyncio.Event()
        loaded = 0

        async def load_together(*args):
            nonlocal loaded
            code = await original_load(*args)
            loaded += 1
            if loaded == 2:
                both_loaded.set()
            await asyncio.wait_for(both_loaded.wait(), 5)
            return code

        self.auth.load_authorization_code = load_together
        def exchange(_):
            with httpx.Client(trust_env=False) as client:
                return client.post(self.base + "/token", data=data).status_code
        with ThreadPoolExecutor(max_workers=2) as pool:
            self.assertEqual(sorted(pool.map(exchange, range(2))), [200, 400])
        with self.state.connect() as db:
            self.assertEqual(db.execute("SELECT COUNT(*) FROM oauth WHERE kind='access'").fetchone()[0], 1)
            self.assertEqual(db.execute("SELECT COUNT(*) FROM oauth WHERE kind='refresh'").fetchone()[0], 1)

    def test_real_sdk_initialize_tools_and_project_acl(self):
        data = self.grant()
        token = self.http.post("/token", data=data).json()["access_token"]

        async def run():
            async with httpx.AsyncClient(headers={"Authorization": "Bearer " + token}, trust_env=False) as client:
                async with streamable_http_client(self.base + "/mcp", http_client=client) as (read, write, _):
                    async with ClientSession(read, write) as session:
                        initialized = await session.initialize()
                        self.assertEqual(initialized.serverInfo.name, "ai-org")
                        tools = await session.list_tools()
                        self.assertEqual(len(tools.tools), 11)
                        result = await session.call_tool("list_cases", {"project_id": "alpha"})
                        self.assertFalse(result.isError)
                        self.assertIn(self.case, str(result))
                        result = await session.call_tool("list_cases", {"project_id": "beta"})
                        self.assertTrue(result.isError)
        asyncio.run(run())


if __name__ == "__main__":
    unittest.main()
