"""Local desktop boundaries. No real applications, accounts, or network."""
import io
import json
from pathlib import Path
import time
from unittest.mock import patch
import zipfile

from test_mcp import Fixture
from storage import digest
from service import Denied
from pc_tasks import validate_pc, validate_task, material, ACTIONS, research
from pc_documents import generate
from relay import READY, APPROVED


class Desktop(Fixture):
    def setUp(self):
        super().setUp()
        self.config["pc"] = {"client": "alpha", "operations": list(ACTIONS)}
        self.config["clients"].pop("beta")
        self.config["clients"]["alpha"]["scopes"] = [*self.token.scopes, "pc:run"]
        self.token = self.token.model_copy(update={"scopes": self.config["clients"]["alpha"]["scopes"]})
        self.folder = self.service.store.folder(self.case)
        with self.state.connect() as db:
            db.execute("INSERT INTO oauth VALUES(?,?,?,?,?)", ("access", digest(self.token.token), "alpha",
                       json.dumps({"subject": "alpha", "scopes": self.token.scopes, "family": "test",
                                   "pc_operations":list(ACTIONS)}), time.time()+300))

    def queue(self, op="excel", task='[["=1+2","https://example.org"]]', key="mobile"):
        return self.call("request_pc_task", operation=op, task=task, request_key=key, case_id=self.case)["job_id"]

    def run_once(self, identifier):
        with self.state.connect() as db:
            job = dict(db.execute("SELECT * FROM jobs WHERE id=?", (identifier,)).fetchone())
        self.service.run_job(job)
        return self.call("get_job", job_id=identifier)["status"]

    def test_loopback_and_single_client(self):
        validate_pc(self.config)
        with patch.dict(self.config["clients"], other={}):
            with self.assertRaises(ValueError):
                validate_pc(self.config)
        with patch.dict(self.config, public_url="https://example.org"):
            with self.assertRaises(ValueError):
                validate_pc(self.config)

    def test_separate_grant(self):
        token = self.token
        self.token = token.model_copy(update={"scopes":["cases:read"]})
        with self.assertRaises(Denied):
            self.queue()
        self.token = token
        with patch.dict(self.config["pc"], operations=["browser"]):
            with self.assertRaises(ValueError):
                self.queue()
        with self.assertRaises(ValueError):
            self.call("request_research", profile="pc:excel", case_id=self.case, task="test", request_key="q")

    def test_revocation_cancels_queued_work(self):
        job = self.queue()
        with self.state.connect() as db:
            db.execute("DELETE FROM oauth")
        self.assertEqual(self.run_once(job), "cancelled")
        self.assertEqual(self.call("list_artifacts", case_id=self.case)["artifacts"], [])

    def test_xlsx_idempotent_no_formulas(self):
        job = self.queue()
        self.assertEqual(job, self.queue())
        with self.assertRaises(ValueError):
            self.queue(task='[["other"]]')
        self.assertEqual(self.run_once(job), "completed")
        item, = self.call("list_artifacts", case_id=self.case)["artifacts"]
        with zipfile.ZipFile(self.folder / "outputs" / item["name"]) as book:
            xml = book.read("xl/worksheets/sheet1.xml")
            self.assertNotIn(b"<f>", xml)
            self.assertNotIn(b"hyperlink", xml)
            self.assertIn(b"=1+2", book.read("xl/sharedStrings.xml"))

    def test_pptx_text(self):
        suffix, data = generate("powerpoint", [["題", "本文"], ["題2", "終"]], lambda:None)
        self.assertEqual(suffix, "pptx")
        with zipfile.ZipFile(io.BytesIO(data)) as pres:
            self.assertIn("本文", pres.read("ppt/slides/slide1.xml").decode())
            self.assertIn("終", pres.read("ppt/slides/slide2.xml").decode())

    def test_reject_untrusted_values(self):
        for op, task in [("research","arbitrary text"), ("shell","dir"), ("browser","https://example.com/"), ("excel",'[[1]]'),
                         ("powerpoint",'[["x"]]'), ("excel",'["x"]'), ("codex"," ")]:
            with self.assertRaises(ValueError):
                validate_task(op, task)
        for name in ("CON.txt", "LPT¹.md", "nul .md", "../x.md", ".env", "a/b.txt", "a:foo.txt", "x.exe", r"C:\a.txt", 4):
            with self.assertRaises(ValueError):
                validate_task("research", json.dumps({"instruction":"x","files":[name]}))
            with self.assertRaises(ValueError):
                material(self.folder, "research", [name])

    def test_explicit_local_material_only(self):
        folder = self.folder / "pc-input" / "research"
        folder.mkdir(parents=True)
        (folder/"a.txt").write_text("approved")
        (folder/"b.txt").write_text("not-for-sharing")
        text = material(self.folder, "research", ["a.txt"])
        self.assertIn("approved", text)
        self.assertNotIn("not-for-sharing", text)
        with self.assertRaises(OSError):
            material(self.folder, "codex", ["a.txt"])
        (folder/"c.txt").hardlink_to(folder/"a.txt")
        with self.assertRaises(ValueError):
            material(self.folder, "research", ["c.txt"])

    def test_independent_native_answers(self):
        with patch("pc_tasks.ask_app", side_effect=[("draft",READY),("ok",READY)]) as ask:
            job = self.queue("research", "connection_check")
            self.assertEqual(self.run_once(job), "completed")
            self.assertEqual([call.args[0] for call in ask.call_args_list], ["claude", "gemini"])
            path, = (self.folder / "outputs").glob("research-*.md")
            self.assertEqual(path.read_text("utf8"), "## Claude\n\ndraft\n\n## Gemini\n\nok")
            self.assertNotIn("draft", ask.call_args_list[-1].args[1])

    def test_native_chat_launches_stopped_apps_only_through_send(self):
        from pc_tasks import ask_app

        def reply(text, role, should_stop=None):
            nonce = text.split()[1]
            return f"RESEARCH_BEGIN {nonce}\n\n接続成功\n\nRELAY: {READY} {nonce}"
        for app in ("claude", "gemini"):
            with patch("relay.AppAdapter") as adapter:
                adapter.return_value.send.side_effect = reply
                self.assertEqual(ask_app(app, "x", lambda **k: None), ("接続成功", READY))
                kwargs = adapter.call_args.kwargs
                self.assertEqual((kwargs["kind"], kwargs["create"], kwargs["launch"]), ("chat", True, True))
                self.assertEqual(kwargs["idle_timeout"], 180)  # 起動・読み込みの待機上限

    def test_paused_while_working_does_not_publish(self):
        def stop(*args):
            self.call("pause_case", case_id=self.case, reason="stop")
            return "draft", READY
        with patch("pc_tasks.ask_app", side_effect=stop):
            job = self.queue("gemini_app", "connection_check")
            self.assertEqual(self.run_once(job), "stopped")
        self.assertEqual(self.call("list_artifacts", case_id=self.case)["artifacts"], [])
