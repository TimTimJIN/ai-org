"""Local operator commands. Never expose this CLI as an MCP tool or HTTP endpoint."""
import argparse
import json
import os
from pathlib import Path
import subprocess
import sqlite3
import sys
import time
import secrets

from server import load_config, SCOPES, State, OAuth, Service, ID


def protect(directory):
    directory = Path(directory)
    directory.mkdir(parents=True, exist_ok=True)
    if os.name == "nt":
        user = subprocess.check_output(["whoami", "/user", "/fo", "csv", "/nh"], text=True).strip()
        import csv
        sid = next(csv.reader([user]))[1]
        # User and SYSTEM only. Protect before creating config, DB, or claim tokens.
        subprocess.run(["icacls", str(directory), "/inheritance:r", "/grant:r",
                        f"*{sid}:(OI)(CI)F", "*S-1-5-18:(OI)(CI)F"], check=True, capture_output=True)
    else:
        directory.chmod(0o700)


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--config", required=True)
    sub = parser.add_subparsers(dest="command", required=True)
    init = sub.add_parser("init")
    init.add_argument("--data", required=True)
    init.add_argument("--public-url", default="http://127.0.0.1:8766")
    init.add_argument("--project", default="default")
    init.add_argument("--port", type=int, default=8766)
    sub.add_parser("pending")
    sub.add_parser("approve-remote")
    approve = sub.add_parser("approve")
    approve.add_argument("--request", required=True)
    approve.add_argument("--project", required=True)
    approve.add_argument("--pc", action="store_true", help="Allow configured desktop tasks for this owner login only")
    approve.add_argument("--code", required=True, help="8-character code shown only in the requesting browser")
    approve.add_argument("--scopes", help="Optional space-separated subset of requested scopes")
    confirm = sub.add_parser("confirm-case")
    confirm.add_argument("--draft", required=True)
    confirm.add_argument("--project", required=True)
    confirm.add_argument("--accept-digest", required=True, help="SHA256 from show-draft; confirms the exact displayed draft")
    show = sub.add_parser("show-draft")
    show.add_argument("--draft", required=True)
    show.add_argument("--project", required=True)
    bind = sub.add_parser("bind-case")
    bind.add_argument("--case", required=True)
    bind.add_argument("--project", required=True)
    publish = sub.add_parser("publish")
    publish.add_argument("--case", required=True)
    publish.add_argument("--project", required=True)
    publish.add_argument("--name", required=True)
    revoke = sub.add_parser("revoke-client")
    revoke.add_argument("--client", required=True)
    sub.add_parser("verify-audit")
    sub.add_parser("archive-audit")
    sub.add_parser("status")
    args = parser.parse_args(argv)
    path = Path(args.config).resolve()
    if args.command == "init":
        if path.exists() or not ID.fullmatch(args.project):
            raise ValueError("Config exists or invalid project")
        if path.parent.exists() and any(path.parent.iterdir()):
            raise ValueError("init requires a new or empty dedicated directory; existing directory ACLs are not changed")
        protect(path.parent)
        client_id = "ai-org-" + args.project + "-" + secrets.token_hex(12)
        config = {"schema_version": 1, "data": str(Path(args.data).resolve()),
                  "state": str(path.parent / "private"), "public_url": args.public_url.rstrip("/"),
                  "port": args.port,
                  "projects": {args.project: {"profiles": ["claude"]}},
                  "clients": {client_id: {"project": args.project, "enabled": True,
                      "redirect_uris": ["https://chatgpt.com/connector_platform_oauth_redirect"],
                      "scopes": SCOPES}},
                  "profiles": {"claude": {"enabled": True,
                      "author": {"mode": "claude-cli"}, "reviewer": {"mode": "claude-cli"},
                      "max_reviews": 2, "max_minutes": 30, "turn_minutes": 10}}}
        # Validate before publishing; use a temporary file in the protected directory.
        temp = path.with_suffix(".pending")
        try:
            with temp.open("x", encoding="utf-8") as stream:
                json.dump(config, stream, ensure_ascii=False, indent=2)
            load_config(temp)
            os.rename(temp, path)
        finally:
            temp.unlink(missing_ok=True)
        protect(config["state"])
        State(config["state"])
        print(json.dumps({"config": str(path), "client_id": client_id,
                          "mcp_url": config["public_url"] + "/mcp", "api_enabled": False}))
        return
    config = load_config(path)
    state = State(config["state"])
    auth, service = OAuth(state, config), Service(state, config)
    if args.command == "approve-remote":
        import remote_pc
        remote_pc.console(service)
    elif args.command == "pending":
        with state.connect() as db:
            pending = []
            for row in db.execute("SELECT * FROM oauth WHERE kind='pending' AND expires>?", (time.time(),)):
                data = json.loads(row["data"])
                pending.append({"request": row["proof"], "client": row["client"], "project": data["project"],
                                "scopes": data["scopes"], "redirect_uri": data["redirect_uri"],
                                "expires": row["expires"], "status": data["status"]})
            drafts = [{"project": r["project"], **json.loads(r["result"])} for r in db.execute("SELECT project,result FROM requests")
                      if "draft_id" in json.loads(r["result"])]
        print(json.dumps({"connections": pending, "registrations": drafts}, ensure_ascii=False, indent=2))
    elif args.command == "approve":
        auth.approve(args.request, args.project, args.code, args.scopes.split() if args.scopes is not None else None, pc=args.pc)
        print("Approved this connection; return to the browser.")
    elif args.command in ("confirm-case", "show-draft", "bind-case", "publish"):
        if args.project not in config["projects"]:
            raise ValueError("Unknown project")
        with state.connect() as db:
            if args.command in ("confirm-case", "show-draft"):
                row = db.execute("SELECT result FROM requests WHERE project=? AND json_extract(result,'$.draft_id')=?", (args.project, args.draft)).fetchone()
                if not row:
                    raise ValueError("Draft not registered by this project")
                case_id = "case-" + args.draft
                from workspace_hub import bounded_text
                from case_guide import parse_case_draft
                from hashlib import sha256
                draft = parse_case_draft(bounded_text(service.store.inbox / (args.draft + ".json")).encode("utf-8"))
                fingerprint = sha256(json.dumps(draft, sort_keys=True, ensure_ascii=True).encode()).hexdigest()
                if args.command == "show-draft":
                    print(json.dumps({"draft": draft, "accept_digest": fingerprint}, ensure_ascii=True, indent=2))
                    return
                if args.accept_digest != fingerprint:
                    raise ValueError("Draft changed or confirmation digest missing; run show-draft and review again")
                if not service.store.folder(case_id).exists():
                    service.store.create(**draft, draft_id=args.draft)
                service.store.read(case_id)
                db.execute("INSERT OR IGNORE INTO cases VALUES(?,?)", (case_id, args.project))
                service.case(db, args.project, case_id)
                state.event(db, "local-operator", args.project, "case.confirm", case_id, "ok")
                print(case_id)
            elif args.command == "bind-case":
                service.store.read(args.case)
                old = db.execute("SELECT project FROM cases WHERE case_id=?", (args.case,)).fetchone()
                if old and old[0] != args.project:
                    raise ValueError("Case already belongs to another project")
                db.execute("INSERT OR IGNORE INTO cases VALUES(?,?)", (args.case, args.project))
                state.event(db, "local-operator", args.project, "case.bind", args.case, "ok")
                print("Case shared with project")
            else:
                print(service.publish(db, args.project, args.case, args.name))
    elif args.command == "revoke-client":
        auth.revoke_client(args.client)
        print("All pending grants and tokens revoked for client")
    elif args.command == "verify-audit":
        print(json.dumps(state.verify_audit()))
    elif args.command == "archive-audit":
        import msvcrt
        with (Path(config["state"]) / "server.lock").open("a+b") as stream:
            stream.seek(0)
            try:
                msvcrt.locking(stream.fileno(), msvcrt.LK_NBLCK, 1)
            except OSError:
                raise ValueError("Stop the MCP server before archiving audit") from None
            print(json.dumps(state.archive_audit()))
    elif args.command == "status":
        with state.connect() as db:
            jobs = [dict(r) for r in db.execute("SELECT id,project,status,detail,updated FROM jobs ORDER BY created DESC LIMIT 30")]
        print(json.dumps({"mcp_url": auth.resource, "jobs": jobs, "audit": state.verify_audit()}, indent=2))


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError, sqlite3.Error, subprocess.SubprocessError) as error:
        print("ai-org MCP: " + str(error), file=sys.stderr)
        raise SystemExit(1)
