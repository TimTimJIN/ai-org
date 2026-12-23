"""Compare synthetic native and installed MCP spreadsheets without starting Excel."""

import io
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import xml.etree.ElementTree as ET
from zipfile import ZipFile


def inspect(raw):
    with ZipFile(io.BytesIO(raw)) as book:
        def read(name):
            return ET.fromstring(book.read("xl/" + name + ".xml"))

        sheet = read("worksheets/sheet1")
        strings = []
        if "xl/sharedStrings.xml" in book.namelist():
            strings = ["".join(s.itertext()) for s in read("sharedStrings")]
        values = {}
        for c in sheet.findall(".//{*}c"):
            if c.get("t") == "s":
                text = strings[int(c.findtext("{*}v"))]
            else:
                assert c.get("t") == "inlineStr"
                text = c.findtext("{*}is/{*}t")
            values[c.get("r")] = text
        assert not sheet.findall(".//{*}f") and not sheet.findall(".//{*}hyperlink")
        assert sheet.find(".//{*}pane").get("state") == "frozen"
        assert sheet.find(".//{*}sheetView").get("showGridLines") == "0"
        return (read("workbook").find(".//{*}sheet").get("name"), values,
                [float(row.get("ht")) for row in sheet.findall(".//{*}row")],
                sheet.find(".//{*}col").get("width"),
                [f.get("ref") for f in sheet.findall(".//{*}autoFilter")])


def main(extension):
    sys.path.insert(0, str(Path(extension).resolve(strict=True)))
    from pc_documents import spreadsheet

    native = Path(__file__).resolve().parents[2] / "native"
    cases = [
        [["題"]],
        [["項目", "値"], ["=1+1", "https://example.com/"], ["😀", "<&>"]],
        [[" a ", "改行\nあり", "a\tb"], ["@cmd", "+10", "-1"]],
        [["列"] * 25, ["本文"], [""] * 25],
        [[str(i)] for i in range(250)],
        [["_x0041_", "_x00ba_", "😀" * 1000]],
    ]
    with tempfile.TemporaryDirectory() as tmp:
        base = Path(tmp)
        test = base / "sheet_compare_windows_test.go"
        lines = ['package mcp', 'import ("os"; "testing")', 'func TestCompareSheets(t *testing.T){']
        for i, rows in enumerate(cases):
            src = json.dumps(json.dumps(rows, ensure_ascii=False), ensure_ascii=False)
            dest = json.dumps(str(base / f"{i}.xlsx"))
            lines.append(f'if b,e:=spreadsheet({src});e!=nil||os.WriteFile({dest},b,0600)!=nil{{t.Fatal({i},e)}}')
        test.write_text("\n".join(lines + ["}"]), encoding="utf8")
        overlay = base / "overlay.json"
        target = native / "extensions" / "mcp" / test.name
        overlay.write_text(json.dumps({"Replace": {str(target): str(test)}}), encoding="utf8")
        subprocess.run(["go", "test", "-count=1", "-overlay", str(overlay),
                        "-run", "^TestCompareSheets$", "./extensions/mcp"], cwd=native, check=True)
        for i, rows in enumerate(cases):
            expected = inspect(spreadsheet(rows))
            actual = inspect((base / f"{i}.xlsx").read_bytes())
            if actual != expected:
                raise ValueError((i, [k for k in range(len(actual)) if actual[k] != expected[k]]))
    print("matched", len(cases), "sheets", sum(len(r) for rows in cases for r in rows), "cells")


if __name__ == "__main__":
    main(sys.argv[1])
