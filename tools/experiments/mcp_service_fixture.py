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

    with tempfile.TemporaryDirectory() as root:
        base = Path(root)
        old, new = State(base / "old"), State(base / "new")
        svc = Service(old, {"projects": {"one": {}, "two": {}}, "data": str(base / "data")})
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
        if events != journal(old) or len(events) != 24:
            raise ValueError("journal mismatch")
        print("PASS 14 responses and 24 ordered journal entries")


if __name__ == "__main__":
    main(*(Path(arg).resolve() for arg in sys.argv[1:]))
