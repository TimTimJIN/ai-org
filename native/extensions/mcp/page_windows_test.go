package mcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPageText(t *testing.T) {
	for in, want := range map[string]string{
		"<html><head><title>隠す</title><style>a{}</style></head><body><h1>見出し</h1><p>一 <b>二</b>三&amp;&lt;b&gt;</p></body>": "見出し\n\n一 二三&<b>",
		"a<script>if (a</b) '</scripts>' </SCRIPT >b":  "ab",
		"a<!-- <p>x</p> -->b<!doctype html>c":          "abc",
		`<a title="1 > 2" href='x"y>'>リンク</a>`:         "リンク",
		"<pre>x\n  y  z</pre>後":                        "x\n  y  z\n後",
		"<ul><li>一<li>二</ul>":                          "一\n二",
		"<table><tr><td>1</td><td>2</td></tr></table>": "1\t2",
		"1 < 2 <3 <": "1 < 2 <3 <",
		"a\r\n\r\n  b<br><br><br><br>c<noscript>印刷</noscript>": "a b\n\nc印刷",
		"<svg><text>x</text>": "",
		"a</script>b":         "ab", "<table><th>1</th><th>2</th></table>": "1\t2", "<pre>a\n b</pre>c\n d<p>e\n f": "a\n b\nc d\ne f", "a<SCRIPT>[</SCRIPT>b": "ab", "1 <{x> 2": "1 <{x> 2",
		"a<b":                                  "a",
		"\u0130<script>\u0130\u0130</script>終": "\u0130終",
		"</pre><pre>a</pre></pre> b":           "a\n\n b",
		"<TEXTAREA>x</textarea><DIV>y":         "y",
	} {
		if got := pageText(in); got != want {
			t.Errorf("%q: %q, not %q", in, got, want)
		}
	}
}

func TestFetchPage(t *testing.T) {
	asked := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		if r.Header.Get("Cookie") != "" || r.Method != "GET" {
			t.Error(r.Method, r.Header)
		}
		http.SetCookie(w, &http.Cookie{Name: "a", Value: "b"})
		switch r.URL.Path {
		case "/moved":
			http.Redirect(w, r, "/fine", http.StatusFound)
		case "/large":
			_, _ = w.Write(make([]byte, maxPage+1))
		default:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<p>本文<img src="/x"><script src="/y"></script>`))
		}
	}))
	defer s.Close()
	for range 2 {
		if p, err := FetchPage(context.Background(), s.URL+"/fine"); err != nil || p.InnerText != "本文" || p.Status != 200 || p.ContentType != "text/html; charset=utf-8" || p.FinalURL != p.URL {
			t.Error(p, err)
		}
	}
	if p, err := FetchPage(context.Background(), s.URL+"/moved"); err != nil || p.Status != 302 {
		t.Error("followed", p, err)
	}
	if _, err := FetchPage(context.Background(), s.URL+"/large"); err == nil {
		t.Error("large")
	}
	if asked != 4 {
		t.Error("asked for more than the page", asked)
	}
	gone := s.URL
	s.Close()
	if _, err := FetchPage(context.Background(), gone); err == nil {
		t.Error("nobody there")
	}
	// The rules of the fixed pages still apply to what was fetched.
	for path, p := range map[string]browserSnapshot{"moved": {Status: 302}, "other type": {Status: 200, ContentType: "text/plain"}, "elsewhere": {Status: 200, FinalURL: "https://evil.example/"}} {
		p.URL, p.Method, p.Resource = "https://example.com/", "GET", "document"
		if p.FinalURL == "" {
			p.FinalURL = p.URL
		}
		if p.ContentType == "" {
			p.ContentType = "text/html"
		}
		if b, err := p.render("example"); err == nil {
			t.Error(path, string(b))
		}
	}
}
