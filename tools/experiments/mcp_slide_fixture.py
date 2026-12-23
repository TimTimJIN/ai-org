"""Compare synthetic PowerPoint files with the installed MCP generator."""

import io
import json
from pathlib import Path
import subprocess
import sys
import tempfile

from pptx import Presentation


def inspect(raw):
    deck = Presentation(io.BytesIO(raw))
    result = [deck.slide_width, deck.slide_height, len(deck.slides)]
    for slide in deck.slides:
        assert slide.slide_layout.slide_master
        for shape in slide.shapes:
            result.append((shape.left, shape.top, shape.width, shape.height,
                           shape.text_frame.word_wrap, shape.text))
            for paragraph in shape.text_frame.paragraphs:
                font = paragraph.font
                result.append((font.name, font.size, font.bold, str(font.color.rgb)))
    return result


def main(extension):
    sys.path.insert(0, str(Path(extension).resolve(strict=True)))
    from pc_documents import slides

    native = Path(__file__).resolve().parents[2] / "native"
    cases = [
        [["題", "改行\nあり"]],
        [["<見出し>&😀", "https://example.com/"], ["", " "], ["a", "b\tc"]],
        [["題" * 55, "文" * 330] for _ in range(20)],
    ]
    with tempfile.TemporaryDirectory() as tmp:
        base = Path(tmp)
        test = base / "slide_compare_windows_test.go"
        lines = ['package mcp', 'import ("os"; "testing")', 'func TestCompareSlides(t *testing.T){']
        for i, rows in enumerate(cases):
            src = json.dumps(json.dumps(rows, ensure_ascii=False), ensure_ascii=False)
            dest = json.dumps(str(base / f"{i}.pptx"))
            lines.append(f'if b,e:=presentation({src});e!=nil||os.WriteFile({dest},b,0600)!=nil{{t.Fatal({i},e)}}')
        test.write_text("\n".join(lines + ["}"]), encoding="utf8")
        overlay = base / "overlay.json"
        target = native / "extensions" / "mcp" / test.name
        overlay.write_text(json.dumps({"Replace": {str(target): str(test)}}), encoding="utf8")
        subprocess.run(["go", "test", "-count=1", "-overlay", str(overlay),
                        "-run", "^TestCompareSlides$", "./extensions/mcp"], cwd=native, check=True)
        for i, rows in enumerate(cases):
            expected = inspect(slides(rows))
            actual = inspect((base / f"{i}.pptx").read_bytes())
            if actual != expected:
                raise ValueError((i, [k for k in range(len(actual)) if actual[k] != expected[k]]))
    print("matched", len(cases), "decks", sum(map(len, cases)), "slides")


if __name__ == "__main__":
    main(sys.argv[1])
