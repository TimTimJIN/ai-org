"""Private MCP state. No model text or credentials are written to the audit trail."""
from contextlib import closing
from hashlib import sha256
import json
import os
from pathlib import Path
import sqlite3
import time
import uuid


def digest(value):
    return sha256(value.encode()).hexdigest()


class Transaction:
    """Avoid generator context managers mutating frozen SDK error tracebacks."""
    def __init__(self, path):
        self.path = path

    def __enter__(self):
        self.db = sqlite3.connect(self.path, timeout=15)
        self.db.row_factory = sqlite3.Row
        try:
            self.db.execute("PRAGMA foreign_keys=ON")
            self.db.execute("BEGIN IMMEDIATE")
        except BaseException:
            self.db.close()
            raise
        return self.db

    def __exit__(self, exc_type, exc_value, traceback):
        try:
            if exc_type is None:
                self.db.commit()
            else:
                self.db.rollback()
        finally:
            self.db.close()
        return False


class State:
    ROTATE_AFTER = 5000
    def __init__(self, directory):
        self.directory = Path(directory).resolve()
        self.directory.mkdir(parents=True, exist_ok=True)
        self.path = self.directory / "state.sqlite3"
        with self.connect() as db:
            db.executescript("""
                CREATE TABLE IF NOT EXISTS oauth (
                    kind TEXT, proof TEXT, client TEXT, data TEXT, expires REAL,
                    PRIMARY KEY(kind, proof));
                CREATE TABLE IF NOT EXISTS cases (
                    case_id TEXT PRIMARY KEY, project TEXT NOT NULL);
                CREATE TABLE IF NOT EXISTS requests (
                    project TEXT, key TEXT, fingerprint TEXT, result TEXT,
                    PRIMARY KEY(project, key));
                CREATE INDEX IF NOT EXISTS request_draft ON requests(project,json_extract(result,'$.draft_id'));
                CREATE TABLE IF NOT EXISTS jobs (
                    id TEXT PRIMARY KEY, project TEXT, case_id TEXT, profile TEXT,
                    task TEXT, status TEXT, detail TEXT, created REAL, updated REAL);
                CREATE TABLE IF NOT EXISTS job_authority (
                    id TEXT PRIMARY KEY, client TEXT, control_id TEXT);
                CREATE TABLE IF NOT EXISTS pc_authority (
                    id TEXT PRIMARY KEY, family TEXT NOT NULL);
                CREATE TABLE IF NOT EXISTS remote_pauses (
                    case_id TEXT PRIMARY KEY, project TEXT, request_id TEXT);
                CREATE TABLE IF NOT EXISTS artifacts (
                    id TEXT PRIMARY KEY, project TEXT, case_id TEXT, name TEXT,
                    size INTEGER, sha256 TEXT);
                CREATE TABLE IF NOT EXISTS audit (
                    seq INTEGER PRIMARY KEY, at REAL, actor TEXT, project TEXT,
                    action TEXT, target TEXT, outcome TEXT, previous TEXT, hash TEXT);
                CREATE TABLE IF NOT EXISTS audit_anchor (id INTEGER PRIMARY KEY CHECK(id=1), seq INTEGER, hash TEXT);
                INSERT OR IGNORE INTO audit_anchor VALUES(1,0,'0000000000000000000000000000000000000000000000000000000000000000');
                CREATE TABLE IF NOT EXISTS audit_segments (name TEXT PRIMARY KEY, sha256 TEXT, last_seq INTEGER);
                CREATE TABLE IF NOT EXISTS audit_samples (key TEXT PRIMARY KEY, at REAL);
                CREATE TRIGGER IF NOT EXISTS audit_no_update BEFORE UPDATE ON audit
                    BEGIN SELECT RAISE(ABORT, 'append only'); END;
                CREATE TRIGGER IF NOT EXISTS audit_no_delete BEFORE DELETE ON audit
                    BEGIN SELECT RAISE(ABORT, 'append only'); END;
            """)

    def connect(self):
        return Transaction(self.path)

    def event(self, db, actor, project, action, target, outcome):
        last = db.execute("SELECT seq,hash FROM audit ORDER BY seq DESC LIMIT 1").fetchone()
        anchor = db.execute("SELECT seq,hash FROM audit_anchor WHERE id=1").fetchone()
        if last and last[0] - anchor[0] >= self.ROTATE_AFTER:
            self._archive_rows(db)
        last = last or anchor
        previous = last[1]
        values = [time.time(), actor, project, action, target, outcome, previous]
        proof = digest(json.dumps(values, ensure_ascii=True, separators=(",", ":")))
        db.execute("INSERT INTO audit(seq,at,actor,project,action,target,outcome,previous,hash) "
                   "VALUES(?,?,?,?,?,?,?,?,?)", [last[0] + 1, *values, proof])

    def sample_event(self, db, actor, project, action, target, outcome):
        key = json.dumps([actor, project, action, outcome])
        old = db.execute("SELECT at FROM audit_samples WHERE key=?", (key,)).fetchone()
        if not old or time.time() - old[0] >= 60:
            self.event(db, actor, project, action, target, outcome)
            db.execute("INSERT OR REPLACE INTO audit_samples VALUES(?,?)", (key, time.time()))

    def audit(self, actor, project, action, target, outcome):
        with self.connect() as db:
            self.event(db, actor, project, action, target, outcome)

    def verify_audit(self):
        previous = "0" * 64
        with self.connect() as db:
            rows = db.execute("SELECT * FROM audit ORDER BY seq").fetchall()
            segments = db.execute("SELECT * FROM audit_segments ORDER BY last_seq").fetchall()
        archived = []
        for segment in segments:
            path = self.directory / "audit-archive" / segment["name"]
            raw = path.read_bytes()
            if sha256(raw).hexdigest() != segment["sha256"]:
                raise ValueError("Audit archive changed")
            archived.extend(json.loads(line) for line in raw.decode("utf-8").splitlines())
        combined = archived + rows
        for seq, row in enumerate(combined, 1):
            values = [row[k] for k in ("at", "actor", "project", "action", "target", "outcome", "previous")]
            if (row["seq"] != seq or row["previous"] != previous or
                    row["hash"] != digest(json.dumps(values, ensure_ascii=True, separators=(",", ":")))):
                raise ValueError("audit chain invalid")
            previous = row["hash"]
        return {"events": len(combined), "head": previous, "segments": len(segments)}

    def archive_audit(self):
        """Local offline maintenance only. Retain every event and continue the chain."""
        self.verify_audit()
        with self.connect() as db:
            result = self._archive_rows(db)
        try:
            with closing(sqlite3.connect(self.path)) as db:
                db.execute("VACUUM")
        except sqlite3.Error:
            result["warning"] = "Archive committed; database compaction failed. Run verify-audit; records are retained."
        return result

    def _archive_rows(self, db):
        """Atomic segment rotation under the same DB write lock as append."""
        rows = [dict(row) for row in db.execute("SELECT * FROM audit ORDER BY seq")]
        if not rows:
            return {"archived": 0}
        directory = self.directory / "audit-archive"
        directory.mkdir(exist_ok=True)
        name = uuid.uuid4().hex + ".jsonl"
        path = directory / name
        raw = ("\n".join(json.dumps(r, separators=(",", ":")) for r in rows) + "\n").encode("utf-8")
        with path.open("xb") as stream:
            stream.write(raw)
            stream.flush()
            os.fsync(stream.fileno())
        db.execute("INSERT INTO audit_segments VALUES(?,?,?)", (name, sha256(raw).hexdigest(), rows[-1]["seq"]))
        db.execute("UPDATE audit_anchor SET seq=?,hash=? WHERE id=1", (rows[-1]["seq"], rows[-1]["hash"]))
        db.execute("DROP TRIGGER audit_no_delete")
        db.execute("DELETE FROM audit")
        db.execute("CREATE TRIGGER audit_no_delete BEFORE DELETE ON audit BEGIN SELECT RAISE(ABORT, 'append only'); END")
        return {"archived": len(rows), "file": name, "head": rows[-1]["hash"]}
