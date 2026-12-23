package mcp

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPCInputs(t *testing.T) {
	for _, tt := range []struct {
		op, task string
		ok       bool
	}{
		{"codex", "指示", true}, {"claude_code", `{"instruction":"a","files":[]}`, true},
		{"claude_app", "connection_check", true}, {"gemini_app", `{"instruction":"review","files":["資料 2.md"]}`, true},
		{"research", `{"instruction":"brief","files":["a.b.txt"]}`, true},
		{"excel", `[["","a\tb\n"]]`, true}, {"powerpoint", `[["題","本文"]]`, true},
		{"browser", "python", true}, {"browser", "https://example.com/", false}, {"browser", "example ", false},
		{"research", "summary", false}, {"research", `{"instruction":"connection_check","files":["a.md"]}`, false},
		{"codex", `{"instruction":"a","files":null}`, false}, {"codex", `{"instruction":"a","bad":2}`, false},
		{"codex", `{"instruction":"a","instruction":"b"}`, false}, {"codex", `{"instruction":"\u0000"}`, false},
		{"codex", `{"instruction":"\ud800"}`, false}, {"codex", `{"instruction":"x"}{}`, false},
		{"codex", "\x00", false}, {"codex", " ", false}, {"codex", strings.Repeat("😀", 12000), true}, {"codex", strings.Repeat("😀", 12001), false},
		{"excel", `[[null]]`, false}, {"excel", `[["\r"]]`, false}, {"excel", `[[0]]`, false},
		{"powerpoint", `[["single"]]`, false}, {"other", "x", false},
	} {
		if _, e := parsePC(tt.op, tt.task); (e == nil) != tt.ok {
			t.Errorf("%s %.80s: %v", tt.op, tt.task, e)
		}
	}
}

func TestPCFiles(t *testing.T) {
	for _, name := range []string{"CON .md", "AUX.json", "LPT².js", "com0.txt", "Nul.txt", "../a.md", "a..b.md", "a:b.txt", "a.exe", "z.MD", `a\b.txt`, ".a.txt", strings.Repeat("a", 97) + ".txt"} {
		b, _ := json.Marshal(map[string]any{"instruction": "test", "files": []string{name}})
		if _, e := parsePC("codex", string(b)); e == nil {
			t.Error(name)
		}
	}
	p, e := parsePC("research", `{"instruction":"summary","files":["資料.md"]}`)
	if e != nil || p.Instruction != "資料の要点をまとめる。" || len(p.Files) != 1 || p.Files[0] != "資料.md" {
		t.Fatal(p, e)
	}
	if p, e = parsePC("browser", "example"); e != nil || p.URL != "https://example.com/" {
		t.Fatal(p, e)
	}
}

func TestPCTableBounds(t *testing.T) {
	for _, tt := range []struct {
		op                       string
		rows, cols, width, index int
	}{
		{"excel", 250, 1, 1, 0}, {"excel", 1, 25, 1, 0}, {"excel", 1, 1, 1000, 0},
		{"powerpoint", 20, 2, 1, 0}, {"powerpoint", 1, 2, 55, 0}, {"powerpoint", 1, 2, 330, 1},
	} {
		for extra := 0; extra < 2; extra++ {
			nr, nc, size := tt.rows, tt.cols, tt.width
			switch {
			case nr > 1:
				nr += extra
			case nc > 2:
				nc += extra
			default:
				size += extra
			}
			rows := make([][]string, nr)
			for i := range rows {
				rows[i] = make([]string, nc)
				rows[i][tt.index] = strings.Repeat("😀", size)
			}
			b, _ := json.Marshal(rows)
			p, e := parsePC(tt.op, string(b))
			if (e == nil) != (extra == 0) {
				t.Fatal(tt, e)
			}
			if e == nil && len(p.Rows) != nr {
				t.Fatal("row count")
			}
		}
	}
}
