"""Exercise only freshly generated temporary files. No production DB."""
import hashlib
import json
import os
from pathlib import Path
import sqlite3
import subprocess
import sys
import tempfile
import time
from concurrent.futures import ThreadPoolExecutor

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
        # Keep the legacy transaction uncommitted until the Go process
        # reaches its append. Check exact ordering and both archive references.
        with ThreadPoolExecutor(max_workers=1) as pool:
            with state.connect() as db:
                assert db.in_transaction  # State.connect already holds BEGIN IMMEDIATE
                state.event(db,"legacy","one","fixture","overlap","ok")
                run_go=pool.submit(check,"mixed")
                deadline=time.monotonic()+60
                while not (Path(directory)/"go-start").exists():
                    if run_go.done():
                        run_go.result()
                        raise RuntimeError("missing writer marker")
                    if time.monotonic()>deadline:
                        raise TimeoutError("writer rendezvous")
                    time.sleep(.01)
                time.sleep(.25)
                if run_go.done():
                    raise RuntimeError("writer did not wait")
            run_go.result()
        if state.verify_audit()["events"]!=5006:
            raise ValueError("mixed chain readback failed")
        with state.connect() as db:
            observed=[tuple(row) for row in db.execute(
                "SELECT seq,actor,action FROM audit WHERE seq>=5005 ORDER BY seq")]
            if observed!=[(5005,"legacy","fixture"),(5006,"client","get_job")]:
                raise ValueError("mixed order mismatch")
        print("PASS mixed legacy/Go writers and archive inventory",flush=True)
        with ThreadPoolExecutor(max_workers=1) as pool:
            run_go=pool.submit(check,"reverse")
            deadline=time.monotonic()+60
            while not (Path(directory)/"go-held").exists():
                if run_go.done():
                    run_go.result()
                    raise RuntimeError("missing lock marker")
                if time.monotonic()>deadline:
                    raise TimeoutError("maintenance rendezvous")
                time.sleep(.01)
            (Path(directory)/"legacy-start").touch()
            start=time.monotonic()
            state.audit("legacy","one","fixture","reverse","ok")
            if time.monotonic()-start<.1:
                raise RuntimeError("missing legacy wait")
            run_go.result()
        report=state.verify_audit()
        if (report["events"],report["segments"])!=(5007,3):
            raise ValueError("reverse rotation mismatch")
        with state.connect() as db:
            check("busy")
        if state.verify_audit()!=report:
            raise ValueError("timed out writer changed history")
        check("retry")
        if state.verify_audit()["events"]!=5008:
            raise ValueError("retry mismatch")
        with state.connect() as db:
            if db.execute("SELECT count(*) FROM audit WHERE actor='retry'").fetchone()[0]!=1:
                raise ValueError("retry count mismatch")
        print("PASS reverse contention, timeout unchanged, single explicit retry",flush=True)
        with state.connect() as db:
            state.sample_event(db,"legacy","one","oauth.request","","pending")
        check("maintenance")
        with state.connect() as db:
            state.sample_event(db,"native","one","oauth.request","","pending")
        report=state.verify_audit()
        if (report["events"],report["segments"])!=(5010,4):
            raise ValueError("sample or manual archive mismatch")
        state.audit("legacy","one","fixture","after-maintenance","ok")
        if state.verify_audit()["events"]!=5011:
            raise ValueError("append after manual archive failed")
        print("PASS bidirectional sample keys, manual archive and 5011 events",flush=True)
        next((Path(directory)/"audit-archive").glob("*.jsonl")).write_bytes(b"broken")
        check(1)
if __name__=="__main__":
    main()
