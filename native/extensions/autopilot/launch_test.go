package autopilot

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func TestReadOutcome(t *testing.T) {
	for _, x := range []struct {
		name, raw string
		code      int
		kind      string
		free      bool
	}{
		{"done", `{"outcome":"done","kind":"done","run_id":"r1","reason":""}`, 0, "done", true},
		{"done-but-failed", `{"outcome":"done","kind":"done","run_id":"r1"}`, 1, "crash", false},
		{"time-limit", `{"outcome":"stopped","kind":"time_limit","run_id":"r1"}`, 1, "time_limit", true},
		{"usage", `{"outcome":"stopped","kind":"usage_limit","run_id":"r1"}`, 1, "usage_limit", false},
		{"user", `{"outcome":"stopped","kind":"user_stop","run_id":"r1"}`, 1, "user_stop", false},
		{"stopped-done", `{"outcome":"stopped","kind":"done","run_id":"r1"}`, 0, "crash", false},
		{"started", `{"outcome":"started","kind":"","run_id":"r1"}`, 0, "crash", false},
		{"strange-kind", `{"outcome":"stopped","kind":"<b>","run_id":"r1"}`, 1, "crash", false},
		{"early-stop", `{"outcome":"stopped","kind":"auth","run_id":null,"run_dir":null,"reason":"x"}`, 1, "auth", false},
		{"no-file", "", 0, "crash", false},
		{"damaged", "{", 0, "crash", false},
		{"twice", `{"outcome":"done","outcome":"done","kind":"done"}`, 0, "crash", false},
	} {
		o := ReadOutcome([]byte(x.raw), x.code, "tail")
		if o.Kind != x.kind || o.Continue != x.free || *o.Exit != x.code || (o.Relay == "r1") != strings.Contains(x.raw, `"r1"`) || x.kind == "crash" && o.Reason != "tail" {
			t.Error(x.name, o)
		}
	}
	if o := ReadOutcome([]byte(`{"outcome":"done","kind":"done","run_id":"../x","run_dir":"y"}`), 0, ""); o.Relay != "" || o.Dir != "" {
		t.Error("unsafe relay ID", o)
	}
}

func TestRelayArgs(t *testing.T) {
	root, e := os.OpenRoot(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	a, b := "case-"+strings.Repeat("a", 32), "case-"+strings.Repeat("b", 32)
	if e = root.WriteFile(scheduleFile, []byte(`{"entries":[{"case":"`+a+`","project":"C:\\p q","task":"--x \"y\"","rounds":3},{"case":"`+b+`","project":"C:\\r"}]}`), 0600); e != nil {
		t.Fatal(e)
	}
	args, e := RelayArgs(root, Decision{Case: a, Mode: "unattended", Minutes: 20})
	if e != nil {
		t.Fatal(e)
	}
	want := []string{"run", "--case", a, "--project", `C:\p q`, "--mode", "cli", "--rounds", "3", "--max-reviews", "3", "--max-minutes", "20", "--turn-minutes", "20", "--result-file", "R", `--task=--x "y"`, "--unattended"}
	if got := args("R"); !slices.Equal(got, want) {
		t.Fatal(got)
	}
	args, e = RelayArgs(root, Decision{Case: b, Mode: "watch", Minutes: 60})
	if e != nil {
		t.Fatal(e)
	}
	if got := args("R"); got[len(got)-1] != "--next" || !slices.Contains(got, "30") {
		t.Fatal(got)
	}
	if _, e = RelayArgs(root, Decision{Case: "case-" + strings.Repeat("c", 32)}); e == nil {
		t.Fatal("unscheduled case")
	}
}
