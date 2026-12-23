"""Exercise only freshly generated temporary files. No production DB."""
import hashlib
import json
import os
from pathlib import Path
import sqlite3
import subprocess
import sys
import tempfile

def run(source, state, mode):
    def snapshot():
        return {p.name:hashlib.sha256(p.read_bytes()).digest()
                for p in state.directory.glob("state.sqlite3*") if not p.name.endswith("-shm")}
    before = snapshot()
    env = {**os.environ, "AI_ORG_JOB_FIXTURE": str(state.path), "AI_ORG_FIXTURE_MODE":mode}
    subprocess.run(["go","test","-count=1","-run","^TestLegacyJob$","-v","./extensions/mcp"],
                   env=env,cwd=source/"native",check=True,timeout=90)
    if snapshot()!=before:
        raise ValueError("fixture or journal was modified")
    print("PASS",mode,"database and journal identity",flush=True)

def main():
    source = Path(sys.argv[1]).resolve()
    sys.path.insert(0,str(source / "extensions" / "mcp"))
    from storage import State
    with tempfile.TemporaryDirectory() as directory:
        state=State(directory)
        with state.connect() as db:
            for i,project in enumerate(["one","two"],1):
                draft = str(i)*32
                db.execute("insert into requests values(?,?,?,?)",
                           (project,"fixture","unused",json.dumps({"draft_id":draft})))
                if i == 1:
                    db.execute("insert into cases values(?,?)",("case-"+draft,project))
                db.execute("insert into jobs values(?,?,?,?,?,?,?,?,?)",
                           (str(i)*32,project,"case-"+str(i)*32,"fixture","NOT_IN_RESPONSE",
                            "done","日本語😀",1700000000.25,1700000001.5))
        for _ in range(2):
            run(source,state,"legacy")
        db=sqlite3.connect(state.path)
        try:
            db.execute("BEGIN EXCLUSIVE")
            run(source,state,"locked")
            db.rollback()
            if db.execute("PRAGMA journal_mode=WAL").fetchone()[0]!="wal":
                raise RuntimeError("WAL unsupported")
            db.execute("PRAGMA wal_autocheckpoint=0")
            db.execute("UPDATE jobs SET detail=NULL")
            db.commit()
            if Path(str(state.path)+"-wal").stat().st_size<=32:
                raise RuntimeError("missing WAL")
            run(source,state,"wal")
        finally:
            db.close()
        state.audit("client","one","fixture","日本語😀\t","ok")
        state.archive_audit()
        state.audit("client","one","fixture","<example>","ok")
        (Path(directory)/"synthetic.marker").write_text("temporary-only")
        def check(invalid):
            env={**os.environ,"AI_ORG_AUDIT_FIXTURE":directory,"AI_ORG_AUDIT_INVALID":str(invalid)}
            subprocess.run(["go","test","-count=1","-run","^TestLegacyAudit$","./extensions/mcp"],
                           env=env,cwd=source/"native",check=True,timeout=90)
        check(0)
        if state.verify_audit()["events"]!=7:
            raise ValueError("unexpected audit count")
        with state.connect() as db:
            if tuple(db.execute("SELECT actor,project,action,target,outcome FROM audit WHERE seq=5").fetchone())!=("unauthorized","","acl","","denied"):
                raise ValueError("denial not sanitized")
            db.execute("UPDATE audit_anchor SET seq=9")
        check(1)
        with state.connect() as db:
            db.execute("UPDATE audit_anchor SET seq=1")
        with state.connect() as db:
            for i in range(5000-6):
                state.event(db,"client","one","fixture",str(i),"ok")
        check("rotate")
        report=state.verify_audit()
        if report["events"]!=5003 or report["segments"]!=2:
            raise ValueError("legacy rotation readback failed")
        with state.connect() as db:
            try:
                db.execute("DELETE FROM audit")
            except sqlite3.IntegrityError:
                pass
            else:
                raise ValueError("delete guard missing")
        state.audit("client","one","fixture","continued","ok")
        if state.verify_audit()["events"]!=5004:
            raise ValueError("legacy append failed")
        print("PASS 5004 events, 2 segments, delete guard",flush=True)
        next((Path(directory)/"audit-archive").glob("*.jsonl")).write_bytes(b"broken")
        check(1)
if __name__=="__main__":
    main()
