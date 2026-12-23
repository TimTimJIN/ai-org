"""Read-only projections. Never infer completion from narrative or git history."""
from collections import defaultdict
import re

NUMBER = re.compile(r"\bP(\d{1,4})-(\d{1,6})\b")
PARENT = re.compile(r"^親案件[ ：:]+(case-[a-f0-9]{32})(?![a-f0-9])")
RANK = {"高": 0, "high": 0, "低": 2, "low": 2}


def progress(text):
    for line in text.splitlines()[:10]:
        if line.startswith("## "):
            break
        match = re.fullmatch(r"状態[:：]\s*(.*)", line.strip())
        if match:
            value = match[1]
            if re.fullmatch(r"完了(?:[（(][^()（）]*[）)])?", value.split("。", 1)[0]):
                return "完了"
            if value in ("開発版の実装・検証完了", "開発版実装・検証完了"):
                return "開発完了"
            if value.startswith("未着手"):
                return "開始待ち"
            if value.startswith("進行中"):
                return "進行中"
            return "要確認"
    return "開始待ち"


def parent(task):
    match = PARENT.match(task.get("objective", ""))
    return str(task.get("parent_case") or (match[1] if match else ""))


def priority(task):
    return RANK.get(str(task.get("priority", "")).lower(), 1)


def order(task, labels):
    label = labels[task["id"]]
    match = NUMBER.search(task["title"])
    number = tuple(map(int, match.groups())) if match else (99999, 0)
    return label in ("完了", "開発完了"), priority(task), label not in ("作業中", "進行中"), number


def board(tasks, labels):
    """Flatten the third level for legacy nested links. Cycles become standalone."""
    index = {task["id"]: task for task in tasks}
    projects, children = defaultdict(list), defaultdict(list)
    for task in tasks:
        root = task["id"]
        seen = set()
        while parent(index[root]) in index:
            seen.add(root)
            root = parent(index[root])
            if root in seen:
                root = task["id"]
                break
        if root != task["id"]:
            children[root].append(task)
        else:
            title = task["title"]
            name = title.split("：", 1)[0] if "：" in title else "未分類"
            projects[str(task.get("project_id") or name or "未分類")].append(task)
    for number, (name, cases) in enumerate(projects.items()):
        group = f"group-{number}"
        members = cases + [t for case in cases for t in children[case["id"]]]
        done = sum(labels[t["id"]] == "完了" for t in members)
        yield "", group, name, f"{done}/{len(members)}完了"
        for case in sorted(cases, key=lambda t: order(t, labels)):
            key = case["id"]
            yield group, key, case["title"].removeprefix(name + "："), labels[key]
            for task in sorted(children[key], key=lambda t: order(t, labels)):
                title = task["title"].removeprefix(name + " 改善 ")
                rank = "高中低"[priority(task)]
                yield key, task["id"], f"{rank} {title}", labels[task["id"]]
