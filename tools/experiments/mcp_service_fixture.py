"""Compare local service results using two temporary stores and a trusted reference installation."""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
from types import SimpleNamespace


def main(source, reference):
    sys.path[:0] = [str(reference / "hub"), str(reference / "extensions" / "mcp")]
    from storage import State
    from service import Service
    from case_editing import CaseEditing

    with tempfile.TemporaryDirectory() as root:
        base = Path(root)
        old, new = State(base / "old"), State(base / "new")
        svc = Service(old, {"projects": {"one": {}, "two": {}}, "data": str(new.directory)})
        for db_state in (old, new):
            with db_state.connect() as db:
                for n, project in enumerate(("one", "one", "two"), 1):
                    key = str(n) * 32
                    db.execute("INSERT INTO jobs VALUES(?,?,?,?,?,?,?,?,?)",
                               (key, project, "case-" + key, "probe", "hidden", "done",
                                "確認😀" if n == 1 else None, 1700000000.1234567, 1700000001.125))
                    db.execute("INSERT INTO requests VALUES(?,?,?,?)",
                               (project, key, "fixture", json.dumps({"draft_id": key})))
                    if n == 1:
                        db.execute("INSERT INTO cases VALUES(?,?)", ("case-" + key, project))

        ids = ["case-" + str(n)*32 for n in (1, 5, 3)]
        for n, key in enumerate(ids):
            folder = new.directory / "cases" / key
            folder.mkdir(parents=True)
            task = dict(id=key, schema_version=1, title=f"合成{n}", objective="非共有",
                        acceptance="条件", created_at="2026-01-01")
            (folder / "TASK.json").write_text(json.dumps(task), encoding="utf8")
            (folder / "STATUS.md").write_text("秘密😀" + "あ"*15996 + "🍵末尾", encoding="utf8")
        for db_state in (old, new):
            with db_state.connect() as db:
                db.executemany("INSERT INTO cases VALUES(?,?)", [(ids[1], "one"), (ids[2], "two")])
                for n in range(25):
                    db.execute("INSERT INTO jobs VALUES(?,?,?,?,?,?,?,?,?)",
                               (f"{n:032x}", "two" if n == 24 else "one", ids[0], "probe",
                                "private", "done", "hidden", 1800000000+n, 1800000000.125+n))

        editing = CaseEditing(svc.store, ids[0])
        paused = editing.request_pause()
        editing.resume(paused["request_id"], "private-direction")
        CaseEditing(svc.store, ids[1]).request_pause()
        checks = []
        for action, field in (("get_job", "job_id"), ("get_registration", "draft_id")):
            for project, allowed, key in [
                    ("one", True, "1"*32), ("one", True, "2"*32), ("one", True, "3"*32),
                    ("one", True, "4"*32), ("one", True, "invalid-input"),
                    ("two", True, "3"*32), ("one", False, "1"*32)]:
                fake = SimpleNamespace(subject="one", client_id="client",
                                       scopes=["cases:read"] if allowed else [])
                args = {field: key}
                row = dict(action=action, allowed=allowed, args=dict(project_id=project, **args))
                try:
                    row["result"] = svc.call(fake, project, action, args)
                except ValueError as error:
                    row["error"] = str(error)
                checks.append(row)
        for action, project, allowed, share, key in [
                ("list_cases", "one", True, False, None),
                ("list_cases", "two", True, False, None),
                ("list_cases", "one", False, False, None),
                ("get_progress", "one", True, False, ids[0]),
                ("get_progress", "one", True, True, ids[0]),
                ("get_progress", "one", True, False, ids[1]),
                ("get_progress", "one", True, False, ids[2]),
                ("get_progress", "one", False, True, ids[0]),
                ("get_progress", "one", True, False, "not-a-case")]:
            svc.config["projects"]["one"]["share_status_text"] = share
            fake = SimpleNamespace(subject="one", client_id="client",
                                   scopes=["cases:read"] if allowed else [])
            args = {"case_id": key} if key else {}
            row = dict(action=action, allowed=allowed, share=share, args=dict(project_id=project, **args))
            try:
                row["result"] = svc.call(fake, project, action, args)
            except ValueError as error:
                row["error"] = str(error)
            checks.append(row)
        assert len(checks[14]["result"]["cases"]) == 2
        assert "秘密" not in checks[17]["result"]["status"]
        assert checks[17]["result"]["direction"] == ""
        assert checks[18]["result"]["direction"] == "private-direction"
        assert checks[19]["result"]["state"] == "paused"
        assert len(checks[18]["result"]["status"]) == 16000
        assert len(checks[18]["result"]["jobs"]) == 20
        assert checks[19]["result"]["jobs"] == []
        (new.directory / "synthetic.marker").write_bytes(b"temporary-only")
        (new.directory / "checks.json").write_text(json.dumps(checks), encoding="utf8")
        subprocess.run(["go", "test", "-count=1", "-run", "^TestLegacyReadService$", "-v", "./extensions/mcp"],
                       cwd=source / "native", check=True, timeout=90,
                       env={**os.environ, "AI_ORG_LOOKUP_FIXTURE": str(new.directory)})

        def journal(state):
            state.verify_audit()
            with state.connect() as db:
                return [tuple(r) for r in db.execute(
                    "SELECT seq,actor,project,action,target,outcome FROM audit ORDER BY seq")]

        events = journal(new)
        if events != journal(old) or len(events) != 39:
            raise ValueError("journal mismatch")
        print("PASS 23 responses and 39 ordered journal entries")


if __name__ == "__main__":
    main(*(Path(arg).resolve() for arg in sys.argv[1:]))
