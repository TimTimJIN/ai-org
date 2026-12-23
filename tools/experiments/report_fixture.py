"""Isolated Windows comparison against the installed report and review reader."""
from pathlib import Path
from tempfile import TemporaryDirectory
from zipfile import ZipFile
import difflib
import os
import re
import subprocess
import sys

sys.path.insert(0, str(Path(sys.argv[1]).resolve()))
from case_editing import CaseEditing
from report import build_report
from workspace_hub import CaseStore


def compare(root):
    if not __debug__:
        raise RuntimeError("Run with assertions enabled")
    exe = root / "native.exe"
    subprocess.run(["go", "build", "-o", exe, "./cmd/ai-org"],
                   cwd=Path(__file__).resolve().parents[2] / "native", check=True)
    data = root / "data"
    data.mkdir()
    store = CaseStore(data / "cases")

    def cli(*args):
        return subprocess.run([exe, *args], cwd=root, check=True, capture_output=True,
                              env=dict(os.environ, AI_ORG_DATA=str(data))).stdout

    first = store.create("日本語|資料😀", "確認", alternate=True)["id"]
    second = store.create("停止", "確認", alternate=False)["id"]
    CaseEditing(store, second).request_pause()
    case = store.folder(first)
    attachment = "outputs/添付資料.md"
    payload = "添付の中身".encode()
    (case / attachment).write_bytes(payload)
    (case / "STATUS.md").write_text(
        f"状態: 確認：中 | [資料]({attachment})\n更新：2030-01-01\n状態: 古い\n", encoding="utf8")
    editor = CaseEditing(store, first)
    key = root / "temporary"
    key.write_text(editor.acquire("Codex test"), encoding="utf8")
    cli("snapshot", "--case", first, "--token-file", key, attachment)
    archive, = (case / "reviews").glob("*.zip")
    with ZipFile(archive) as z:
        assert z.read(attachment) == payload
    editor.review_note(archive.stem, "reviewer", "確認済")
    (data / "cases" / ("case-" + "f" * 32)).mkdir()
    out = root / "一覧.md"
    for include in (False, True, True, False):
        flags = ["--include-status"] if include else []
        cli("report", "--out", out, *flags)
        actual = out.read_bytes().decode("utf8")
        expected = build_report(store, include_status=include)
        # The two clocks may cross a minute boundary.
        def normalize(text):
            return re.sub(r"^# 案件の一覧（[0-9]{4}-[0-9]{2}-[0-9]{2} [0-9]{2}:[0-9]{2} 時点の写し）", "# report", text)
        a, b = normalize(expected), normalize(actual)
        assert a == b, "".join(difflib.unified_diff(a.splitlines(True), b.splitlines(True)))
        assert first in b and second in b and "読み取れなかった案件が 1 件" in b
        assert (attachment in b) == include and "添付の中身" not in b
        assert (case / attachment).read_bytes() == payload
    print("OK: 2 cases + 1 incomplete, 4 reports, 1 native snapshot verified by legacy reader")


if __name__ == "__main__":
    with TemporaryDirectory() as tmp:
        compare(Path(tmp))
