// Package preview sums up a file from its first bytes. It opens and runs nothing.
package preview

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Preview struct {
	Kind      string
	Lines     []string
	Truncated bool
	Note      string
}

func extension(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".txt", ".md", ".log", ".xml", ".html", ".yaml", ".yml":
		return "text"
	case ".csv", ".tsv":
		return "table"
	case ".json":
		return "json"
	case ".png", ".gif", ".jpg", ".jpeg", ".webp":
		return "image"
	case ".pdf":
		return "pdf"
	case ".doc", ".xls", ".ppt", ".docx", ".xlsx", ".pptx", ".docm", ".xlsm", ".pptm":
		return "office"
	case ".zip", ".gz", ".tgz", ".tar", ".7z", ".rar", ".bz2", ".xz":
		return "archive"
	case ".exe", ".dll", ".com", ".bat", ".cmd", ".ps1", ".sh", ".elf":
		return "program"
	}
	return ""
}

func (p *Preview) note(s string) {
	if p.Note != "" {
		p.Note += "。"
	}
	p.Note += s
}

// Make reads only the supplied prefix.
func Make(name string, size int64, head []byte) (p Preview) {
	ext := extension(name)
	p.Kind = "unknown"
	p.Truncated = size > int64(len(head))
	if len(head) == 0 {
		if size == 0 {
			p.Kind = "empty"
		} else {
			p.note("先頭データがありません")
		}
		return
	}
	defer func() {
		mismatch := ext != "" && ext != p.Kind && !(ext == "json" && p.Kind == "text")
		if ext == "image" && p.Kind == "image" {
			format := strings.ToUpper(filepath.Ext(name)[1:])
			if format == "JPG" {
				format = "JPEG"
			}
			mismatch = !strings.HasPrefix(strings.ToUpper(p.Lines[0]), format)
		}
		if mismatch {
			p.note("拡張子と中身が違う")
		}
		if p.Kind == "program" {
			p.note("実行しない")
		}
	}()
	if kind, line := binaryPreview(head, ext, size); kind != "" {
		p.Kind = kind
		p.Lines = []string{line}
		return
	}
	b := bytes.TrimPrefix(head, []byte("\xef\xbb\xbf"))
	if p.Truncated {
		for i := max(0, len(b)-3); i < len(b); i++ {
			if !utf8.FullRune(b[i:]) {
				b = b[:i]
				break
			}
		}
	}
	if !utf8.Valid(b) {
		p.note("UTF-8 として読めません")
		return
	}
	if ext == "program" {
		p.Kind = "program"
		p.Lines = []string{fmt.Sprintf("プログラム（%d バイト）", size)}
		return
	}
	p.Kind = "text"
	s := string(b)
	trimmed := strings.TrimSpace(s)
	if ext == "json" || strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		if size == int64(len(head)) && json.Valid(b) {
			p.jsonSummary(b)
			return
		}
		if ext == "json" {
			p.note("JSON が不正または途中で切れているためテキストで表示します")
		}
	}
	// A private key may span records or quoted cells.
	s = privateKey.ReplaceAllString(s, mask)
	// Characters that cannot be seen must not hide a key from the search.
	if privateKey.MatchString(visible(s)) {
		p.Lines = []string{mask}
		p.note("見えない文字を含む秘密鍵らしい内容のため、全体を伏せました")
		return
	}
	if p.Truncated {
		s = partialToken.ReplaceAllString(s, mask)
	}
	if ext == "table" && p.table(s, strings.EqualFold(filepath.Ext(name), ".tsv")) {
		return
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	for line := range strings.SplitSeq(strings.TrimSuffix(s, "\n"), "\n") {
		if len(p.Lines) == 40 {
			p.Truncated = true
			break
		}
		p.Lines = append(p.Lines, p.display(line, 120))
	}
	return
}

const mask = "［伏せ字］"
const tokenPrefix = `(?:ghp_|github_pat_|\bsk-|AKIA)`

var (
	privateKey   = regexp.MustCompile(`(?is)-----BEGIN[^\r\n]*?PRIVATE KEY.*?(?:-----END[^\r\n]*?PRIVATE KEY-----|\z)`)
	secret       = regexp.MustCompile(tokenPrefix + `[!-~]+`)
	partialToken = regexp.MustCompile(tokenPrefix + `[^\s,"\x00-\x1f\x7f-\x{10FFFF}]*\z`)
)

func (p *Preview) display(s string, limit int) string {
	s = secret.ReplaceAllStringFunc(s, func(token string) string {
		if len(token) >= 16 {
			return mask
		}
		return token
	})
	for _, token := range secret.FindAllString(visible(s), -1) {
		if len(token) >= 16 {
			return mask
		}
	}
	var out strings.Builder
	n := 0
	for _, r := range s {
		if n == limit {
			p.Truncated = true
			break
		}
		switch {
		case r == '\t' || r == '\n':
			r = ' '
		case hidden(r):
			r = '□'
		}
		out.WriteRune(r)
		n++
	}
	return out.String()
}

func hidden(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }

func visible(s string) string {
	return strings.Map(func(r rune) rune {
		if hidden(r) && r != '\n' && r != '\r' && r != '\t' {
			return -1
		}
		return r
	}, s)
}

func (p *Preview) table(s string, tsv bool) bool {
	partial := p.Truncated
	r := csv.NewReader(strings.NewReader(s))
	r.FieldsPerRecord = -1
	if tsv {
		r.Comma = '\t'
	}
	var lines []string
	for {
		cells, err := r.Read()
		if err == io.EOF {
			break
		}
		if len(lines) == 10 {
			p.Truncated = true
			break
		}
		if err != nil {
			if !partial || len(lines) == 0 {
				p.Truncated = partial
				p.note("表を読み取れないためテキストで表示します")
				return false
			}
			p.note("不完全な行を省略しました")
			break
		}
		if len(cells) > 8 {
			cells = cells[:8]
			p.Truncated = true
		}
		for i, v := range cells {
			cells[i] = p.display(v, 40)
		}
		lines = append(lines, strings.Join(cells, " | "))
	}
	p.Kind = "table"
	p.Lines = lines
	return true
}

// Preserve key order and skip nested values.
func (p *Preview) jsonSummary(b []byte) {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	first, _ := d.Token()
	p.Kind = "json"
	kind := "null"
	switch first.(type) {
	case json.Delim:
		kind = "array"
		if first == json.Delim('{') {
			kind = "object"
		}
	case string:
		kind = "string"
	case bool:
		kind = "boolean"
	case json.Number:
		kind = "number"
	}
	p.Lines = []string{kind}
	if kind != "object" {
		return
	}
	for d.More() {
		if len(p.Lines) > 20 {
			p.Truncated = true
			break
		}
		key, _ := d.Token()
		name := privateKey.ReplaceAllString(key.(string), mask)
		p.Lines = append(p.Lines, p.display(name, 120))
		var skip json.RawMessage
		if d.Decode(&skip) != nil {
			break
		}
	}
}
