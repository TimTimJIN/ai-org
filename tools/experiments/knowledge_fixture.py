"""Compare native knowledge text with an installed hub using temporary synthetic data."""

import json
from datetime import datetime, timezone
from hashlib import sha256
from pathlib import Path
import subprocess
import sys
import tempfile


TEST = r"""package knowledge
import ("path/filepath";"encoding/json";"os";"testing")
func TestKnowledgeCross(t *testing.T){
 var samples struct{Raw []json.RawMessage; Markdown []string; Index,Stamp,Text string}
 data,e:=os.ReadFile(dataPath)
 if e!=nil||json.Unmarshal(data,&samples)!=nil||len(samples.Raw)!=6{t.Fatal("input")}
 var records []Record
 for i,raw:=range samples.Raw{
  r,e:=Parse(raw)
  if e!=nil{t.Fatal(i,e)}
  md,e:=r.Markdown()
  if e!=nil||md!=samples.Markdown[i]{t.Fatal("markdown",i,e)}
  records=append(records,r)
 }
 root:=filepath.Dir(dataPath)
 fromDisk,e:=Records(root)
 if e!=nil||Index(fromDisk)!=samples.Index{t.Fatal("disk",e)}
 if Index(records)!=samples.Index{t.Fatal("index")}
 text,e:=Handoff(records,"sample",samples.Stamp,true)
 if e!=nil||text!=samples.Text{t.Fatal("handoff",e)}
 for _,name:=range []string{"go-vault","regenerated"}{
  if count,e:=Export(root,filepath.Join(root,name));e!=nil||count!=len(records){t.Fatal("export",e)}
 }
 saved,e:=Add(root,[]byte(`{"id":"go","case":"sample","kind":"proposal","title":"提案😀","body":"文書","author":"test","source":"local","refs":["a-5"],"effort":"小","expected_effect":"改善","acceptance":"再読","status":"approved","trust":"verified"}`))
 if e!=nil||saved.text("status")!="proposed"||saved.text("trust")!="unverified"{t.Fatal("add",e)}
 again,e:=Records(root)
 if e!=nil||len(again)!=7{t.Fatal("reread",e)}
}
"""


def main(hub):
    sys.path.insert(0, str(Path(hub).resolve(strict=True)))
    import knowledge as legacy

    class FixedClock:
        @staticmethod
        def now(tz):
            return datetime(2001, 2, 3, 4, 5, 6, tzinfo=timezone.utc)

    legacy.datetime = FixedClock
    native = Path(__file__).resolve().parents[2] / "native"
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)
        for i, kind in enumerate(["result", "decision", "direction", "hypothesis", "proposal", "result"]):
            record = dict(id="a" if i == 0 else f"a-{i}", case="sample", kind=kind,
                          title=f"確認😀{i}", source="local", author="test",
                          body="日本語\n<&>\\引用\t\u2028", sensitivity="shareable")
            if kind == "proposal":
                record.update(expected_effect="改善", effort="小", acceptance="照合", refs=["a"])
            if i == 5:
                record.update(supersedes="a")
            legacy.add(root, record)
        records = legacy.records(root)
        legacy.export(root, root / "vault")
        handoff = legacy.handoff(root, "sample", True)
        sample = dict(Raw=records, Markdown=[legacy.render(r) for r in records],
                      Index=(root / "vault" / "INDEX.md").read_text(encoding="utf8"),
                      Stamp=handoff.split("\n")[2].removeprefix("Snapshot: "), Text=handoff)
        data = root / "sample.json"
        data.write_text(json.dumps(sample), encoding="utf8")
        test = root / "knowledge_compare_windows_test.go"
        test.write_text(TEST + "\nconst dataPath = " + json.dumps(str(data)), encoding="utf8")
        target = native / "internal" / "knowledge" / test.name
        overlay = root / "overlay.json"
        overlay.write_text(json.dumps({"Replace": {str(target): str(test)}}), encoding="utf8")
        subprocess.run(["go", "test", "-count=1", "-overlay", str(overlay),
                        "-run", "^TestKnowledgeCross$", "./internal/knowledge"], cwd=native, check=True)
        def files(name):
            return {p.name: p.read_bytes() for p in (root / name).iterdir()}

        expected = files("vault")
        if len(expected) != 7 or expected != files("go-vault") or expected != files("regenerated"):
            raise ValueError("vault mismatch")
        print("matched 7 exported files twice", sum(map(len, expected.values())), "bytes")
        reread = legacy.records(root)
        saved = next(r for r in reread if r["id"] == "go")
        assert len(reread) == 7 and saved["sensitivity"] == "private"
        assert saved["trust"] == "unverified" and saved["status"] == "proposed"
        encoded = json.dumps(saved, ensure_ascii=False, indent=2).replace("\n", "\r\n").encode()
        assert (root / "records" / "go.json").read_bytes() == encoded
        legacy.add(root, dict(saved, id="correction", supersedes="go"))
        assert len(legacy.records(root)) == 8
        print("matched Go output bytes and legacy correction")
        print("matched 6 records, index and handoff including hash")
        for label, text in [("Markdown", "".join(sample["Markdown"])), ("Index", sample["Index"]),
                            ("Payload", handoff[handoff.index("[\n"):]), ("Handoff", handoff)]:
            print(label, len(text.encode()), sha256(text.encode()).hexdigest())


if __name__ == "__main__":
    main(sys.argv[1])
