"""Compare synthetic PC input plans with an installed, trusted MCP extension.

Run with the legacy MCP interpreter and pass the extension directory.
No app, desktop worker or remote service is started.
"""

import itertools
import json
from pathlib import Path
import subprocess
import sys
import tempfile


def cases(pc):
    tasks = [
        "", "test", "connection_check", "summary", "python", "example",
        "microsoft", "example ", "{}", "[]", "[[null]]", '[["a"]]',
        '[["a","b"]]', '[["a","b","c"]]', "😀" * 12000, "a" * 12001,
    ]
    for inst, names in itertools.product(
        ["summary", "review", "brief", "connection_check", "a"],
        [[], ["a.md"], ["CON.md"], ["資料.txt"] * 5, ["資料.txt"] * 6,
         ["../b.txt"], ["a.py", "b.csv"]],
    ):
        tasks.append(json.dumps(dict(instruction=inst, files=names), ensure_ascii=False))
    for op, task in itertools.product(pc.ACTIONS, tasks):
        try:
            value = pc.validate_task(op, task)
            if isinstance(value, tuple):
                plan = dict(Instruction=value[0], Files=value[1])
            elif op == "browser":
                plan = dict(URL=value)
            else:
                plan = dict(Rows=value)
        except ValueError:
            plan = None
        yield dict(Op=op, Task=task, Plan=plan)


TEST = r"""package mcp
import (
    "encoding/json"
    "os"
    "reflect"
    "testing"
)

func TestCrossPC(t *testing.T) {
    b, err := os.ReadFile(dataPath)
    if err != nil { t.Fatal(err) }
    var cases []struct {
        Op, Task string
        Plan *pcPlan
    }
    if err := json.Unmarshal(b, &cases); err != nil { t.Fatal(err) }
    if len(cases) != 408 { t.Fatal(len(cases)) }
    for i, row := range cases {
        got, err := parsePC(row.Op, row.Task)
        if (err == nil) != (row.Plan != nil) { t.Fatal(i, row.Op, err) }
        if err != nil { continue }
        if len(got.Files) == 0 { got.Files = nil }
        if len(row.Plan.Files) == 0 { row.Plan.Files = nil }
        if !reflect.DeepEqual(got, *row.Plan) { t.Fatal(i, row.Op) }
    }
}
"""


def main(extension):
    sys.path.insert(0, str(Path(extension).resolve(strict=True)))
    import pc_tasks

    native = Path(__file__).resolve().parents[2] / "native"
    rows = list(cases(pc_tasks))
    with tempfile.TemporaryDirectory() as temp:
        data = Path(temp) / "plans.json"
        data.write_text(json.dumps(rows), encoding="utf8")
        test = Path(temp) / "cross_windows_test.go"
        test.write_text(TEST + "\nconst dataPath = " + json.dumps(str(data)), encoding="utf8")
        target = native / "extensions" / "mcp" / test.name
        overlay = Path(temp) / "overlay.json"
        overlay.write_text(json.dumps({"Replace": {str(target): str(test)}}), encoding="utf8")
        subprocess.run(["go", "test", "-count=1", "-overlay", str(overlay),
                        "-run", "^TestCrossPC$", "./extensions/mcp"], cwd=native, check=True)
    print(f"matched {len(rows)}, accepted {sum(r['Plan'] is not None for r in rows)}")


if __name__ == "__main__":
    main(sys.argv[1])
