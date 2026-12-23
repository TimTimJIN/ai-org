"""Check the isolated Windows CLI against a fresh SQLite fixture, never live data."""
import json
import msvcrt
import os
from pathlib import Path
import subprocess
import sys
import tempfile


def main(source):
    sys.path.insert(0, str(source / "extensions" / "mcp"))
    from storage import State
    with tempfile.TemporaryDirectory() as temp:
        directory = Path(temp).resolve()
        exe = directory / "mcp-offline.exe"
        subprocess.run(["go", "build", "-o", str(exe), "./cmd/mcp-offline"],
                       cwd=source / "native", check=True, timeout=120)

        def call(command, code=0):
            p = subprocess.run([str(exe), "--fixture", str(directory), command],
                               capture_output=True, timeout=20)
            if p.returncode != code or bool(p.stderr) != bool(code) or (code and p.stdout):
                raise ValueError(f"exit or output mismatch for {command}, got {p.returncode}")
            if b"PRIVATE_INPUT" in p.stderr + p.stdout or os.fsencode(directory) in p.stderr:
                raise ValueError("unexpected output")
            if not code:
                return json.loads(p.stdout)

        call("unsupported", 2)
        call("status", 1)
        state = State(directory)
        call("verify-audit", 1)
        (directory / "synthetic.marker").write_bytes(b"temporary-only")
        if call("status") != dict(jobs=[], audit=state.verify_audit(), mcp_url="https://example.invalid/mcp"):
            raise ValueError("empty status mismatch")
        with state.connect() as db:
            for i in range(34):
                key = f"{i:032x}"
                db.execute("INSERT INTO jobs VALUES(?,?,?,?,?,?,?,?,?)",
                           (key, "one" if i % 2 else "two", "case-" + key, "fixture",
                            "PRIVATE_INPUT", "done", None if i % 2 else "照合😀", i, i + .125))
            expected = [dict(r) for r in db.execute(
                "SELECT id,project,status,detail,updated FROM jobs ORDER BY created DESC LIMIT 30")]
        issues = [dict(job_id=f"{i:032x}", reason="missing_history") for i in range(34)]
        if call("check-jobs") != dict(scope="offline_registered_research_jobs_and_job_id_reports_only",
                                      checked=34, issues=issues):
            raise ValueError("job history mismatch")
        state.audit("client", "one", "fixture", "PRIVATE_INPUT", "ok")
        before = state.verify_audit()
        if call("verify-audit") != before or call("status") != dict(
                jobs=expected, audit=before, mcp_url="https://example.invalid/mcp"):
            raise ValueError("status schema or order mismatch")
        with (directory / "server.lock").open("a+b") as stream:
            stream.seek(0)
            msvcrt.locking(stream.fileno(), msvcrt.LK_NBLCK, 1)
            call("archive-audit", 1)
            if call("verify-audit") != before or (directory / "audit-archive").exists():
                raise ValueError("archive while server active")
        result = call("archive-audit")
        if (set(result) != {"archived", "file", "head"} or result["archived"] != 1
                or result["head"] != before["head"] or call("archive-audit") != {"archived": 0}):
            raise ValueError("archive result mismatch")
        if call("verify-audit") != state.verify_audit():
            raise ValueError("post-archive verification mismatch")
        state.audit("legacy", "one", "fixture", "continued", "ok")
        if call("verify-audit") != state.verify_audit():
            raise ValueError("reopen mismatch")
        inbox = directory / "inbox"
        inbox.mkdir(exist_ok=True)
        cases = directory / "cases"
        cases.mkdir(exist_ok=True)
        draft = dict(title="PRIVATE_INPUT", objective="test", acceptance="")
        with state.connect() as db:
            for i in range(5):
                key = f"{i:032x}"
                db.execute("INSERT INTO requests VALUES(?,?,?,?)", ("one", key, "fp", json.dumps(dict(draft_id=key))))
                (inbox / (key + ".json")).write_text(json.dumps(draft))
                if i == 0:
                    continue
                case = "case-" + key
                folder = cases / case
                folder.mkdir()
                task = dict(draft, id=case, schema_version=1, created_at="test")
                if i == 3:
                    task["title"] = "changed"
                (folder / "TASK.json").write_text(json.dumps(task))
                if i in (1, 4):
                    db.execute("INSERT INTO cases VALUES(?,?)", (case, "one" if i == 1 else "two"))
        issues = [dict(project="one", draft_id=f"{i:032x}", state="published_unbound" if i == 2 else "review")
                  for i in (2, 3, 4)]
        original = state.verify_audit()
        for _ in range(2):
            if call("check-bindings") != dict(bound=1, pending=1, issues=issues):
                raise ValueError("binding classification")
        if original != call("verify-audit"):
            raise ValueError("audit mismatch")
        print("PASS pending, bound, published unbound, content and owner conflicts")
        next((directory / "audit-archive").glob("*.jsonl")).write_bytes(b"broken")
        for cmd in ("status", "verify-audit", "check-bindings", "check-jobs", "archive-audit"):
            call(cmd, 1)
        print("PASS empty, latest 30/34, status, verify, lock, archive, reopen, corruption, exits")


if __name__ == "__main__":
    main(Path(sys.argv[1]).resolve())
