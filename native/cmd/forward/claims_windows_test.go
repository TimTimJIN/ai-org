package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Keep all grants in a separate synthetic case. Never read the grant
// files or forward the caller's environment to either tested build.
func mixedClaims(t *testing.T, old, current string) {
	t.Helper()
	base := t.TempDir()
	folder := filepath.Join(base, "cases", sampleID)
	if e := os.MkdirAll(folder, 0700); e != nil {
		t.Fatal(e)
	}
	task := filepath.Join(folder, "TASK.json")
	original := []byte(`{"id":"` + sampleID + `","title":"sample","created_at":"t","objective":"o","acceptance":"a","schema_version":1}`)
	if e := os.WriteFile(task, original, 0600); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	programs := [2]string{old, current}
	env := []string{"SYSTEMROOT=" + os.Getenv("SYSTEMROOT"), "PATH=" + base, "TEMP=" + base, "TMP=" + base, "USERPROFILE=" + base, "AI_ORG_DATA=" + base}
	command := func(version int, action, path string, extra ...string) *exec.Cmd {
		args := []string{action, "--case", sampleID, "--token-file", path}
		cmd := exec.CommandContext(ctx, programs[version], append(args, extra...)...)
		cmd.Dir = base
		cmd.Env = env
		return cmd
	}
	wins := [2]int{}
	for round := 0; round < 14; round++ {
		paths := [2]string{}
		for i := range paths {
			paths[i] = filepath.Join(base, fmt.Sprintf("sample-%d-%d", round, i))
		}
		attempt := func(i int) int {
			c := command(i, "start", paths[i], "--agent", fmt.Sprintf("Codex fixture %d", i))
			_ = c.Run()
			if c.ProcessState == nil {
				return -1
			}
			return c.ProcessState.ExitCode()
		}
		var codes [2]int
		if round < 2 {
			// Demonstrate both directions independent of scheduler choices.
			codes[round] = attempt(round)
			codes[1-round] = attempt(1 - round)
		} else {
			ready := make(chan struct{})
			finished := make(chan int, 2)
			for i := range 2 {
				go func() {
					<-ready
					codes[i] = attempt(i)
					finished <- i
				}()
			}
			close(ready)
			<-finished
			<-finished
		}
		if codes != [2]int{0, 1} && codes != [2]int{1, 0} {
			t.Fatal("expected one grant", round, codes)
		}
		winner := codes[0]
		if round < 2 && winner != round {
			t.Fatal("ordered acquisition")
		}
		wins[winner]++
		other := 1 - winner
		denied := command(other, "finish", paths[other], "--status-unchanged")
		if denied.Run() == nil || denied.ProcessState == nil || denied.ProcessState.ExitCode() != 1 {
			t.Fatal("nonowner release", round)
		}
		for i := range 2 {
			raw, err := command(i, "status", paths[winner], "--json").Output()
			var active struct {
				Owner *string
				Mine  bool
			}
			if err != nil || json.Unmarshal(raw, &active) != nil || !active.Mine || active.Owner == nil || *active.Owner != fmt.Sprintf("Codex fixture %d", winner) {
				t.Fatal("owner mismatch", round, i)
			}
			if e := command(i, "guard", paths[winner]).Run(); e != nil {
				t.Fatal("owner guard", round, i)
			}
			loser := command(i, "guard", paths[other])
			if loser.Run() == nil || loser.ProcessState == nil || loser.ProcessState.ExitCode() != 1 {
				t.Fatal("nonowner guard", round, i)
			}
		}
		if e := command(other, "finish", paths[winner], "--status-unchanged").Run(); e != nil {
			t.Fatal("cross-version release", round)
		}
		for i, path := range paths {
			if _, e := os.Lstat(path); !os.IsNotExist(e) {
				t.Fatal("grant file left behind")
			}
			raw, e := command(i, "status", path, "--json").Output()
			var state struct {
				Phase string
				Owner *string
				Mine  bool
			}
			if e != nil || json.Unmarshal(raw, &state) != nil || state.Phase != "active" || state.Owner != nil || state.Mine {
				t.Fatal("release not observed")
			}
		}
		if b, e := os.ReadFile(task); e != nil || string(b) != string(original) {
			t.Fatal("task changed")
		}
	}
	t.Log("ordered pairs 2, simultaneous launch pairs 12, grants by version", wins)
}
