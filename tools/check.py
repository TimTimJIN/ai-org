"""Full verification with advisory change selection. Never skip a required suite."""
import argparse
from contextlib import contextmanager
from concurrent.futures import ThreadPoolExecutor
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import sys
import time
import tempfile

ROOT = Path(__file__).resolve().parent.parent
SUITES = ("tools", "hub", "extensions/dev", "extensions/relay",
          "extensions/autopilot", "extensions/mcp")
MCP = SUITES[-1]


def changes():
    paths = set()
    for args in (("diff", "--no-renames", "--name-only", "-z", "HEAD", "--"),
                 ("ls-files", "--others", "--exclude-standard", "-z")):
        try:
            paths.update(filter(None, subprocess.check_output(
                ["git", *args], cwd=ROOT).decode().split("\0")))
        except (OSError, subprocess.CalledProcessError, UnicodeError):
            return None
    return paths


def select(paths):
    full = set(SUITES)
    if not paths:
        return full
    result = {"tools"}
    for path in paths:
        if path in ("README.md", "STATUS.md") or (path.startswith("docs/") and path.endswith(".md")):
            continue
        if path.startswith("extensions/relay/"):
            result.update(SUITES[3:])
        elif path.startswith("extensions/autopilot/"):
            result.update(SUITES[4:])
        elif path.startswith("extensions/mcp/") and path.rsplit("/", 1)[-1] in (
                "test_mcp.py", "test_pc_tasks.py", "test_worker.py"):
            result.add(MCP)
        else:
            return full
    return result


@contextmanager
def suite_directory():
    temp = tempfile.TemporaryDirectory(prefix="ai-check-")
    try:
        yield temp.name
    finally:
        # On Windows, job termination may release open files after the leader exits.
        deadline = time.monotonic() + 5
        while True:
            try:
                temp.cleanup()
                break
            except PermissionError:
                if time.monotonic() >= deadline:
                    raise
                time.sleep(0.05)


def run_suite(cmd, cwd, timeout=480):
    with suite_directory() as tmp, tempfile.TemporaryFile() as output:
        env = {k: v for k, v in os.environ.items() if not k.upper().startswith(("AI_ORG_", "GIT_", "CLAUDE_", "ANTHROPIC_", "OPENAI_", "GEMINI_"))
               and k.upper() not in {"SSH_AUTH_SOCK", "GH_TOKEN", "GITHUB_TOKEN", "GIT_ASKPASS"}}
        env.update(GIT_TERMINAL_PROMPT="0", TEMP=tmp, TMP=tmp, TMPDIR=tmp, PYTHONIOENCODING="utf-8",
                   AI_ORG_CONFIG=str(Path(tmp) / "config.json"), AI_ORG_DATA=str(Path(tmp) / "data"))
        child_cmd = [cmd[0], str(ROOT / "tools/suite_child.py"), *cmd[1:]]
        with subprocess.Popen(child_cmd, cwd=cwd, stdout=output, stderr=subprocess.STDOUT,
                              stdin=subprocess.DEVNULL, env=env) as child:
            try:
                code = child.wait(timeout=timeout)
            except subprocess.TimeoutExpired:
                child.kill()
                child.wait(timeout=15)
                output.write(b"\nTest suite timeout\n")
                code = 1
        output.seek(0)
        return subprocess.CompletedProcess(cmd, code, output.read())


def execute(folder, mcp, part=None):
    log = ""
    start = time.monotonic()
    state = "failed"
    if folder == MCP and not mcp and not importlib.util.find_spec("mcp"):
        log = "MCP未検証。AI_ORG_MCP_PYTHON に専用環境を指定してください。\n"
        state = "unavailable"
    else:
        exe = mcp if folder == MCP and mcp else sys.executable
        try:
            cmd = [exe, "-m", "unittest", "discover", "-p", "test_*.py"]
            if part is not None:
                cmd = [exe, "--dev-part", str(part)]
            child = run_suite(cmd, ROOT / folder)
            log = child.stdout.decode("utf-8", errors="replace").replace("\r\n", "\n")
            if child.returncode == 0:
                state = "passed"
        except (OSError, subprocess.SubprocessError) as error:
            log = f"{error}\n"
    seconds = round(time.monotonic() - start, 3)
    return state, seconds, log


