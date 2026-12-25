package mcp

import (
	"context"
	"html"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
)

const maxPage = 4 << 20

// FetchPage reads one public page. It sends no cookies, follows no redirect,
// runs no script and loads nothing that the page refers to.
func FetchPage(ctx context.Context, url string) (browserSnapshot, error) {
	return fetchPage(ctx, &http.Transport{TLSHandshakeTimeout: 10 * time.Second}, url)
}

func fetchPage(ctx context.Context, by http.RoundTripper, url string) (browserSnapshot, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return browserSnapshot{}, ErrArguments
	}
	r.Header.Set("Accept", "text/html")
	r.Header.Set("User-Agent", "ai-org")
	client := http.Client{Transport: by, Timeout: 25 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	w, err := client.Do(r)
	if err != nil {
		return browserSnapshot{}, ErrOperation
	}
	defer w.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(w.Body, maxPage+1))
	if err != nil || len(raw) > maxPage {
		return browserSnapshot{}, ErrOperation
	}
	return browserSnapshot{URL: url, FinalURL: w.Request.URL.String(), Method: r.Method, Resource: "document", ContentType: w.Header.Get("Content-Type"), Status: w.StatusCode, InnerText: pageText(string(raw))}, nil
}

var (
	unseen = []string{"script", "style", "template", "title", "svg", "iframe", "object", "textarea", "select"}
	blocks = []string{"address", "article", "aside", "blockquote", "br", "dd", "details", "div", "dl", "dt", "fieldset", "figcaption", "figure", "footer", "form",
		"h1", "h2", "h3", "h4", "h5", "h6", "header", "hr", "li", "main", "nav", "ol", "p", "pre", "section", "summary", "table", "tr", "ul"}
)

// pageText is about what a reader sees without scripts. It decides nothing, so
// it need not agree with a browser on broken pages.
func pageText(s string) string {
	var b strings.Builder
	pre := 0
	write := func(text string) {
		if text = html.UnescapeString(text); pre > 0 {
			b.WriteString(text)
			return
		}
		words := strings.Join(strings.Fields(text), " ")
		if strings.TrimLeft(text, " \t\r\n\f") != text {
			words = " " + words
		}
		if words != " " && strings.TrimRight(text, " \t\r\n\f") != text {
			words += " "
		}
		b.WriteString(words)
	}
	for s != "" {
		i := strings.IndexByte(s, '<')
		if i < 0 {
			write(s)
			break
		}
		write(s[:i])
		s = s[i:]
		if strings.HasPrefix(s, "<!--") {
			_, s, _ = strings.Cut(s[4:], "-->")
			continue
		}
		name, closing, rest := pageTag(s)
		if name == "" && rest == s[1:] {
			write("<") // Not a tag.
		}
		s = rest
		switch {
		case !closing && slices.Contains(unseen, name):
			s = afterElement(s, name)
		case name == "td" || name == "th":
			if closing {
				b.WriteByte('\t')
			}
		case slices.Contains(blocks, name):
			b.WriteByte('\n')
			if name == "pre" && closing {
				pre = max(0, pre-1)
			} else if name == "pre" {
				pre++
			}
		}
	}
	var lines []string
	for _, line := range strings.Split(strings.ReplaceAll(b.String(), "\r", ""), "\n") {
		if line = strings.TrimRight(line, " \t"); line != "" || len(lines) != 0 && lines[len(lines)-1] != "" {
			lines = append(lines, line)
		}
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// pageTag reads the tag at the start of s, and what follows it.
func pageTag(s string) (name string, closing bool, rest string) {
	i := 1
	if closing = strings.HasPrefix(s, "</"); closing {
		i++
	}
	start := i
	if i == len(s) || !strings.ContainsRune("!?", rune(s[i])) && (s[i]|32 < 'a' || s[i]|32 > 'z') {
		return "", false, s[1:]
	}
	for i < len(s) && !strings.ContainsRune(" \t\r\n\f/>", rune(s[i])) {
		i++
	}
	name = strings.ToLower(s[start:i])
	quote := byte(0)
	for ; i < len(s); i++ {
		switch c := s[i]; {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '>':
			return name, closing, s[i+1:]
		}
	}
	return name, closing, ""
}

func afterElement(s, name string) string {
	low := asciiLower(s)
	for at := 0; ; {
		i := strings.Index(low[at:], "</"+name)
		if i < 0 {
			return ""
		}
		at += i
		if tag, _, rest := pageTag(s[at:]); tag == name {
			return rest
		}
		at++
	}
}

// asciiLower keeps every byte in its place, unlike strings.ToLower.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c | 32
		}
	}
	return string(b)
}
