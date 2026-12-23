package autopilot

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"testing"
)

func TestCompletedCursor(t *testing.T) {
	r, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	const id = "case-0123456789abcdef0123456789abcdef"
	base := "queue-" + id
	put := func(name, value string) {
		t.Helper()
		if err := r.WriteFile(name, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{"results", "holds"} {
		if err := r.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	task := `{"case":"` + id + `","project":"sample","steps":[{"id":"s","task":"one"}]}`
	sum := sha256.Sum256([]byte(task))
	zero, one := 0, 1
	c := Completion{Case: id, Run: "worker", Relay: "relay", Digest: hex.EncodeToString(sum[:]), Step: "s", Exit: &zero}
	state := `{"pending":"worker","next":0,"digest":"` + c.Digest + `"}`
	done := `{"run_id":"relay","kind":"done","outcome":"done"}`
	put(base+".json", task)
	put(base+".state.json", state)
	put("LOCK", `{"case":"`+id+`","run_id":"worker"}`)
	put("results/worker.json", done)
	reject := func(v Completion) {
		t.Helper()
		if p, e := CompletedCursor(r, v); e == nil || p != (Position{}) {
			t.Fatal("unexpected position", p)
		}
	}
	for _, change := range []func(*Completion){
		func(p *Completion) { p.Exit = nil }, func(p *Completion) { p.Exit = &one }, func(p *Completion) { p.Step = "other" }, func(p *Completion) { p.Run = "stale" }, func(p *Completion) { p.Relay = "other" }, func(p *Completion) { p.Index = 1 }, func(p *Completion) { p.Index = -1 },
	} {
		v := c
		change(&v)
		reject(v)
	}
	for _, bad := range []string{`{}`, `{"run_id":"relay","outcome":"done"}`, `{"run_id":"relay","kind":"done","outcome":"started"}`, `{"run_id":"relay","kind":"error","kind":"done","outcome":"done"}`} {
		put("results/worker.json", bad)
		reject(c)
	}
	put("results/worker.json", done)
	for _, name := range []string{"STOP", "holds/" + id + ".json", "continuous-" + id + ".lock"} {
		put(name, "")
		reject(c)
		if err := r.Remove(name); err != nil {
			t.Fatal(err)
		}
	}
	put(base+".json", task+" ")
	reject(c)
	put(base+".json", task)
	put(base+".state.json", `{"pending":"","next":0,"digest":"`+c.Digest+`"}`)
	reject(c)
	put(base+".state.json", state)
	p, e := CompletedCursor(r, c)
	if e != nil || p.Next != 1 || p.Digest != c.Digest || p.Pending != "" {
		t.Fatal(p, e)
	}
	if raw, e := r.ReadFile(base + ".state.json"); e != nil || string(raw) != state {
		t.Fatal("mutated cursor")
	}
}
