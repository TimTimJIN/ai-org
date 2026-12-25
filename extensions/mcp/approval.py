"""Local second factor. Only encrypted, single-request proofs enter MCP."""
import base64
import json
from pathlib import Path
import re
import secrets
import time

from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric import padding, rsa
from cryptography.hazmat.primitives.twofactor.totp import TOTP
from mcp.types import CallToolResult, TextContent

import remote_pc
from storage import digest


def protect(data):
    import win32crypt
    return win32crypt.CryptProtectData(data, "ai-org Remote", None, None, None, 1)


def unlock(path):
    import win32crypt
    return win32crypt.CryptUnprotectData(path.read_bytes(), None, None, None, 1)[1]


def initialize(directory):
    path = Path(directory) / "approval-key.dpapi"
    if not path.exists():
        key = rsa.generate_private_key(public_exponent=65537, key_size=3072)
        encoded = key.private_bytes(serialization.Encoding.DER, serialization.PrivateFormat.PKCS8,
                                    serialization.NoEncryption())
        with path.open("xb") as f:
            f.write(protect(encoded))


def match(seed, value, now):
    if not isinstance(value, str) or not re.fullmatch("[0-9]{6}", value):
        return -1
    generator = TOTP(seed, 6, hashes.SHA1(), 30)
    step = int(now // 30)
    for t in (step, step-1):
        if secrets.compare_digest(generator.generate(t*30), value.encode("ascii")):
            return t
    return -1


def review(code, data):
    # Hash exactly the strings displayed in the component (no HTML or markdown).
    args = data["args"]
    actions = {"excel": "Excel 新規作成", "powerpoint": "PowerPoint 新規作成",
               "browser": "許可サイトの閲覧", "claude_app": "Claude アプリへ送信",
               "gemini_app": "Gemini アプリへ送信", "research": "Claude と Gemini へ送信",
               "codex": "Codex にコード案を依頼", "claude_code": "Claude Code にコード案を依頼"}
    action = actions[args["operation"]] if "operation" in args else "外部 AI に調査を依頼 • " + args["profile"]
    import unicodedata
    task = "".join(c if unicodedata.category(c)[0] != "C" or c == "\n" else ascii(c)
                   for c in args["task"])
    return "\n".join((action, "プロジェクト　" + data["project"], "案件　" + args["case_id"], code,
                      "依頼内容", task, "", "依頼キー　" + args["request_key"],
                      "操作　" + args.get("operation", "request_research"),
                      "照合値　" + digest(json.dumps(data, sort_keys=True))))


class Factor:
    def __init__(self, service):
        self.service = service
        self.directory = service.state.directory
        self.seed = self.directory / "authenticator.dpapi"
        self.key = serialization.load_der_private_key(unlock(self.directory / "approval-key.dpapi"), None)
        raw = self.key.public_key().public_bytes(serialization.Encoding.DER,
                                                serialization.PublicFormat.SubjectPublicKeyInfo)
        self.public = base64.b64encode(raw).decode("ascii")
        self.uri = "ui://ai-org/approve-" + digest(self.public)[:16] + "-v1.html"

    def html(self):
        return Path(__file__).with_name("approval.html").read_text("utf8").replace("__KEY__", self.public)

    def output(self, result):
        meta = {}
        if result.get("status") == "pending_local_approval" and self.seed.is_file():
            code = result["code"]
            with self.service.state.connect() as db:
                data = remote_pc.pending(self.service, db, code)
            meta["review"] = review(code, data)
            result = dict(result, status="pending_approval",
                          message="Review in the ai-org approval card. Never ask for a six-digit code in chat. Local approval remains available. Retry unchanged to retrieve job_id.")
        return CallToolResult(content=[TextContent(type="text", text=json.dumps(result))], _meta=meta)

    def submit(self, token, sealed):
        service = self.service
        denied = {"status": "denied"}
        if (not token or token.resource != service.config["public_url"].rstrip("/") + "/mobile/mcp"
                or token.client_id != service.config["pc"]["client"] or not self.seed.is_file()
                or not set(remote_pc.SCOPES) <= set(token.scopes)
                or not token.expires_at or token.expires_at <= time.time()):
            return denied
        with service.state.connect() as db:
            now = time.time()
            row = db.execute("SELECT data FROM oauth WHERE kind='otp_limit' AND proof='owner'").fetchone()
            limit = json.loads(row[0]) if row else {"failures": [], "last": -1}
            limit["failures"] = [t for t in limit["failures"] if t > now-900]
            if len(limit["failures"]) >= 5:
                return {"status": "locked"}
            try:
                if len(sealed) != 512:
                    raise ValueError()
                message = self.key.decrypt(base64.b64decode(sealed, validate=True),
                    padding.OAEP(mgf=padding.MGF1(hashes.SHA256()), algorithm=hashes.SHA256(), label=None))
                payload = json.loads(message)
                code = payload["code"]
                if not re.fullmatch("[A-F0-9]{12}", code):
                    raise ValueError()
                data = remote_pc.pending(service, db, code)
                if (data["project"] != token.subject or not secrets.compare_digest(
                        digest(review(code, data)), payload["hash"])):
                    raise ValueError()
                enrolled = json.loads(unlock(self.seed))
                if enrolled["binding"] != remote_pc.binding(service.config):
                    raise ValueError()
                step = match(base64.b32decode(enrolled["seed"]), payload["otp"], now)
                if step <= max(limit["last"], enrolled["step"]):
                    raise ValueError()
            except Exception:
                limit["failures"].append(now)
                response = denied
                service.state.event(db, token.client_id, token.subject, "otp.check", "", "denied")
            else:
                limit["last"] = step
                response = remote_pc.commit(service, db, code, data, "owner-otp")
            db.execute("INSERT OR REPLACE INTO oauth VALUES('otp_limit','owner',?,?,?)",
                       ("!factor", json.dumps(limit), now + 86400))
            return response
