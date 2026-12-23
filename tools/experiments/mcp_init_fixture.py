"""Compare the native fixture with a trusted legacy installation in temporary storage."""
from contextlib import closing
import json
import os
from pathlib import Path
import sqlite3
import subprocess
import sys
import tempfile


def schema(path):
    with closing(sqlite3.connect(path.as_uri() + "?mode=ro", uri=True)) as db:
        rows = db.execute("SELECT type,name,sql FROM sqlite_master WHERE sql IS NOT NULL")
        return {(kind, name): "".join(sql.split()) for kind, name, sql in rows}


def main(source, legacy):
    sys.path.insert(0, str(legacy / "extensions" / "mcp"))
    from storage import State

    with tempfile.TemporaryDirectory() as tmp:
        base = Path(tmp).resolve()
        exe = base / "mcp-offline.exe"
        subprocess.run(["go", "build", "-o", str(exe), "./cmd/mcp-offline"],
                       cwd=source / "native", check=True, timeout=120)
        env = {"TMP": str(base), "TEMP": str(base), "SystemRoot": os.environ["SystemRoot"]}

        def command(*args):
            result = subprocess.run([str(exe), *args], env=env, cwd=base, capture_output=True,
                                    timeout=30, check=True)
            return json.loads(result.stdout)

        probe = command("self-test")
        checked = Path(probe["fixture"]).resolve()
        if checked.parent != base or probe["audit"] != State(checked).verify_audit():
            raise ValueError("standalone workflow")
        print("PASS standalone synthetic workflow with no interpreter on PATH")
        native = Path(command("new-fixture")["fixture"]).resolve()
        if native.parent != base:
            raise ValueError("unexpected fixture location")
        reference = State(base / "old")
        path = native / "state.sqlite3"
        original = schema(path)
        if original != schema(reference.path):
            raise ValueError("schema mismatch")
        if command("--fixture", str(native), "verify-audit") != reference.verify_audit():
            raise ValueError("empty history")
        reopened = State(native)
        if original != schema(path):
            raise ValueError("legacy changed schema")
        reopened.audit("fixture", "one", "probe", "", "ok")
        for statement in ("UPDATE audit SET outcome='changed'", "DELETE FROM audit"):
            try:
                with reopened.connect() as db:
                    db.execute(statement)
            except sqlite3.IntegrityError:
                continue
            raise ValueError("mutable history")
        if command("--fixture", str(native), "archive-audit")["archived"] != 1:
            raise ValueError("native archive")
        reopened.audit("fixture", "one", "probe", "", "ok")
        if command("--fixture", str(native), "verify-audit") != reopened.verify_audit():
            raise ValueError("cross-version history")
        print("PASS", len(original), "schema objects, legacy reopen, update/delete rejection, archive and append")


if __name__ == "__main__":
    main(*(Path(arg).resolve() for arg in sys.argv[1:]))
