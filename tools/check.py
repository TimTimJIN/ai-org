"""ai-org の自動テストをまとめて実行する（hub と extensions/dev・extensions/relay・extensions/autopilot）。1つでも失敗したら終了コード 1。"""
from pathlib import Path
import subprocess
import sys
import importlib.util
import os

ROOT = Path(__file__).resolve().parent.parent
SUITES = [
    ("hub", ["-m", "unittest", "discover", "-p", "test_*.py"]),
    ("extensions/dev", ["-m", "unittest", "test_dev"]),
    ("extensions/relay", ["-m", "unittest", "test_relay", "test_router", "test_session_reply", "test_research", "test_api_adapter", "test_native_reply"]),
    ("extensions/autopilot", ["-m", "unittest", "test_autopilot"]),
]

# MCP dependencies are isolated so existing v0.2.5 users keep the stdlib-only checks.
# Release/CI must set AI_ORG_MCP_PYTHON to the installed MCP environment.
mcp_python = os.environ.get("AI_ORG_MCP_PYTHON")
if mcp_python or importlib.util.find_spec("mcp"):
    SUITES.append(("extensions/mcp", ["-m", "unittest", "discover", "-p", "test_*.py"]))
else:
    print("MCP拡張は未検証：AI_ORG_MCP_PYTHON に専用環境のPythonを指定してください。", flush=True)

failed = []
for folder, args in SUITES:
    print(f"=== {folder}", flush=True)
    interpreter = mcp_python if folder == "extensions/mcp" and mcp_python else sys.executable
    if subprocess.run([interpreter, *args], cwd=ROOT / folder).returncode != 0:
        failed.append(folder)
print("失敗：" + "、".join(failed) if failed else "すべて成功")
sys.exit(1 if failed else 0)
