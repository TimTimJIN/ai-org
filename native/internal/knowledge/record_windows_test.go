package knowledge

import (
	"strings"
	"testing"
)

const base = `{"id":"a","case":"one","kind":"result","title":"日本語😀","body":"<資料>\n引用","author":"test","source":"local","status":"recorded","recorded_at":"now","trust":"approved"}`

func TestKnowledge(t *testing.T) {
	a, e := Parse([]byte(base))
	if e != nil {
		t.Fatal(e)
	}
	b, e := Parse([]byte(strings.Replace(base, `"id":"a"`, `"id":"a-2","supersedes":"a","refs":["a"],"sensitivity":"shareable"`, 1)))
	if e != nil {
		t.Fatal(e)
	}
	if _, e = Handoff([]Record{a, b}, "one", "now", true); e != ErrPrivate {
		t.Fatal("private")
	}
	text, e := Handoff([]Record{a, b}, "one", "now", false)
	if e != nil || !strings.Contains(text, `"current": false`) || strings.Count(text, `"trust": "unverified"`) != 2 {
		t.Fatal("handoff")
	}
	if Index([]Record{a, b}) != "# Knowledge index\n\n- [[a-2]] — 日本語😀\n- [[a]] — 日本語😀" {
		t.Fatal("order")
	}
	if md, e := b.Markdown(); e != nil || !strings.HasSuffix(md, "## References\n\n- [[a]]\n") {
		t.Fatal("markdown")
	}
	if _, e = Handoff([]Record{b}, "one", "now", true); e != nil {
		t.Fatal(e)
	}
}
func TestKnowledgeReject(t *testing.T) {
	for _, field := range []string{`"id":"b"`, `"refs":[null]`, `"refs":null`, `"sensitivity":"public"`, `"supersedes":false`, `"other":"\ud800"`} {
		if _, e := Parse([]byte(base[:len(base)-1] + "," + field + "}")); e == nil {
			t.Fatal(field)
		}
	}
	for _, v := range []string{"proposal", "unknown"} {
		if _, e := Parse([]byte(strings.Replace(base, "result", v, 1))); e == nil {
			t.Fatal(v)
		}
	}
}
func TestKnowledgeBounds(t *testing.T) {
	a, _ := Parse([]byte(base))
	padding := 12000 - len([]rune(a.serialized(nil)))
	raw := strings.Replace(base, "引用", "引用"+strings.Repeat("😀", padding), 1)
	b, e := Parse([]byte(raw))
	if e != nil {
		t.Fatal(e)
	}
	if _, e = Parse([]byte(strings.Replace(raw, "引用", "引用x", 1))); e != ErrLimit {
		t.Fatal(e)
	}
	if _, e = Handoff([]Record{b, b, b}, "one", "now", false); e != ErrLimit {
		t.Fatal(e)
	}
}
