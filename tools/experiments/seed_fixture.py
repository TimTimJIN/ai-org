"""Windows seed migration comparison using synthetic temporary stores only."""
import json
import os
from pathlib import Path
import subprocess
import sys
from tempfile import TemporaryDirectory

from convert_seed import convert, extract


SOURCE = """
raise RuntimeError('never execute the input')
base = dict(case='sample', source='local', author='default')
items = [
    dict(id='a', kind='direction', author='other', title='日本語😀', body='方針'),
    dict(id='b', kind='result', title='結果', body='内容', refs=['a']),
    dict(id='c', kind='proposal', title='提案', body='案', refs=['b'],
         expected_effect='改善', effort='小', acceptance='確認'),
    dict(id='d', kind='proposal', title='別案', body='案', refs=['a'],
         expected_effect='改善', effort='中', acceptance='確認')
]
"""


def snapshot(root):
    return {p.name: p.read_bytes() for p in (root / "records").glob("*.json")}


def compare(tmp, hub):
    sys.path.insert(0, str(hub.resolve(strict=True)))
    import knowledge as old

    source = tmp / "seed.py"
    source.write_text(SOURCE, encoding="utf-8-sig")
    bundle = tmp / "seed.json"
    assert convert(source, bundle) == 4
    items = json.loads(bundle.read_bytes())
    assert items[0]["author"] == "other" and items[1]["author"] == "default"
    try:
        convert(source, bundle)
    except FileExistsError:
        pass
    else:
        raise AssertionError("overwrote output")
    for bad in [SOURCE.replace("'local'", "str(123)"), SOURCE + "items = []"]:
        try:
            extract(bad)
        except ValueError:
            continue
        raise AssertionError("unsupported definition")
    native = Path(__file__).resolve().parents[2] / "native"
    exe = tmp / "native.exe"
    subprocess.run(["go", "build", "-o", exe, "./cmd/ai-org"], check=True, cwd=native)
    oracle = tmp / "expected"
    for item in items:
        old.add(oracle, item)

    def normalized(root):
        return {r["id"]: {k: v for k, v in r.items() if k != "recorded_at"}
                for r in old.records(root)}

    starts = [items[:i] for i in range(5)] + [[items[0], items[3]]]
    for n, initial in enumerate(starts):
        root = tmp / str(n)
        root.mkdir()
        for item in initial:
            old.add(root, item)
        before = snapshot(root)
        args = [exe, "knowledge", "--store", root, "seed", bundle]
        env = dict(os.environ, AI_ORG_DATA=str(tmp))
        assert subprocess.check_output(args, env=env) == b"Recorded 4 items\n"
        saved = snapshot(root)
        assert len(saved) == 4 and before.items() <= saved.items()
        assert normalized(oracle) == normalized(root)
        changed = tmp / "changed.json"
        changed.write_text(json.dumps([dict(items[0], body="変更"), *items[1:]]), encoding="utf8")
        assert subprocess.check_output([*args[:-1], changed], env=env) == b"Recorded 4 items\n"
        assert snapshot(root) == saved
        invalid = [dict(items[0], id="e"), dict(items[1], id="f", refs=["missing"])]
        changed.write_text(json.dumps(invalid), encoding="utf8")
        assert subprocess.run([*args[:-1], changed], env=env, capture_output=True).returncode != 0
        assert snapshot(root) == saved
    print("OK: 6 starting states, 4 records, repeat and invalid input preserved existing bytes")


if __name__ == "__main__":
    if not __debug__:
        sys.exit("Enable assertions")
    with TemporaryDirectory() as folder:
        compare(Path(folder), Path(sys.argv[1]))
