package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAllocate(t *testing.T) {
	file := filepath.Join(t.TempDir(), "agents.json")
	at := func(d time.Duration) string { return time.Now().Add(d).Format(time.RFC3339) }
	usage := func(id string, used int, read time.Duration) string {
		return fmt.Sprintf(`{"agent":%q,"window":"week","used_percent":%d,"read_at":%q,"resets_at":%q}`, id, used, at(read), at(5*time.Hour))
	}
	save := func(rows ...string) {
		putFile(t, file, `{"schema_version":1,"agents":[{"id":"one","name":"One","state":"ready","roles":["implement","review"]},{"id":"two","name":"Two","state":"ready","roles":["implement","review"]},{"id":"three","name":"Three","state":"trial","roles":["review"]}],"usage":[`+strings.Join(rows, ",")+`]}`)
	}
	ask := func(args ...string) (d struct {
		Decision, Implementer string
		Reviewers, Reasons    []string
		RetryAt               string `json:"retry_at"`
		Agents                []struct{ Level string }
	}) {
		t.Helper()
		var out bytes.Buffer
		check(t, run(append([]string{"allocate", "--file", file}, args...), &out))
		check(t, json.Unmarshal(out.Bytes(), &d))
		return
	}
	save(usage("one", 80, -time.Minute), usage("two", 20, -time.Minute))
	if d := ask(); d.Decision != "run" || d.Implementer != "two" || d.Reviewers[0] != "one" || d.Agents[0].Level != "saving" || d.Agents[2].Level != "unknown" {
		t.Fatal(d)
	}
	if d := ask("--reviewers", "2"); d.Decision != "wait" || d.Implementer != "" || d.Reviewers == nil {
		t.Fatal("a reviewer on trial", d)
	}
	save(usage("one", 100, -time.Minute), usage("two", 20, -time.Minute))
	if d := ask("--implementer", "one"); d.Decision != "wait" || d.RetryAt == "" {
		t.Fatal(d)
	}
	save(usage("one", 95, -time.Minute), usage("two", 20, -time.Hour))
	if d := ask(); d.Decision != "wait" {
		t.Fatal(d)
	}
	if d := ask("--essential"); d.Decision != "run" || d.Implementer != "one" || d.Agents[1].Level != "unknown" {
		t.Fatal(d)
	}
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	record := func(day string, read time.Duration, used string, more string) {
		putFile(t, filepath.Join(home, "sessions", "2026", "01", day, "log.jsonl"), `{"type":"other","payload":{"text":"rate_limits private words"}}`+"\n"+
			fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":%s,"window_minutes":10080,"resets_at":%d},"secondary":null}}}`, at(read), used, time.Now().Add(time.Hour).Unix())+"\n"+more)
	}
	if run([]string{"allocate", "--file", file, "--codex", "two"}, &bytes.Buffer{}) == nil {
		t.Fatal("no record")
	}
	record("01", -time.Hour, "1", "")
	record("02", -time.Minute, "79.5", `{"timestamp":"half "rate_limits"`)
	save(usage("one", 50, -time.Minute))
	if d := ask("--codex", "two"); d.Decision != "run" || d.Implementer != "one" || d.Agents[1].Level != "saving" {
		t.Fatal(d)
	}
	record("03", -2*time.Minute, "5", "") // A later session, but an older reading.
	if d := ask("--codex", "two"); d.Agents[1].Level != "saving" {
		t.Fatal("older reading", d)
	}
	record("03", -time.Second, "101", "") // Unreadable, so nothing older may stand in for it.
	if run([]string{"allocate", "--file", file, "--codex", "two"}, &bytes.Buffer{}) == nil {
		t.Fatal("skipped a broken record")
	}
	record("03", -2*time.Minute, "5", "")
	putFile(t, filepath.Join(home, "auth.json"), "") // Signed in after the reading.
	if run([]string{"allocate", "--file", file, "--codex", "two"}, &bytes.Buffer{}) == nil {
		t.Fatal("record of an earlier sign-in")
	}
	check(t, os.Remove(filepath.Join(home, "auth.json")))
	if run([]string{"allocate", "--file", file, "--codex", "nobody"}, &bytes.Buffer{}) == nil {
		t.Fatal("unknown agent")
	}
	for _, args := range [][]string{{"allocate"}, {"allocate", "--file", file, "x"}, {"allocate", "--file", file, "--reviewers", "4"}, {"allocate", "--file", file, "--max-age", "0s"}, {"allocate", "--file", file + "x"}} {
		if run(args, &bytes.Buffer{}) == nil {
			t.Error(args)
		}
	}
}
