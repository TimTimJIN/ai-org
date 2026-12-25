"""Local, one-job approval for the owner-only endpoint. No bearer grants."""
import json
import secrets
import time
import unicodedata

from case_editing import CaseEditing
from oauth import SCOPES
from storage import digest
import pc_tasks


def enabled(config):
    pc = config.get("pc", {})
    owner = config.get("auth0", {})
    return (pc.get("remote_approval") is True and pc.get("client") == owner.get("local_client")
            and set(SCOPES) <= set(owner.get("scopes", [])))


def binding(config):
    return digest(json.dumps([config["auth0"], config["pc"], config["public_url"]], sort_keys=True))


def validate(service, db, actor, project, args):
    config = service.config
    if not enabled(config) or actor != config["pc"]["client"]:
        raise ValueError("Not enabled")
    if "operation" in args:
        if not pc_tasks.permitted(config, actor, project, args["operation"]):
            raise ValueError("Not enabled")
        pc_tasks.validate_task(args["operation"], args["task"])
    elif (config["pc"].get("authenticator") is not True or
          args["profile"] not in config["projects"][project]["profiles"] or
          not config["profiles"][args["profile"]]["enabled"]):
        raise ValueError("Research disabled")
    if len(args["task"]) > 12000:
        raise ValueError("Task too long")
    service.case(db, project, args["case_id"])
    editing = CaseEditing(service.store, args["case_id"])
    view = editing.control_view()
    if view["state"] != "active" or editing.current():
        raise ValueError("Case paused or busy")
    return view.get("request_id", "")


def propose(service, db, token, project, args):
    from service import ID
    if (token.resource != service.config["public_url"].rstrip("/") + "/mobile/mcp"
            or not set(SCOPES) <= set(token.scopes) or not ID.fullmatch(args["request_key"])):
        raise ValueError("Wrong authority")
    actor = token.client_id
    control = validate(service, db, actor, project, args)
    key = args["request_key"]
    old = db.execute("SELECT * FROM requests WHERE project=? AND key=?", (project, key)).fetchone()
    if old:
        if old["fingerprint"] != digest(json.dumps(["request_pc_task" if "operation" in args else "request_research", args], sort_keys=True)):
            raise ValueError("Different request")
        return json.loads(old["result"])
    now = time.time()
    db.execute("DELETE FROM oauth WHERE kind IN ('pc_pending','pc_one') AND expires<=?", (now,))
    record = dict(project=project, args=args, control=control, binding=binding(service.config))
    rows = db.execute("SELECT * FROM oauth WHERE kind='pc_pending' AND client=?", (actor,)).fetchall()
    for row in rows:
        other = json.loads(row["data"])
        if other["args"]["request_key"] == key:
            if other != record:
                raise ValueError("Different request")
            code, expires = row["proof"], row["expires"]
            break
    else:
        if len(rows) >= 10:
            raise ValueError("Too many requests")
        code, expires = secrets.token_hex(6).upper(), now + 300
        db.execute("INSERT INTO oauth VALUES('pc_pending',?,?,?,?)",
                   (code, actor, json.dumps(record), expires))
    return dict(status="pending_local_approval", operation=args.get("operation", "request_research"), code=code,
                expires_in=int(expires-now), message="Not queued. Owner must compare details and approve on the main PC. Retry identical request for job_id. Never approve via a tool.")


def pending(service, db, code):
    row = db.execute("SELECT * FROM oauth WHERE kind='pc_pending' AND proof=? AND expires>?",
                     (code, time.time())).fetchone()
    if not row:
        raise ValueError("Invalid or expired")
    data = json.loads(row["data"])
    if (data["binding"] != binding(service.config) or
            validate(service, db, row["client"], data["project"], data["args"]) != data["control"]):
        raise ValueError("Policy changed")
    return data


def approve(service, code, reviewed):
    with service.state.connect() as db:
        data = pending(service, db, code)
        if reviewed != data:
            raise ValueError("Request changed")
        return commit(service, db, code, data, "local-operator")


def commit(service, db, code, data, operator):
    actor = service.config["pc"]["client"]
    args, project = data["args"], data["project"]
    family = "one-" + secrets.token_hex(24)
    if db.execute("SELECT 1 FROM requests WHERE project=? AND key=?",
                  (project, args["request_key"])).fetchone():
        raise ValueError("Already used")
    if "operation" not in args:
        result = service.execute(db, project, "request_research", args, actor)
        db.execute("DELETE FROM oauth WHERE kind='pc_pending' AND proof=?", (code,))
        service.state.event(db, operator, project, "research.approve_one", result["job_id"], "ok")
        return result
    result = service.execute(db, project, "request_pc_task", args, actor, family)
    job = result["job_id"]
    grant = dict(binding=data["binding"], job=job, project=project, operation=args["operation"],
                 case_id=args["case_id"], task_hash=digest(args["task"]))
    db.execute("DELETE FROM oauth WHERE kind='pc_pending' AND proof=?", (code,))
    db.execute("INSERT INTO oauth VALUES('pc_one',?,?,?,?)",
               (family, actor, json.dumps(grant), time.time()+3600))
    service.state.event(db, operator, project, "pc.approve_one", job, "ok")
    return result


def authorized(db, config, job):
    if not enabled(config):
        return False
    row = db.execute("""SELECT o.client,o.data FROM job_authority a
        JOIN pc_authority p ON a.id=p.id JOIN oauth o ON o.client=a.client AND o.proof=p.family
        WHERE a.id=? AND o.kind='pc_one' AND o.expires>?""", (job["id"], time.time())).fetchone()
    if not row or not pc_tasks.permitted(config, row["client"], job["project"], job["profile"][3:]):
        return False
    return json.loads(row["data"]) == dict(binding=binding(config), job=job["id"], project=job["project"],
        operation=job["profile"][3:], case_id=job["case_id"], task_hash=digest(job["task"]))


def console(service):
    code = input("ai-org Remote の照合コードを入力（空欄で中止）> ").strip().upper()
    if not code:
        return
    with service.state.connect() as db:
        data = pending(service, db, code)
    print("次の依頼だけを実行します。外部アプリへの送信先、内容、ファイルを確認してください。")
    for key, value in {"project": data["project"], **data["args"]}.items():
        shown = json.dumps(value, ensure_ascii=False)
        print(key, "".join(c if unicodedata.category(c)[0] != "C" and c not in "\u2028\u2029"
                           else ascii(c) for c in shown))
    if input("許可する場合のみ APPROVE と入力 > ").strip() == "APPROVE":
        print(approve(service, code, data))
    else:
        with service.state.connect() as db:
            db.execute("DELETE FROM oauth WHERE kind='pc_pending' AND proof=?", (code,))
            service.state.event(db, "local-operator", data["project"], "pc.approve_one", "", "denied")
        print("中止しました。")
