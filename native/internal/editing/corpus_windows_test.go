//go:build windows

package editing

import (
	"ai-org/native/internal/casestore"
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func mask(v any, old object) any {
	m, ok := v.(object)
	if !ok {
		return v
	}
	for _, k := range []string{"requested_at", "resumed_at", "request_id"} {
		if a, has := m[k]; has && !reflect.DeepEqual(a, old[k]) {
			m[k] = "<T>"
			if k == "request_id" {
				m[k] = "<NEW>"
			}
		}
	}
	for _, k := range []string{"ack", "confirmation"} {
		if child, ok := m[k].(object); ok {
			prev, _ := old[k].(object)
			if child["at"] != prev["at"] {
				child["at"] = "<T>"
			}
		}
	}
	return m
}
func portable(v any) any {
	switch m := v.(type) {
	case nonfinite:
		if m == "NaN" {
			return object{"$python_float": "nan"}
		}
	case object:
		for k, a := range m {
			m[k] = portable(a)
		}
	case []any:
		for i, a := range m {
			m[i] = portable(a)
		}
	}
	return v
}
func TestCorpus(t *testing.T)         { compareCorpus(t, false) }
func TestCorpusParallel(t *testing.T) { compareCorpus(t, true) }

func compareCorpus(t *testing.T, parallel bool) {
	root := os.Getenv("CORPUS")
	if root == "" {
		t.Skip("set CORPUS to the frozen p1-31-compat fixture directory")
	}
	var blobs map[string]map[string][]byte
	raw, err := os.ReadFile(filepath.Join(root, "files.json"))
	must(err)
	if fmt.Sprintf("%X", sha256.Sum256(raw)) != "C5C815A15CAAD7072BE0FBF90B0EBFDC4C63285F8C63F095589852C53E980261" {
		t.Fatal("files.json differs from P1-31")
	}
	must(json.Unmarshal(raw, &blobs))
	stream, err := os.Open(filepath.Join(root, "corpus.jsonl"))
	must(err)
	defer stream.Close()
	m, base := fixture(t)
	dir := filepath.Join(base, testID, ".editing")
	must(os.MkdirAll(dir, 0700))
	var observer *Manager
	if parallel {
		observer = openCase(t, base)
	}

	digest := sha256.New()
	lines := bufio.NewScanner(io.TeeReader(stream, digest))
	lines.Buffer(make([]byte, 65536), 4<<20)
	seen := map[string]bool{}
	ops := map[string]int{}
	n := 0
	for lines.Scan() {
		row, fail := decodeRecord(lines.Bytes())
		if fail != nil {
			t.Fatal(fail)
		}
		r := row.(object)
		id := r["id"].(string)
		if seen[id] {
			t.Fatal("duplicate", id)
		}
		seen[id] = true
		in := r["input"].(object)
		q := operation{Op: in["op"].(string), Args: map[string]string{}}
		ops[q.Op]++
		for k, v := range in["args"].(object) {
			q.Args[k] = v.(string)
		}
		before := map[string][]byte{}
		for _, k := range []string{"work-control", "owner"} {
			key := strings.TrimPrefix(k, "work-")
			b, ok := blobs[key+"s"][in[key].(string)]
			if !ok {
				t.Fatal(id, "missing fixture")
			}
			before[strings.TrimPrefix(k, "work-")] = b
			name := filepath.Join(dir, k+".json")
			if b == nil {
				e := os.Remove(name)
				if e != nil && !os.IsNotExist(e) {
					t.Fatal(e)
				}
			} else {
				must(os.WriteFile(name, b, 0600))
			}
		}
		prev, _ := decodeRecord(before["control"])
		old, _ := prev.(object)
		var outcome object
		if parallel {
			view := operation{Op: "view"}
			initial := invoke(observer, view)
			seenView := make(chan object, 1)
			go func() { seenView <- invoke(observer, view) }()
			outcome = invoke(m, q)
			concurrent := <-seenView
			if issue := snapshotIssue(initial, concurrent, outcome, func() object { return invoke(observer, view) }); issue != "" {
				t.Fatalf("%s: %s", id, issue)
			}
		} else {
			outcome = invoke(m, q)
		}
		result := outcome
		got := object{"view": mask(result["view"], old), "error": result["error"], "ok": result["error"] == nil}
		for _, k := range []string{"work-control", "owner"} {
			raw, e := os.ReadFile(filepath.Join(dir, k+".json"))
			if e != nil && !os.IsNotExist(e) {
				t.Fatal(e)
			}
			var after any = "absent"
			if raw != nil {
				if bytes.Equal(raw, before[strings.TrimPrefix(k, "work-")]) {
					after = "same"
				} else {
					v, f := decodeRecord(raw)
					if f != nil || len(raw) > maxBytes {
						t.Fatal(id, "bad publication")
					}
					m := v.(object)
					if k == "owner" {
						token, _ := result["token"].(string)
						if !recordID.MatchString(m["claim_id"].(string)) || len(token) != 64 || m["proof"] != fmt.Sprintf("%x", sha256.Sum256([]byte(token))) {
							t.Fatal(id, "invalid claim")
						}
						after = object{"agent": m["agent"]}
					} else {
						if q.Op == "request_pause" && !recordID.MatchString(m["request_id"].(string)) {
							t.Fatal(id, "invalid request")
						}
						after = mask(m, old)
					}
				}
			}
			got[strings.TrimPrefix(k, "work-")+"_after"] = after
		}
		want := r["expect"].(object)
		if e, ok := want["error"].(object); ok {
			want["error"] = e["kind"]
		}
		portable(got)
		if !reflect.DeepEqual(got, want) {
			if n < 4 {
				t.Errorf("%s unexpected error kind %v vs %v", id, got["error"], want["error"])
			}
			n++
		}
	}
	must(lines.Err())

	t.Logf("unique=%d mismatches=%d operations=%v", len(seen), n, ops)
	if fmt.Sprintf("%X", digest.Sum(nil)) != "357723DE9ABF04C1F559A184F33FA3C0C699DD39BFD3AE0F81909E9CF4CC5C12" {
		t.Fatal("corpus.jsonl differs from P1-31")
	}
	if n != 0 || len(seen) != 4437 || len(ops) != 7 {
		t.Fail()
	}
}
func TestCodec(t *testing.T) {
	for _, s := range []string{"1E5", "1.000000000E5", "-0", "-0.0", "5e-324", "1e16", "123456789012345678901234567890", "NaN", "Infinity", "-Infinity", `"\u0000fNaN"`, `"\\u0000sdead"`, `"\ud800\udc00"`} {
		v, e := decodeRecord([]byte(s))
		if e != nil {
			t.Fatal(e)
		}
		b, err := json.Marshal(v)
		must(err)
		b, lone := restore(b)
		if lone {
			t.Fatal(s)
		}
		w, e := decodeRecord(b)
		if e != nil || !reflect.DeepEqual(v, w) {
			t.Fatal(s, string(b))
		}
	}
	if _, e := decodeRecord([]byte(strings.Repeat("[", 220) + "1" + strings.Repeat("]", 220))); e != nil {
		t.Fatal(e)
	}
}

func TestLiteralTagsAndLimits(t *testing.T) {
	for _, s := range []string{"\x00sdead", "\x00fNaN", "\x00z", "\x00sdead\x00z", "\\u0000sdead", "\x00s", "🦀", "\\", "\x00fInfinity"} {
		raw, e := json.Marshal(object{s: s})
		must(e)
		x, f := decodeRecord(raw)
		if f != nil {
			t.Fatal(f)
		}
		b, e := json.Marshal(x)
		must(e)
		b, lone := restore(b)
		if lone || !bytes.Equal(raw, b) {
			t.Fatalf("collision %q: %s", s, b)
		}
	}
	for _, n := range []int{100, 101, 12000, 12001} {
		input := strings.Repeat("\x00", n-1) + "🦀"
		raw, e := json.Marshal(input)
		must(e)
		v, f := decodeRecord(raw)
		if f != nil || textLength(v.(string)) != n {
			t.Fatal("NUL length", n)
		}
		raw = []byte("\"" + strings.Repeat("\\udfff", n) + "\"")
		v, f = decodeRecord(raw)
		if f != nil || textLength(v.(string)) != n {
			t.Fatal("surrogate length", n)
		}
		encoded, e := json.Marshal(v)
		must(e)
		actual, lone := restore(encoded)
		if !lone || !bytes.Equal(raw, actual) {
			t.Fatal("escape mismatch", n)
		}
	}
	for _, s := range []string{"{NaN:1}", "{Infinity:0}", "[NaNabc]", "\"\\uD80\""} {
		if _, e := decodeRecord([]byte(s)); e == nil {
			t.Fatal("invalid input accepted", s)
		}
	}
}

type operation struct {
	Op   string
	Args map[string]string
}

func invoke(m *Manager, q operation) object {
	var token string
	var b []byte
	var e error
	args := q.Args
	switch q.Op {
	case "view":
		b, e = m.View()
	case "acquire":
		token, e = m.Acquire(args["agent"])
	case "release":
		e = m.Release(args["token"])
	case "request_pause":
		b, e = m.RequestPause()
	case "resume":
		b, e = m.Resume(args["request_id"], args["direction"])
	case "acknowledge_pause":
		b, e = m.AcknowledgePause(args["token"], args["request_id"])
	case "confirm_direction":
		b, e = m.ConfirmDirection(args["token"], args["request_id"])
	default:
		panic("unexpected operation")
	}
	if e != nil {
		if errors.Is(e, casestore.ErrBusy) {
			return object{"error": "gate-timeout"}
		}
		if f, ok := e.(*failure); ok {
			return object{"error": f.kind}
		}
		return object{"error": "unexpected-store-error"}
	}
	var view any
	if b != nil {
		v, f := decodeRecord(b)
		if f != nil {
			panic(f)
		}
		view = v
	}
	return object{"view": view, "token": token, "error": nil}
}

// Never include control, owner, token or a raw OS error in the diagnostic.
func snapshotIssue(initial, concurrent, outcome object, after func() object) string {
	failure := func(phase string, v object) string {
		switch v["error"] {
		case "gate-timeout", "busy":
			return phase + " gate timeout"
		case "unexpected-store-error":
			return phase + " store error"
		}
		return ""
	}
	if why := failure("before", initial); why != "" {
		return why
	}
	if why := failure("write", outcome); why != "" {
		return why
	}
	if why := failure("read", concurrent); why != "" {
		return why
	}
	if reflect.DeepEqual(initial, concurrent) {
		return ""
	}
	final := after()
	if why := failure("after", final); why != "" {
		return why
	}
	if reflect.DeepEqual(final, concurrent) {
		return ""
	}
	return "intermediate snapshot"
}

func TestSnapshotIssue(t *testing.T) {
	m, base := fixture(t)
	observer := openCase(t, base)
	var blocked object
	must(m.store.WithLock(func() error {
		blocked = invoke(observer, operation{Op: "view"})
		return nil
	}))
	old, next, mixed := object{"view": "old"}, object{"view": "next"}, object{"view": "private"}
	for _, test := range []struct {
		a, b, w, c object
		want       string
	}{
		{old, old, nil, next, ""}, {old, next, nil, next, ""}, {old, mixed, nil, next, "intermediate snapshot"},
		{blocked, old, nil, next, "before gate timeout"}, {old, blocked, nil, next, "read gate timeout"},
		{old, old, blocked, next, "write gate timeout"}, {old, next, nil, blocked, "after gate timeout"},
		{old, object{"error": "unexpected-store-error"}, nil, next, "read store error"},
	} {
		got := snapshotIssue(test.a, test.b, test.w, func() object { return test.c })
		t.Logf("classification=%q", got)
		if got != test.want {
			t.Fatal(got, test.want)
		}
	}
}