def merge_dev(parts):
    # Both children must discover the same tests. Every ID must start exactly once.
    seconds = max(duration for _, duration, _ in parts)
    logs = "".join(log for _, _, log in parts)
    if any(state != "passed" for state, _, _ in parts):
        return "failed", seconds, logs
    try:
        receipts = []
        clean = []
        for _, _, log in parts:
            text, marker, data = log.rpartition("\nDEV-INVENTORY ")
            if not marker:
                raise ValueError
            inventory, ran = json.loads(data)
            if not isinstance(inventory, list) or not isinstance(ran, list):
                raise ValueError
            if not all(isinstance(name, str) and name for name in inventory + ran):
                raise ValueError
            receipts.append((inventory, ran))
            clean.append(text)
        (names, first), (other, second) = receipts
        if not names or names != other or len(set(names)) != len(names) or sorted(first + second) != sorted(names):
            raise ValueError
    except (ValueError, TypeError):
        return "failed", seconds, logs + "\nDev test inventory mismatch\n"
    return "passed", seconds, "".join(clean) + f"Dev verified {len(names)} tests\n"


def default_jobs():
    # The four-worker profile was measured on a 16-thread Windows host.
    count = getattr(os, "process_cpu_count", os.cpu_count)()
    return 4 if os.name == "nt" and (count or 0) >= 16 else 3


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--report", type=Path, help="新規JSONに結果を保存")
    parser.add_argument("--require-mcp", action="store_true")
    parser.add_argument("--jobs", type=int, choices=(1, 2, 3, 4), default=default_jobs())
    args = parser.parse_args()
    out = None
    if args.report:
        try:
            out = args.report.open("x", encoding="utf-8")
        except OSError as error:
            parser.error(str(error))
    try:
        return run(args, out)
    finally:
        if out:
            out.close()


def run(args, out):
    started = time.monotonic()
    selected = select(changes())
    print("差分からの候補（全件と照合）", sorted(selected), flush=True)
    results = []
    mcp = os.environ.get("AI_ORG_MCP_PYTHON")
    order = sorted(SUITES, key=lambda f: f not in ("extensions/dev", MCP, "hub")) if args.jobs > 1 else SUITES
    if args.jobs == 4:
        # Start the longer relay suite as soon as one of the four slots frees up.
        order = sorted(order, key=lambda f: f in ("tools", "extensions/autopilot"))
    split = args.jobs >= 3
    with ThreadPoolExecutor(max_workers=args.jobs) as pool:
        if split:
            dev = [pool.submit(execute, "extensions/dev", mcp, i) for i in range(2)]
        futures = {f: pool.submit(execute, f, mcp) for f in order if not split or f != "extensions/dev"}
        for folder in SUITES:
            if split and folder == "extensions/dev":
                state, seconds, log = merge_dev([job.result() for job in dev])
            else:
                state, seconds, log = futures[folder].result()
            print(f"=== {folder}", flush=True)
            if log:
                print(log, end="")
            results.append(dict(suite=folder, state=state, seconds=seconds,
                                selected=folder in selected))
            print(folder, state, seconds, "秒", flush=True)
    elapsed = round(time.monotonic() - started, 3)
    print("合計", elapsed, "秒")
    failed = [r["suite"] for r in results if r["state"] == "failed"]
    missing = [r["suite"] for r in results if r["state"] == "unavailable"]
    missed = sorted(set(failed) - selected)
    if out:
        json.dump(dict(results=results, missed=missed, elapsed=elapsed, jobs=args.jobs), out, indent=2)
    if missed:
        print("差分選択で見逃す失敗", missed)
    if missing:
        print("未検証", missing)
    if failed:
        print("失敗", failed)
    if not failed and not missing:
        print("すべて成功")
    return int(bool(failed or (missing and args.require_mcp)))


if __name__ == "__main__":
    sys.exit(main())
