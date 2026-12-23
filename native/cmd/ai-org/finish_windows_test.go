package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// A sharing violation before releasing the owner and one during final
// cleanup require different responses. Only the original owner can retry.
func TestInterruptedFinish(t *testing.T) {
	for _, stage := range []string{"owner", "cleanup"} {
		t.Run(stage, func(t *testing.T) {
			id, _ := setup(t)
			dir := t.TempDir()
			path, next := filepath.Join(dir, "first.token"), filepath.Join(dir, "second.token")
			start := func(name, file string) { command(t, "start", id, "--agent", name, "--token-file", file) }
			start("Codex first", path)
			locked := path
			if stage == "owner" {
				locked = filepath.Join(os.Getenv("AI_ORG_DATA"), "cases", id, ".editing", "owner.json")
			}
			handle, err := os.Open(locked)
			check(t, err)
			attempt := func() error {
				var out bytes.Buffer
				return run([]string{"finish", "--case", id, "--token-file", path, "--status-unchanged"}, &out)
			}
			err = attempt()
			check(t, handle.Close())
			if !errors.Is(err, syscall.Errno(32)) {
				t.Fatalf("expected sharing violation, got %T", err)
			}
			if _, err = os.Stat(path); err != nil {
				t.Fatal("missing original file")
			}
			var state struct {
				Owner *string
				Mine  bool
			}
			check(t, json.Unmarshal([]byte(command(t, "status", id, "--token-file", path, "--json")), &state))
			if stage == "owner" {
				if state.Owner == nil || *state.Owner != "Codex first" || !state.Mine {
					t.Fatal("missing retained owner")
				}
				command(t, "guard", id, "--token-file", path)
				check(t, attempt())
				if _, err = os.Stat(path); !os.IsNotExist(err) {
					t.Fatal("retry left grant file")
				}
			} else if state.Owner != nil || state.Mine {
				t.Fatal("cleanup failure retained ownership")
			}
			start("Codex second", next)
			if attempt() == nil {
				t.Fatal("stale finish accepted")
			}
			command(t, "guard", id, "--token-file", next)
			command(t, "finish", id, "--token-file", next, "--status-unchanged")
		})
	}
}
