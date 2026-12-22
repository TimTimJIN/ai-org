package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func fixture(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	must(os.WriteFile("synthetic.marker", []byte("p141"), 0600))
}
func putFile(k string, b []byte) {
	if b == nil {
		err := os.Remove(k + ".json")
		if err != nil && !os.IsNotExist(err) {
			panic(err)
		}
		return
	}
	must(os.WriteFile(k+".json", b, 0600))
}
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
		t.Fatal("set CORPUS to the frozen p1-31-compat fixture directory")
	}
	var blobs map[string]map[string][]byte
	raw, err := os.ReadFile(filepath.Join(root, "files.json"))
	must(err)
	must(json.Unmarshal(raw, &blobs))
	stream, err := os.Open(filepath.Join(root, "corpus.jsonl"))
	must(err)
	defer stream.Close()
	fixture(t)
	var observer *worker
	if parallel {
		observer = launchWorker(t)
	}
	readBusy, writeBusy := 0, 0
	lines := bufio.NewScanner(stream)
	lines.Buffer(make([]byte, 65536), 4<<20)
	seen := map[string]bool{}
	ops := map[string]int{}
	n := 0
	for lines.Scan() {
		row, fail := pyLoads(lines.Bytes())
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
		q := request{Op: in["op"].(string), Args: map[string]string{}, Fresh: fmt.Sprintf("%032x", len(seen)+400)}
		ops[q.Op]++
		for k, v := range in["args"].(object) {
			q.Args[k] = v.(string)
		}
		before := map[string][]byte{}
		for _, k := range []string{"control", "owner"} {
			b, ok := blobs[k+"s"][in[k].(string)]
			if !ok {
				t.Fatal(id, "missing fixture")
			}
			before[k] = b
			putFile(k, b)
		}
		prev, _ := pyLoads(before["control"])
		old, _ := prev.(object)
		var outcome object
		if parallel {
			view := request{Op: "view"}
			initial := observer.call(view)
			seenView := make(chan object, 1)
			go func() { seenView <- observer.call(view) }()
			outcome = step(q)
			concurrent := <-seenView
			if outcome["error"] == "busy" {
				writeBusy++
			}
			if concurrent["error"] == "busy" {
				readBusy++
			} else if !reflect.DeepEqual(initial, concurrent) && !reflect.DeepEqual(observer.call(view), concurrent) {
				t.Fatal("intermediate snapshot", id)
			}
		} else {
			outcome = step(q)
		}
		wire, err := json.Marshal(outcome)
		must(err)
		wire, _ = restore(wire)
		decoded, f := pyLoads(wire)
		if f != nil {
			t.Fatal("invalid wire", id)
		}
		result := decoded.(object)
		got := object{"view": mask(result["view"], old), "error": result["error"], "ok": result["error"] == nil}
		for _, k := range []string{"control", "owner"} {
			raw := read(k + ".json")
			var after any = "absent"
			if raw != nil {
				if bytes.Equal(raw, before[k]) {
					after = "same"
				} else {
					v, f := pyLoads(raw)
					if f != nil || len(raw) > maxBytes {
						t.Fatal(id, "bad publication")
					}
					m := v.(object)
					if k == "owner" {
						token, _ := result["token"].(string)
						if m["claim_id"] != q.Fresh || len(token) != 64 || m["proof"] != fmt.Sprintf("%x", sha256.Sum256([]byte(token))) {
							t.Fatal(id, "invalid claim")
						}
						after = object{"agent": m["agent"]}
					} else {
						if q.Op == "request_pause" && m["request_id"] != q.Fresh {
							t.Fatal(id, "invalid request")
						}
						after = mask(m, old)
					}
				}
			}
			got[k+"_after"] = after
		}
		want := r["expect"].(object)
		if e, ok := want["error"].(object); ok {
			want["error"] = e["kind"]
		}
		portable(got)
		if !reflect.DeepEqual(got, want) {
			if n < 4 {
				t.Errorf("%s got %.480v want %.480v", id, got, want)
			}
			n++
		}
	}
	must(lines.Err())
	if parallel {
		t.Logf("read busy=%d, write busy=%d", readBusy, writeBusy)
	}
	t.Logf("unique=%d mismatches=%d operations=%v", len(seen), n, ops)
	if readBusy+writeBusy != 0 || n != 0 || len(seen) != 4437 || len(ops) != 7 {
		t.Fail()
	}
}
func TestCodec(t *testing.T) {
	for _, s := range []string{"1E5", "1.000000000E5", "-0", "-0.0", "5e-324", "1e16", "123456789012345678901234567890", "NaN", "Infinity", "-Infinity", `"\u0000fNaN"`, `"\\u0000sdead"`, `"\ud800\udc00"`} {
		v, e := pyLoads([]byte(s))
		if e != nil {
			t.Fatal(e)
		}
		b, err := json.Marshal(v)
		must(err)
		b, lone := restore(b)
		if lone {
			t.Fatal(s)
		}
		w, e := pyLoads(b)
		if e != nil || !reflect.DeepEqual(v, w) {
			t.Fatal(s, string(b))
		}
	}
	if _, e := pyLoads([]byte(strings.Repeat("[", 220) + "1" + strings.Repeat("]", 220))); e != nil {
		t.Fatal(e)
	}
}

func TestLiteralTagsAndLimits(t *testing.T) {
	for _, s := range []string{"\x00sdead", "\x00fNaN", "\x00z", "\x00sdead\x00z", "\\u0000sdead", "\x00s", "🦀", "\\", "\x00fInfinity"} {
		raw, e := json.Marshal(object{s: s})
		must(e)
		x, f := pyLoads(raw)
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
		v, f := pyLoads(raw)
		if f != nil || textLength(v.(string)) != n {
			t.Fatal("NUL length", n)
		}
		raw = []byte("\"" + strings.Repeat("\\udfff", n) + "\"")
		v, f = pyLoads(raw)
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
		if _, e := pyLoads([]byte(s)); e == nil {
			t.Fatal("invalid input accepted", s)
		}
	}
}
