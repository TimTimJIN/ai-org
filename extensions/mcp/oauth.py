"""OAuth codes + PKCE via the SDK; consent is approved ONLY by the local operator CLI.

No remote password login, automatic grants, DCR, or token passthrough. Clients are
pre-registered and bound to one project. Only SHA256 token digests are persisted.
"""
import json
import secrets
import time
from functools import wraps
from contextvars import ContextVar

from mcp.server.auth.provider import (AccessToken, AuthorizationCode, AuthorizeError,
                                      RefreshToken, TokenError, construct_redirect_uri)
from mcp.shared.auth import OAuthClientInformationFull, OAuthToken
from storage import digest

SCOPES = ["cases:read", "cases:write", "research:run", "artifacts:read", "cases:control"]
SESSION_IDLE_SECONDS = 180 * 86400
PC_SCOPE = "pc:run"  # Never included in new installations by default.
request_source = ContextVar("oauth_request_source", default="local")


def offload(function):
    @wraps(function)
    async def run(*args, **kwargs):
        import anyio
        return await anyio.to_thread.run_sync(lambda: function(*args, **kwargs))
    return run


class OAuth:
    def __init__(self, state, config):
        self.state, self.config = state, config
        self.resource = config["public_url"].rstrip("/") + "/mcp"

    async def get_client(self, client_id):
        client = self.config["clients"].get(client_id)
        if not client or not client.get("enabled", True):
            return None
        return OAuthClientInformationFull(
            client_id=client_id, client_name="ai-org " + client["project"],
            redirect_uris=client["redirect_uris"], token_endpoint_auth_method="none",
            grant_types=["authorization_code", "refresh_token"], response_types=["code"],
            scope=" ".join(client["scopes"]))

    async def register_client(self, client_info):
        raise NotImplementedError("Use local configuration")

    @offload
    def authorize(self, client, params):
        settings = self.config["clients"][client.client_id]
        if params.resource != self.resource or not params.code_challenge:
            raise AuthorizeError("invalid_request", "Exact MCP resource and PKCE required")
        scopes = params.scopes or settings["scopes"]
        if not set(scopes) <= set(settings["scopes"]) or not scopes:
            raise AuthorizeError("invalid_scope", "Scope not allowed")
        capability = secrets.token_urlsafe(32)
        data = {**params.model_dump(mode="json"), "scopes": scopes,
                "source": request_source.get(),
                "project": settings["project"], "status": "pending",
                "approval_proof": digest(digest("approve:" + capability)[:8].upper())}
        with self.state.connect() as db:
            db.execute("DELETE FROM oauth WHERE expires < ?", (time.time(),))
            if db.execute("SELECT COUNT(*) FROM oauth WHERE kind='pending' AND json_extract(data,'$.source')=?", (data["source"],)).fetchone()[0] >= 8:
                raise AuthorizeError("temporarily_unavailable", "Too many pending requests from this source")
            if db.execute("SELECT COUNT(*) FROM oauth WHERE kind='pending'").fetchone()[0] >= 100:
                raise AuthorizeError("temporarily_unavailable", "Too many pending requests")
            db.execute("INSERT INTO oauth VALUES(?,?,?,?,?)",
                       ("pending", digest(capability), client.client_id, json.dumps(data), time.time() + 300))
            self.state.sample_event(db, client.client_id, settings["project"], "oauth.request", "", "pending")
        return self.config["public_url"].rstrip("/") + "/connect/" + capability

    def approve(self, request_id, project, code, scopes=None, *, pc=False):
        """Local operator must select the project printed in `pending`. Not an HTTP route."""
        with self.state.connect() as db:
            row = db.execute("SELECT * FROM oauth WHERE kind='pending' AND proof=? AND expires>?",
                             (request_id, time.time())).fetchone()
            if not row:
                raise ValueError("Request missing or expired")
            data = json.loads(row["data"])
            if (data["project"] != project or data["status"] != "pending" or
                    not secrets.compare_digest(data["approval_proof"], digest(code.upper()))):
                raise ValueError("Project mismatch or request already approved")
            if scopes is not None:
                if not scopes or not set(scopes) <= set(data["scopes"]):
                    raise ValueError("Only a nonempty subset of requested scopes may be approved")
                data["scopes"] = scopes
            if pc:
                policy = self.config.get("pc", {})
                if policy.get("client") != row["client"] or not set(SCOPES) <= set(data["scopes"]):
                    raise ValueError("PC permission requires the designated owner and all base scopes")
                data["pc_operations"] = policy["operations"]
                self.state.event(db, "local-operator", project, "pc.approve", row["client"], "ok")
            data["continuous"] = self.config["clients"][row["client"]].get("continuous_refresh") is True
            data["status"] = "approved"
            db.execute("UPDATE oauth SET data=? WHERE kind='pending' AND proof=?",
                       (json.dumps(data), request_id))
            self.state.event(db, "local-operator", project, "oauth.approve", row["client"], "ok")

    def connect(self, capability):
        with self.state.connect() as db:
            row = db.execute("SELECT * FROM oauth WHERE kind='pending' AND proof=? AND expires>?",
                             (digest(capability), time.time())).fetchone()
            if not row:
                return None, None
            data = json.loads(row["data"])
            if data["status"] != "approved":
                return data, None
            code = secrets.token_urlsafe(32)
            stored = {k: data[k] for k in ("scopes", "code_challenge", "redirect_uri",
                      "redirect_uri_provided_explicitly", "resource")}
            stored.update(client_id=row["client"], subject=data["project"], expires_at=time.time() + 60)
            stored["continuous"] = data.get("continuous", False)
            stored["pc_operations"] = data.get("pc_operations", [])
            db.execute("INSERT INTO oauth VALUES(?,?,?,?,?)", ("code", digest(code), row["client"],
                       json.dumps(stored), stored["expires_at"]))
            db.execute("DELETE FROM oauth WHERE kind='pending' AND proof=?", (row["proof"],))
            self.state.event(db, row["client"], data["project"], "oauth.code_issue", "", "ok")
            return data, construct_redirect_uri(data["redirect_uri"], code=code, state=data.get("state"))

    def load(self, kind, token, client=None):
        if not isinstance(token, str) or len(token) > 512:
            return None
        with self.state.connect() as db:
            row = db.execute("SELECT * FROM oauth WHERE kind=? AND proof=? AND expires>?",
                             (kind, digest(token), time.time())).fetchone()
            if row is None and kind == "refresh":
                used = db.execute("SELECT data FROM oauth WHERE kind='used_refresh' AND proof=? AND expires>?",
                                  (digest(token), time.time())).fetchone()
                if used:
                    data = json.loads(used[0])
                    # A rotated token has been replayed: revoke the new family too.
                    db.execute("DELETE FROM oauth WHERE json_extract(data,'$.family')=? AND kind!='used_refresh'", (data["family"],))
                    self.state.event(db, "oauth", data["subject"], "oauth.refresh_replay", "", "revoked")
        if not row or (client and row["client"] != client.client_id):
            return None
        settings = self.config["clients"].get(row["client"], {})
        data = json.loads(row["data"])
        if (not settings.get("enabled", False) or settings.get("project") != data.get("subject") or
                not set(data["scopes"]) <= set(settings["scopes"]) or data["resource"] != self.resource):
            return None
        return data

    async def load_authorization_code(self, client, authorization_code):
        import anyio
        data = await anyio.to_thread.run_sync(self.load, "code", authorization_code, client)
        return AuthorizationCode(code=authorization_code, **data) if data else None

    async def load_refresh_token(self, client, refresh_token):
        import anyio
        data = await anyio.to_thread.run_sync(self.load, "refresh", refresh_token, client)
        return RefreshToken(token=refresh_token, **data) if data else None

    async def load_access_token(self, token):
        import anyio
        data = await anyio.to_thread.run_sync(self.load, "access", token)
        return AccessToken(token=token, **data) if data else None

    def issue(self, db, client_id, subject, scopes, family, family_expires=None, pc_operations=None, *, continuous=False):
        access, refresh = secrets.token_urlsafe(32), secrets.token_urlsafe(32)
        now = int(time.time())
        if continuous and self.config["clients"][client_id].get("continuous_refresh") is not True:
            raise TokenError("invalid_grant", "Continuous session disabled")
        family_expires = now + SESSION_IDLE_SECONDS if continuous else (family_expires or now + 7 * 86400)
        refresh_lifetime = SESSION_IDLE_SECONDS if continuous else 86400
        for kind, token, lifetime in (("access", access, 900), ("refresh", refresh, refresh_lifetime)):
            expires = min(now + lifetime, family_expires)
            data = {"client_id": client_id, "subject": subject, "scopes": scopes,
                    "resource": self.resource, "expires_at": expires, "family": family,
                    "family_expires_at": family_expires, "continuous": continuous,
                    "pc_operations": (pc_operations or []) if set(SCOPES) <= set(scopes) else []}
            db.execute("INSERT INTO oauth VALUES(?,?,?,?,?)",
                       (kind, digest(token), client_id, json.dumps(data), expires))
        self.state.event(db, client_id, subject, "oauth.issue", "", "ok")
        return OAuthToken(access_token=access, refresh_token=refresh, token_type="Bearer",
                          expires_in=min(900, max(0, family_expires - int(time.time()))), scope=" ".join(scopes))

    @offload
    def exchange_authorization_code(self, client, authorization_code):
        with self.state.connect() as db:
            row = db.execute("DELETE FROM oauth WHERE kind='code' AND proof=? AND expires>? RETURNING data",
                             (digest(authorization_code.code), time.time())).fetchone()
            if not row:
                raise TokenError("invalid_grant", "Code already used or expired")
            grant = json.loads(row[0])
            return self.issue(db, client.client_id, authorization_code.subject,
                              authorization_code.scopes, secrets.token_hex(16),
                              pc_operations=grant.get("pc_operations"), continuous=grant.get("continuous", False))

    @offload
    def exchange_refresh_token(self, client, refresh_token, scopes):
        with self.state.connect() as db:
            row = db.execute("SELECT * FROM oauth WHERE kind='refresh' AND proof=? AND expires>?",
                             (digest(refresh_token.token), time.time())).fetchone()
            if not row:
                raise TokenError("invalid_grant", "Refresh token already used or expired")
            data = json.loads(row["data"])
            scopes = data["scopes"] if scopes is None else scopes
            if not scopes or not set(scopes) <= set(data["scopes"]):
                raise TokenError("invalid_scope", "Scope expansion is forbidden")
            db.execute("DELETE FROM oauth WHERE json_extract(data,'$.family')=? AND kind!='used_refresh'", (data["family"],))
            db.execute("DELETE FROM oauth WHERE kind='used_refresh' AND expires<=?", (time.time(),))
            db.execute("INSERT INTO oauth VALUES(?,?,?,?,?)", ("used_refresh", row["proof"], row["client"], row["data"], row["expires"]))
            return self.issue(db, client.client_id, refresh_token.subject, scopes, data["family"],
                              data["family_expires_at"], data.get("pc_operations"),
                              continuous=data.get("continuous", False))

    @offload
    def revoke_token(self, token):
        with self.state.connect() as db:
            row = db.execute("SELECT data FROM oauth WHERE proof=?", (digest(token.token),)).fetchone()
            if row:
                data = json.loads(row[0])
                db.execute("DELETE FROM oauth WHERE json_extract(data,'$.family')=?", (data["family"],))
                self.state.event(db, token.client_id, token.subject, "oauth.revoke", "", "ok")

    def revoke_client(self, client_id):
        with self.state.connect() as db:
            db.execute("DELETE FROM oauth WHERE client=?", (client_id,))
            db.execute("UPDATE jobs SET status='cancelled',task='',detail='Client revoked',updated=? WHERE status='queued' AND id IN (SELECT id FROM job_authority WHERE client=?)", (time.time(), client_id))
            db.execute("DELETE FROM job_authority WHERE client=?", (client_id,))
            self.state.event(db, "local-operator", "", "oauth.revoke_client", client_id, "ok")
