package preview

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg"
	"slices"
	"strings"
	"testing"
)

func TestMake(t *testing.T) {
	const token = "ghp_123456789012"
	for _, tc := range []struct {
		name, data       string
		extra            int64
		kind, line, note string
		cut              bool
	}{
		{"empty", "", 0, "empty", "", "", false},
		{"missing", "", 5, "unknown", "", "先頭", true},
		{"a.txt", "\ufeffあ\t\x00\u202e\u2066\u200e\u200f\u200b\u200d\ufeff\r\n次", 0, "text", "あ □□□□□□□□\n次", "", false},
		{"bad.txt", "a\xff", 0, "unknown", "", "UTF-8", false},
		{"partial", "字\xe3\x81", 1, "text", "字", "", true},
		{"invalid", "字\xe3\x81", 0, "unknown", "", "UTF-8", false},
		{"inside", "\xffa\xe3", 2, "unknown", "", "UTF-8", true},
		{"a.csv", "\"a,b\",\"x\ny\",=1,+2,-3,@a\n\"a\"\"b\",c", 0, "table", "a,b | x y | =1 | +2 | -3 | @a\na\"b | c", "", false},
		{"a.TSV", "a\t" + token, 0, "table", "a | ［伏せ字］", "", false},
		{"broken.csv", "a,\"b", 0, "text", "a,\"b", "表", false},
		{"partial.csv", "a,b\n\"c", 5, "table", "a | b", "省略", true},
		{"obj.json", "{\"b\":{\"nested\":1},\"a\":2,\"" + token + "\":3}", 0, "json", "object\nb\na\n［伏せ字］", "", false},
		{"arr.json", "[1,2]", 0, "json", "array", "", false},
		{"scalar.json", "true", 0, "json", "boolean", "", false},
		{"invalid.json", "{", 0, "text", "{", "JSON", false},
		{"partial.json", "{}", 2, "text", "{}", "JSON", true},
		{"keys", token + " github_pat_12345 sk-1234567890123 AKIA123456789012\nghp_12345678901", 0, "text", strings.Repeat("［伏せ字］ ", 3) + "［伏せ字］\nghp_12345678901", "", false},
		{"first.csv", "a,\"b", 5, "text", "a,\"b", "表", true},
		{"tail.csv", "a,sk-abc", 20, "table", "a | ［伏せ字］", "", true},
		{"tail.txt", "ghp_abc\nAKIA123", 20, "text", "ghp_abc\n［伏せ字］", "", true},
		{"limit", strings.Repeat("あ", 115) + token, 0, "text", strings.Repeat("あ", 115) + "［伏せ字］", "", false},
		{"limit.csv", strings.Repeat("あ", 35) + token, 0, "table", strings.Repeat("あ", 35) + "［伏せ字］", "", false},
		{"fake.txt", "MZsecret", 0, "program", "プログラム（8 バイト）", "拡張子と中身が違う", false},
		{"file", "\x7fELF", 0, "program", "プログラム（4 バイト）", "実行しない", false},
		{"file.pdf", "%PDF-1", 20, "pdf", "PDF（26 バイト）", "", true},
		{"file.xlsx", "PK\x03\x04", 0, "office", "ZIP形式（拡張子は Office）（4 バイト）", "", false},
		{"file.zip", "PK\x03\x04", 0, "archive", "ZIP形式（4 バイト）", "", false},
		{"file.png", "GIF89a\x01\x00\x02\x00", 0, "image", "GIF 1×2", "拡張子と中身が違う", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := []byte(tc.data)
			p := Make(tc.name, int64(len(b))+tc.extra, b)
			if p.Kind != tc.kind || strings.Join(p.Lines, "\n") != tc.line || p.Truncated != tc.cut || !strings.Contains(p.Note, tc.note) || string(b) != tc.data || p.Kind == "program" && !strings.Contains(p.Note, "実行しない") {
				t.Fatalf("%+v", p)
			}
		})
	}
}

