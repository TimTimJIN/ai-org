package turn

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMeasuredTurn(t *testing.T) {
	c := sample(t)
	queue := seed(t, c)
	now := time.Date(2026, 12, 28, 23, 59, 58, 0, time.FixedZone("JST", 9*3600))
	call := func(want string, args ...string) string {
		t.Helper()
		s, rc := Run(c, now, args)
		if !strings.HasPrefix(s, want) || (rc != 0) != (want == "ERROR") {
			t.Fatalf("%q %d", s, rc)
		}
		return s
	}
	call("GO ", "begin", "one")
	call("GO ", "begin", "two", "next-2")
	before := read(t, queue)
	call("WAIT ", "set", "two", "0", "done")
	call("WAIT ", "set", "two", "1", "done")
	if read(t, queue) != before {
		t.Fatal("cross turn change")
	}
	call("WAIT ", "measure", "other", "Codex", "Codex", "work", "-", "-")
	call("ERROR", "measure", "one", "Codex", "Codex", "work", "Codex", "-")
	call("ERROR", "measure", "one", "Codex", "Codex", "private", "-", "-")
	call("計測 ", "measure", "one", "Claude Code", "Codex", "work", "Claude Code", "Codex")
	now = now.Add(time.Second * 3)
	call("計測量", "measure", "one", "tokens", "13")
	call("ERROR", "measure", "one", "tokens", "26")
	call("計測 ", "measure", "one", "Claude Code", "Codex", "verify", "-", "-", "rework")
	now = now.Add(-time.Second)
	call("ERROR", "end", "one", "private")
	now = now.Add(2 * time.Second)
	call("set ", "set", "one", "0", "done")
	call("LOG ", "end", "one", "private")
	call("WAIT ", "end", "one", "retry")
	files, err := filepath.Glob(filepath.Join(c.dir(), "timeline-*.json"))
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	b := read(t, files[0])
	var data []workPart
	if strings.Contains(b, "private") || json.Unmarshal([]byte(b), &data) != nil || len(data) != 2 || data[0].Tokens == nil || *data[0].Tokens != 13 || !data[1].Completed || !data[1].Rework || data[0].Run != data[1].Run || data[0].End.Sub(data[0].Start) != 3*time.Second {
		t.Fatal("invalid intervals")
	}
	for _, p := range data {
		raw, _ := json.Marshal(p)
		t.Logf("INTERVAL %s", raw)
	}
	if _, err = os.Stat(filepath.Join(c.dir(), "runlog.jsonl")); err != nil {
		t.Fatal(err)
	}
}
func TestMeasurementRollback(t *testing.T) {
	c := sample(t)
	seed(t, c)
	dt := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	for _, args := range [][]string{{"begin", "x"}, {"measure", "x", "Codex", "Codex", "work", "-", "-"}} {
		if s, rc := Run(c, dt, args); rc != 0 {
			t.Fatal(s)
		}
	}
	path := filepath.Join(c.dir(), "turn.json")
	before := read(t, path)
	// The legacy log fails after staging; the new file must roll back too.
	if err := os.Mkdir(filepath.Join(c.dir(), "runlog.jsonl"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, rc := Run(c, dt.Add(time.Second), []string{"end", "x"}); rc == 0 {
		t.Fatal("log error hidden")
	}
	names, _ := filepath.Glob(filepath.Join(c.dir(), "timeline-*.json"))
	if len(names) != 0 || read(t, path) != before {
		t.Fatal("partial publish")
	}
}

func TestInterruptedMeasurement(t *testing.T) {
	c := sample(t)
	seed(t, c)
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	for _, args := range [][]string{{"begin", "x"}, {"measure", "x", "Codex", "Codex", "work", "-", "-"}} {
		if s, rc := Run(c, now, args); rc != 0 {
			t.Fatal(s)
		}
	}
	f := disk()
	f.rename = func(src, dst string) error {
		if filepath.Base(dst) == "turn.json" {
			panic("interrupt")
		}
		return os.Rename(src, dst)
	}
	func() {
		defer func() {
			if recover() != "interrupt" {
				t.Fatal("missing interruption")
			}
		}()
		f.run(c, now.Add(time.Second), []string{"end", "x"})
	}()
	names, _ := filepath.Glob(filepath.Join(c.dir(), "timeline-*.json"))
	if len(names) != 1 {
		t.Fatal(names)
	}
	path := names[0]
	original := read(t, path)
	broken := strings.ReplaceAll(original, "Codex", "Gemini")
	put(t, path, broken)
	if _, rc := Run(c, now.Add(time.Second*2), []string{"end", "x"}); rc == 0 || read(t, path) != broken {
		t.Fatal("collision")
	}
	put(t, path, original)
	if s, rc := Run(c, now.Add(time.Second*3), []string{"end", "x"}); rc != 0 || !strings.HasPrefix(s, "LOG ") || read(t, path) != original {
		t.Fatal(s)
	}
	if s, _ := Run(c, now.Add(time.Second*4), []string{"end", "x"}); !strings.HasPrefix(s, "WAIT ") {
		t.Fatal(s)
	}
}
