package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"testing"
	"time"
)

func mixedReads(t *testing.T, base, data, old, current string) {
	t.Helper()
	type outcome struct {
		phase string
		err   error
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	for round := range 12 {
		start := make(chan struct{})
		done := make(chan outcome, 2)
		for i, program := range []string{old, current} {
			args := []string{"status", "--case", sampleID, "--json"}
			if (round+i)%3 == 0 {
				args = []string{"work-state", "--case", sampleID}
			}
			c := exec.CommandContext(ctx, program, args...)
			c.Dir = base
			c.Env = []string{"SYSTEMROOT=" + os.Getenv("SYSTEMROOT"), "PATH=" + data, "TEMP=" + base, "TMP=" + base, "USERPROFILE=" + base, "AI_ORG_DATA=" + data}
			go func() {
				<-start
				raw, e := c.Output()
				var state struct{ Phase string }
				if e == nil {
					e = json.Unmarshal(raw, &state)
				}
				done <- outcome{state.Phase, e}
			}()
		}
		close(start)
		for range 2 {
			r := <-done
			if r.err != nil || r.phase != "active" {
				t.Errorf("round %d unexpected result: %v", round, r.err)
			}
		}
		if t.Failed() {
			t.FailNow()
		}
	}
	t.Log("12 paired launches across two versions")
}
