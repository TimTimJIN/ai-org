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

	if err := r.Mkdir("runs", 0700); err != nil {
		t.Fatal(err)
	}
	ledger := "runs/2026-12-23.jsonl"
	put("LOCK", `{"case":"`+id+`","run_id":"worker","pid":123,"day":"2026-12-23"}`)
	common := `{"case":"` + id + `","run_id":"worker","day":"2026-12-23","step":"s",`
	start := common + `"event":"start"}` + "\n"
	end := common + `"event":"end","kind":"done","exit_code":0,"hold":false,"relay_run_id":"relay"}` + "\n"
	ok := func() bool { return true }
	unchanged := func(owner int, check func() bool) {
		t.Helper()
		if _, err := SaveCompletion(r, r, c, owner, check); err == nil {
			t.Fatal("unexpected write")
		}
		if raw, e := r.ReadFile(base + ".state.json"); e != nil || string(raw) != state {
			t.Fatal("lost pending")
		}
	}
	for _, bad := range []string{start, end, end + start, start + start + end, start + end + end, start + common + `"event":"end","kind":"done","exit_code":0,"hold":true,"relay_run_id":"relay"}`} {
		put(ledger, bad)
		unchanged(123, ok)
	}
	put(ledger, start+end)
	if e := r.Mkdir(id, 0700); e != nil {
		t.Fatal(e)
	}
	mirror := id + "/" + caseJournal
	unchanged(123, ok)
	for _, bad := range []string{start, end, end + start, start + end + end, start + start + end, start + end[:len(end)-1], start + common + "\"event\":\"end\",\"kind\":\"other\"}\n"} {
		put(mirror, bad)
		unchanged(123, ok)
	}
	put(mirror, start+end)
	unchanged(123, func() bool {
		if present(r, base+".state.json.committing") {
			put(mirror, start)
		}
		return true
	})
	put(mirror, start+end)
	unchanged(123, func() bool {
		if present(r, base+".state.json.committing") {
			newer := start + common + "\"event\":\"end\",\"kind\":\"done\",\"exit_code\":0,\"hold\":false,\"relay_run_id\":\"relay\",\"minutes\":2}\n"
			put(ledger, newer)
			put(mirror, newer)
		}
		return true
	})
	put(ledger, start+end)
	put(mirror, start+end)
	unchanged(0, ok)
	unchanged(124, ok)
	unchanged(123, nil)
	calls := 0
	unchanged(123, func() bool { calls++; return calls < 2 })
	if calls != 2 {
		t.Fatal("did not reach recheck")
	}
	tmp := base + ".state.json.committing"
	unchanged(123, func() bool {
		if present(r, tmp) {
			put(tmp, "invalid")
		}
		return true
	})
	if present(r, tmp) {
		t.Fatal("own staging file retained")
	}
	unchanged(123, func() bool {
		if present(r, tmp) {
			put("STOP", "")
		}
		return true
	})
	if err := r.Remove("STOP"); err != nil {
		t.Fatal(err)
	}
	unchanged(123, func() bool {
		if present(r, tmp) {
			if err := r.Rename(tmp, tmp+".saved"); err != nil {
				t.Fatal(err)
			}
			put(tmp, "replacement")
		}
		return true
	})
	if raw, e := r.ReadFile(tmp); e != nil || string(raw) != "replacement" {
		t.Fatal("removed foreign file")
	}
	put(tmp, "existing")
	unchanged(123, ok)
	if raw, e := r.ReadFile(tmp); e != nil || string(raw) != "existing" {
		t.Fatal("discarded competing file")
	}
	if err := r.Remove(tmp); err != nil {
		t.Fatal(err)
	}
	var nested error
	p, e = SaveCompletion(r, r, c, 123, func() bool {
		if present(r, tmp) {
			_, nested = SaveCompletion(r, r, c, 123, ok)
		}
		return true
	})
	if e != nil || p.Next != 1 || nested == nil || present(r, tmp) {
		t.Fatal("commit", e, nested)
	}
	if _, err := SaveCompletion(r, r, c, 123, ok); err == nil {
		t.Fatal("replayed")
	}
	if raw, e := r.ReadFile(base + ".state.json"); e != nil || string(raw) != `{"digest":"`+c.Digest+`","next":1,"pending":""}`+"\n" {
		t.Fatal("position", string(raw), e)
	}
}
