package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func put(t *testing.T, p, b string) {
	t.Helper()
	if os.MkdirAll(filepath.Dir(p), 0700) != nil || os.WriteFile(p, []byte(b), 0600) != nil {
		t.Fatal(p)
	}
}
func fixture(t *testing.T) config {
	dir := t.TempDir()
	t.Chdir(dir)
	c := config{Data: dir, Parent: "case-" + strings.Repeat("1", 32), Child: "case-" + strings.Repeat("2", 32), Request: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", State: "monitor", Automation: "schedule", Thread: "thread"}
	put(t, "monitor.watch", "")
	put(t, "armed", "")
	put(t, "schedule", "status = \"ACTIVE\"\ntarget_thread_id = \"thread\"")
	put(t, "autopilot/test", "")
	for _, id := range []string{c.Parent, c.Child} {
		put(t, "cases/"+id+"/TASK.json", `{"id":"`+id+`","title":"sample","created_at":"t","objective":"o","acceptance":"a","schema_version":1}`)
	}
	put(t, "cases/"+c.Parent+"/.editing/work-control.json", `{"state":"active","request_id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","direction":"","requested_at":"2026-01-01T00:00:00Z","resumed_at":"2026-01-02T00:00:00Z"}`)
	if !c.ready() {
		t.Fatalf("fixture parent=%t child=%t", c.available(c.Parent), c.available(c.Child))
	}
	return c
}

const answer = `{"choice":"dispatch","proposal":"example"}`

func TestLead(t *testing.T) {
	for _, mode := range []string{"success", "cancel", "invalid", "failed"} {
		t.Run(mode, func(t *testing.T) {
			c := fixture(t)
			calls := 0
			send := func(ctx context.Context, q string) (string, error) {
				calls++
				if !exists("pending") || strings.Contains(q, c.Parent) || strings.Contains(q, c.Child) || !strings.Contains(q, "dispatch:") {
					t.Fatal("prompt")
				}
				switch mode {
				case "cancel":
					put(t, "STOP", "")
					select {
					case <-ctx.Done():
					case <-time.After(5 * time.Second):
						t.Fatal("no cancel")
					}
					if os.Remove("STOP") != nil {
						t.Fatal("fixture")
					}
				case "invalid":
					return "invalid", nil
				case "failed":
					return "", blocked
				}
				return answer, nil
			}
			ids := []string{"dispatch"}
			ok := mode == "success"
			if (c.dispatch(ids, send) == nil) != ok || exists("ready") != ok || !exists("pending") || exists("dispatch.proposal.txt") != ok {
				t.Fatal("receipt")
			}
			if c.dispatch(ids, send) == nil || calls != 1 {
				t.Fatal("duplicate")
			}
		})
	}
}
func TestGuards(t *testing.T) {
	c := fixture(t)
	for _, path := range []string{"STOP", "monitor.hold", "autopilot/STOP", "autopilot/LOCK", "autopilot/holds/" + c.Child + ".json", "autopilot/continuous-" + c.Parent + ".lock", "cases/" + c.Parent + "/relay/STOP", "cases/" + c.Child + "/relay/PENDING", "cases/" + c.Parent + "/relay/RUNNING", "cases/" + c.Child + "/.editing/owner.json", "cases/" + c.Child + "/.editing/work-control.json"} {
		put(t, path, "bad")
		if c.ready() {
			t.Fatal(path)
		}
		if os.Remove(path) != nil {
			t.Fatal("fixture")
		}
	}
	c.Request = "other"
	if c.ready() {
		t.Fatal("direction")
	}
	c.Request = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	for _, s := range []string{"status = \"PAUSED\"", "status = \"ACTIVE\"\ntarget_thread_id = \"other\"", "status = \"ACTIVE\"\nstatus = \"ACTIVE\"\ntarget_thread_id = \"thread\""} {
		put(t, "schedule", s)
		if c.ready() {
			t.Fatal("schedule")
		}
	}
}
func TestSelection(t *testing.T) {
	for _, raw := range []string{answer + " {}", strings.Replace(answer, "dispatch", "other", 1), strings.Replace(answer, "example", " ", 1), strings.Replace(answer, "example", `\u0000`, 1), strings.Replace(answer, "{", `{"ch\u006fice":"dispatch",`, 1), strings.Replace(answer, "{", `{"x":1,`, 1), strings.Repeat(" ", maxRaw) + answer, string([]byte{255}), "null"} {
		if _, _, e := parseChoice(raw, []string{"dispatch"}); e == nil {
			t.Fatal("unexpected choice")
		}
	}
}
func TestConcurrent(t *testing.T) {
	c := fixture(t)
	start := make(chan struct{})
	results := make(chan error, 4)
	sent := make(chan bool, 4)
	for range 4 {
		go func() {
			<-start
			results <- c.dispatch([]string{"dispatch"}, func(context.Context, string) (string, error) { sent <- true; return answer, nil })
		}()
	}
	close(start)
	ok := 0
	for range 4 {
		if <-results == nil {
			ok++
		}
	}
	if ok != 1 || len(sent) != 1 || !exists("ready") {
		t.Fatal("overlap", ok, len(sent))
	}
}
func TestMonitor(t *testing.T) {
	c := fixture(t)
	if c.pulse() != nil {
		t.Fatal("pulse")
	}
	for _, delta := range []time.Duration{time.Minute, -4 * time.Minute} {
		at := time.Now().Add(delta)
		if os.Chtimes("monitor.watch", at, at) != nil || c.pulse() == nil {
			t.Fatal("clock")
		}
	}
}
func TestLease(t *testing.T) {
	c := fixture(t)
	c.Lease = true
	// The retired monitor must not keep the lead alive, nor be required.
	if os.Remove("monitor.watch") != nil || c.pulse() != nil {
		t.Fatal("lease")
	}
	put(t, "monitor.watch", "")
	for _, x := range []struct {
		age time.Duration
		ok  bool
	}{{-time.Minute, false}, {11 * time.Minute, true}, {12 * time.Minute, false}, {time.Hour, false}} {
		at := time.Now().Add(-x.age)
		if os.Chtimes("schedule", at, at) != nil || (c.pulse() == nil) != x.ok {
			t.Fatal("age", x.age)
		}
	}
	live := "status = \"ACTIVE\"\ntarget_thread_id = \"thread\""
	for _, s := range []string{"", "status = \"PAUSED\"\ntarget_thread_id = \"thread\"", strings.Replace(live, "\"thread\"", "\"other\"", 1)} {
		put(t, "schedule", s)
		if c.pulse() == nil {
			t.Fatal("state", s)
		}
	}
	put(t, "schedule", live)
	for _, stop := range []string{"STOP", "monitor.hold"} {
		put(t, stop, "")
		if c.pulse() == nil || os.Remove(stop) != nil {
			t.Fatal(stop)
		}
	}
	if c.pulse() != nil || os.Remove("schedule") != nil || c.pulse() == nil {
		t.Fatal("missing")
	}
}
func TestLeaseExpiresDuringDispatch(t *testing.T) {
	c := fixture(t)
	c.Lease = true
	e := c.dispatch([]string{"dispatch"}, func(ctx context.Context, _ string) (string, error) {
		at := time.Now().Add(-13 * time.Minute)
		if os.Chtimes("schedule", at, at) != nil {
			t.Error("fixture")
		}
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
			t.Error("no cancel")
		}
		return answer, nil
	})
	if e == nil || exists("ready") || !exists("pending") {
		t.Fatal("receipt")
	}
}
func TestNextOffers(t *testing.T) {
	q := prompt([]string{"grant", "intent"})
	for _, id := range []string{"grant", "intent"} {
		if catalog[id] == "" || strings.Count(q, id+": ") != 1 {
			t.Fatal("offer", id)
		}
	}
	for _, id := range []string{"dispatch", "receipt"} {
		if strings.Contains(q, id+": ") {
			t.Fatal("completed")
		}
	}
}
func TestRouteOffer(t *testing.T) {
	q := prompt([]string{"route"})
	if catalog["route"] == "" || strings.Count(q, "route: ") != 1 {
		t.Fatal("missing route")
	}
	for _, id := range []string{"dispatch", "receipt", "grant", "intent", "origin", "bundle", "issuer"} {
		if strings.Contains(q, id+": ") {
			t.Fatal("completed")
		}
	}
}
func TestPreviewOffer(t *testing.T) {
	q := prompt([]string{"preview"})
	if catalog["preview"] == "" || strings.Count(q, "preview: ") != 1 {
		t.Fatal("missing preview")
	}
	for id := range catalog {
		if id != "preview" && strings.Contains(q, id+": ") {
			t.Fatal("unexpected offer", id)
		}
	}
}
func TestNamedOffer(t *testing.T) {
	q := prompt([]string{"named"})
	if catalog["named"] == "" || strings.Count(q, "named: ") != 1 {
		t.Fatal("missing named")
	}
	for id := range catalog {
		if id != "named" && strings.Contains(q, id+": ") {
			t.Fatal("unexpected offer", id)
		}
	}
}
func TestStagedOffer(t *testing.T) {
	q := prompt([]string{"staged"})
	if catalog["staged"] == "" || strings.Count(q, "staged: ") != 1 {
		t.Fatal("missing staged")
	}
	for id := range catalog {
		if id != "staged" && strings.Contains(q, id+": ") {
			t.Fatal("unexpected offer", id)
		}
	}
}
func TestOwnedOffer(t *testing.T) {
	q := prompt([]string{"owned"})
	if catalog["owned"] == "" || strings.Count(q, "owned: ") != 1 {
		t.Fatal("missing owned")
	}
	for id := range catalog {
		if id != "owned" && strings.Contains(q, id+": ") {
			t.Fatal("unexpected offer", id)
		}
	}
}
func TestMonitorOffer(t *testing.T) {
	q := prompt([]string{"monitor"})
	if catalog["monitor"] == "" || strings.Count(q, "monitor: ") != 1 {
		t.Fatal("missing monitor")
	}
	for id := range catalog {
		if id != "monitor" && strings.Contains(q, id+": ") {
			t.Fatal("unexpected offer", id)
		}
	}
}
func TestJournalOffer(t *testing.T) {
	q := prompt([]string{"journal"})
	if catalog["journal"] == "" || strings.Count(q, "journal: ") != 1 {
		t.Fatal("missing journal")
	}
	for id := range catalog {
		if id != "journal" && strings.Contains(q, id+": ") {
			t.Fatal("unexpected offer", id)
		}
	}
}
func TestControlOffers(t *testing.T) {
	next := []string{"recovery", "limits", "schedule"}
	q := prompt(next)
	for id := range catalog {
		want := 0
		if slices.Contains(next, id) {
			want = 1
		}
		if catalog[id] == "" || strings.Count(q, "\n"+id+": ") != want {
			t.Fatal(id)
		}
	}
}