func TestReviewCases(t *testing.T) {
	const begin = "-----BEGIN RSA PRIVATE KEY-----"
	const end = "-----END RSA PRIVATE KEY-----"
	const block = begin + "\r\nYWJjZA==\r\n" + end
	for _, tc := range []struct{ name, data, kind, want string }{
		{"event.log", "[2026-12-26] start", "text", "[2026-12-26] start"},
		{"link.md", "[link](url)", "text", "[link](url)"},
		{"task.txt", "task-management-system", "text", "task-management-system"},
		{"key.txt", "before\n" + block + "\nafter", "text", "before\n［伏せ字］\nafter"},
		{"open.txt", begin + "\nYWJjZA==\nmore", "text", "［伏せ字］"},
		{"key.csv", "a,\"" + block + "\",b", "table", "a | ［伏せ字］ | b"},
		{"before.txt", "token_ghp_123456789012 %3Dghp_123456789012", "text", "token_［伏せ字］ %3D［伏せ字］"},
		{"hidden.txt", "a ghp_12345\u200b6789012\nb", "text", "［伏せ字］\nb"},
		{"soft.csv", "a,ghp_12345\u00ad6789012", "table", "a | ［伏せ字］"},
		{"rows.tsv", "a\t" + begin + "\nYWJjZA==\n" + end + "\tb", "table", "a | ［伏せ字］ | b"},
		{"two.txt", block + "\nkeep\n" + block, "text", "［伏せ字］\nkeep\n［伏せ字］"},
		{"key.json", "{\"" + begin + "\\nYWJjZA==\\n" + end + "\":1}", "json", "object\n［伏せ字］"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := Make(tc.name, int64(len(tc.data)), []byte(tc.data))
			if p.Kind != tc.kind || strings.Join(p.Lines, "\n") != tc.want || p.Note != "" || p.Truncated {
				t.Fatalf("%+v", p)
			}
		})
	}
}

func TestHiddenPrivateKey(t *testing.T) {
	data := "x\n-----BEGIN PRI\u200bVATE KEY-----\nYWJjZA==\n"
	if p := Make("a.csv", int64(len(data)), []byte(data)); len(p.Lines) != 1 || p.Lines[0] != mask || !strings.Contains(p.Note, "全体を伏せ") {
		t.Fatalf("%+v", p)
	}
}

func TestLimits(t *testing.T) {
	for _, extra := range []int{0, 1} {
		keys := []string{}
		for i := 0; i < 20+extra; i++ {
			keys = append(keys, fmt.Sprintf("\"k%d\":0", i))
		}
		for _, tc := range []struct {
			name, s      string
			lines, width int
		}{
			{"rows.txt", strings.Repeat("x\n", 40+extra), 40, 1},
			{"width.txt", strings.Repeat("字", 120+extra), 1, 120},
			{"rows.csv", strings.Repeat("x\n", 10+extra), 10, 1},
			{"columns.csv", strings.Repeat("x,", 7+extra) + "x", 1, 29},
			{"width.csv", strings.Repeat("字", 40+extra), 1, 40},
			{"keys.json", "{" + strings.Join(keys, ",") + "}", 21, 6},
		} {
			p := Make(tc.name, int64(len(tc.s)), []byte(tc.s))
			if len(p.Lines) != tc.lines || len([]rune(p.Lines[0])) != tc.width || p.Truncated != (extra > 0) {
				t.Errorf("%s: %+v", tc.name, p)
			}
		}
	}
}

func TestImages(t *testing.T) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewGray(image.Rect(0, 0, 3, 4)), nil); err != nil {
		t.Fatal(err)
	}
	const png = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01"
	const web = "RIFF0000WEBP"
	for _, tc := range []struct{ data, want string }{
		{buf.String(), "JPEG 3×4"},
		{"\xff\xd8\xff\xc2\x00\x11\x08\x00\x04\x00\x03", "JPEG 3×4"},
		{"\xff\xd8\xff\xe0\x00\x00", "読めない"},
		{png + "\x00\x01\x86\xa0", "PNG 1×100000"},
		{png + "\x00\x01\x86\xa1", "読めない"},
		{"GIF87a\x00\x00\x01\x00", "読めない"},
		{web + "VP8X00000000\x01\x00\x00\x02\x00\x00", "WebP 2×3"},
		{web + "VP8L0000\x2f\x01\x80\x00\x00", "WebP 2×3"},
		{web + "VP8 0000000\x9d\x01\x2a\x02\x00\x03\x00", "WebP 2×3"},
	} {
		b := []byte(tc.data)
		for i := range b {
			Make("", int64(len(b)), b[:i])
		}
		p := Make("", int64(len(b)), b)
		if p.Kind != "image" || !slices.ContainsFunc(p.Lines, func(s string) bool { return strings.Contains(s, tc.want) }) {
			t.Errorf("%s: %+v", tc.want, p)
		}
	}
}
