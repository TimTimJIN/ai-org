"""Opt-in resource server for one Google owner and one Auth0 client."""
import asyncio
import hashlib
import re
import secrets
import time

import httpx
import jwt
from mcp.server.auth.provider import AccessToken

from oauth import SCOPES


class OwnerVerifier:
    def __init__(self, config):
        settings = config["auth0"]
        self.resource = f"http://127.0.0.1:{config['port']}/mobile/mcp"
        if (config["public_url"].rstrip("/") + "/mobile/mcp" != self.resource or
                not isinstance(settings, dict) or
                set(settings) != {"domain", "client_id", "owner_hash", "local_client", "scopes"}):
            raise ValueError("Expected loopback MCP and explicit Auth0 mapping")
        domain = settings["domain"]
        self.client = settings["client_id"]
        self.owner = settings["owner_hash"]
        self.local = settings["local_client"]
        self.scopes = settings["scopes"]
        policy = config["clients"].get(self.local)
        if (not re.fullmatch(r"[a-z0-9-]+(?:\.[a-z0-9-]+)*\.auth0\.com", domain)
                or not re.fullmatch(r"[A-Za-z0-9_-]{8,128}", self.client)
                or not re.fullmatch(r"[a-f0-9]{64}", self.owner)
                or not policy or policy["enabled"] is not True
                or not isinstance(self.scopes, list) or not self.scopes
                or not set(self.scopes) <= set(SCOPES).intersection(policy["scopes"])):
            raise ValueError("Invalid owner, client or local scope policy")
        self.project = policy["project"]
        self.issuer = "https://" + domain + "/"
        self.lock = asyncio.Lock()
        self.keys = {}
        self.expires = self.retry = 0

    async def signing_key(self, kid):
        async with self.lock:
            now = time.monotonic()
            if now >= self.expires or kid not in self.keys:
                if now < self.retry:
                    raise KeyError("Unknown or expired signing key")
                self.retry = now + 30
                async with httpx.AsyncClient(timeout=5, trust_env=False, follow_redirects=False) as http:
                    res = await http.get(self.issuer + ".well-known/jwks.json")
                    res.raise_for_status()
                    keys = res.json()["keys"]
                    self.keys = {k["kid"]: jwt.PyJWK.from_dict(k, algorithm="RS256").key
                                 for k in keys if isinstance(k, dict) and k.get("use") == "sig"
                                 and k.get("kty") == "RSA" and k.get("alg", "RS256") == "RS256"}
                    self.expires = now + 300
            return self.keys[kid]

    async def verify_token(self, token):
        try:
            if len(token) > 8192:
                return None
            header = jwt.get_unverified_header(token)
            if header["alg"] != "RS256" or not isinstance(header["kid"], str):
                return None
            claims = jwt.decode(token, await self.signing_key(header["kid"]), algorithms=["RS256"],
                                issuer=self.issuer, audience=self.resource,
                                options={"require": ["exp", "iat", "sub", "scope"]})
            sub = claims["sub"]
            if (not isinstance(sub, str) or not re.fullmatch(r"google-oauth2\|[0-9]{5,40}", sub)
                    or not secrets.compare_digest(hashlib.sha256(sub.encode()).hexdigest(), self.owner)):
                return None
            clients = [claims[k] for k in ("azp", "client_id") if k in claims]
            if (not clients or any(c != self.client for c in clients)
                    or not isinstance(claims["scope"], str)
                    or not set(self.scopes) <= set(claims["scope"].split())):
                return None
            # Map to the local ACL only. Never import remote project names or pc:run.
            return AccessToken(token=token, client_id=self.local, scopes=self.scopes,
                               expires_at=claims["exp"], resource=self.resource, subject=self.project)
        except (jwt.PyJWTError, KeyError, ValueError, TypeError, OverflowError, httpx.HTTPError):
            return None

    load_access_token = verify_token
