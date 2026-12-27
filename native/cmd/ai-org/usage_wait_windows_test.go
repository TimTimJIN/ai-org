package main

import (
	"ai-org/native/extensions/autopilot"
	"ai-org/native/internal/allocate"
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestUsageWait(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	row := func(agent, window string, used int, read, reset time.Duration) allocate.Usage {
		return allocate.Usage{Agent: agent, Window: window, UsedPercent: used, ReadAt: now.Add(read), ResetsAt: now.Add(reset)}
	}
	const m, h = time.Minute, time.Hour
	unread := errors.New("unread")
	for name, c := range map[string]struct {
		saved, codex []allocate.Usage
		err          error
		want         time.Duration // Zero starts.
	}{
		// Merge sorts by window name. Exercise both orders after sorting.
		"5h resets later":       {saved: []allocate.Usage{row("codex", "5h", 90, -m, 4*h), row("codex", "week", 100, -m, h)}, want: 4 * h},
		"week resets later":     {saved: []allocate.Usage{row("codex", "5h", 100, -m, h), row("codex", "week", 90, -m, 24*h)}, want: 24 * h},
		"reversed input":        {saved: []allocate.Usage{row("codex", "week", 100, -m, h), row("codex", "5h", 90, -m, 4*h)}, want: 4 * h},
		"equal resets":          {saved: []allocate.Usage{row("codex", "week", 91, -m, h), row("codex", "5h", 90, -m, h)}, want: h},
		"later below threshold": {saved: []allocate.Usage{row("codex", "week", 89, -m, 24*h), row("codex", "5h", 90, -m, h)}, want: h},

		"none":              {},
		"used up":           {saved: []allocate.Usage{row("codex", "5h", 100, -m, h)}, want: h},
		"10% left":          {saved: []allocate.Usage{row("claude-code", "5h", 90, -m, h)}, want: h},
		"11% left":          {saved: []allocate.Usage{row("claude-code", "5h", 89, -m, h)}},
		"30% left":          {saved: []allocate.Usage{row("codex", "5h", 70, -m, h), row("claude-code", "5h", 70, -m, h)}},
		"old record":        {saved: []allocate.Usage{row("codex", "week", 95, -20*h, h)}, want: h},
		"reset now":         {saved: []allocate.Usage{row("codex", "5h", 100, -h, 0)}},
		"future record":     {saved: []allocate.Usage{row("codex", "5h", 100, 5*m+1, h)}},
		"both, latest":      {saved: []allocate.Usage{row("codex", "5h", 100, -m, 3*h), row("claude-code", "5h", 95, -m, 2*h)}, want: 3 * h},
		"other window":      {saved: []allocate.Usage{row("codex", "5h", 100, -6*h, -h), row("codex", "week", 92, -6*h, 9*h)}, want: 9 * h},
		"not in a relay":    {saved: []allocate.Usage{row("gemini", "day", 100, -m, h)}},
		"codex log":         {codex: []allocate.Usage{row("codex", "5h", 100, -m, h)}, want: h},
		"newer log":         {saved: []allocate.Usage{row("codex", "5h", 100, -h, h)}, codex: []allocate.Usage{row("codex", "5h", 3, -m, 5*h)}},
		"log unread":        {err: unread},
		"log unread, saved": {saved: []allocate.Usage{row("codex", "5h", 100, -m, h)}, err: unread, want: h},
		"future saved, log": {saved: []allocate.Usage{row("codex", "5h", 20, 2*h, 3*h)}, codex: []allocate.Usage{row("codex", "5h", 95, 0, 5*h)}, want: 5 * h},
		"future log, saved": {saved: []allocate.Usage{row("codex", "5h", 95, 0, 5*h)}, codex: []allocate.Usage{row("codex", "5h", 20, 2*h, 3*h)}, want: 5 * h},
		"future log":        {codex: []allocate.Usage{row("codex", "5h", 100, 5*m+1, h)}},
		"corrected clock":   {codex: []allocate.Usage{row("codex", "5h", 100, 5*m, h)}, want: h},
		"bad log row":       {codex: []allocate.Usage{row("codex", "", 100, -m, h)}},
	} {
		t.Run(name, func(t *testing.T) {
			root, err := os.OpenRoot(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			agents := []allocate.Agent{{ID: "gemini", Name: "Gemini", State: "ready", Roles: []string{"review"}}}
			if c.saved != nil { // Otherwise Codex is missing from a file written by hand.
				agents = append(agents, relayAgents...)
			}
			config, err := allocate.Merge(allocate.Config{SchemaVersion: 1, Agents: agents}, c.saved)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := json.Marshal(config)
			if err == nil {
				err = root.WriteFile(autopilot.AgentsFile, raw, 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			got, err := usageWait(root, func() ([]allocate.Usage, error) { return c.codex, c.err }, func() time.Time { return now })
			want := time.Time{}
			if c.want != 0 {
				want = now.Add(c.want)
			}
			if err != nil || !got.Equal(want) {
				t.Fatal(got, err)
			}
			// The threshold is the one of allocate.
			if len(c.saved) == 1 && c.saved[0].Agent != "gemini" {
				for _, s := range allocate.Assess(config, now, 30*m) {
					if s.ID == c.saved[0].Agent && (s.Level == "exhausted" || s.Level == "critical") == got.IsZero() && c.codex == nil {
						t.Fatal(s, got)
					}
				}
			}
		})
	}
}

func TestUsageWaitFile(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	none := func() ([]allocate.Usage, error) { t.Error("read without a file"); return nil, nil }
	if until, err := usageWait(root, none, time.Now); err != nil || !until.IsZero() {
		t.Fatal(until, err)
	}
	for _, raw := range []string{"", "{", "{}", `{"schema_version":2,"agents":[],"usage":[]}`} {
		if err = os.WriteFile(filepath.Join(dir, autopilot.AgentsFile), []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err = usageWait(root, none, time.Now); err == nil {
			t.Fatal(raw)
		}
		if _, err = setUsage(root, allocate.Usage{Agent: "codex", Window: "5h", ReadAt: time.Now(), ResetsAt: time.Now().Add(time.Hour)}); err == nil {
			t.Fatal("replaced a broken file", raw)
		}
		if b, _ := os.ReadFile(filepath.Join(dir, autopilot.AgentsFile)); string(b) != raw {
			t.Fatal("changed", raw)
		}
	}
}

func TestSetUsage(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	now := time.Now().UTC().Truncate(time.Second)
	u := allocate.Usage{Agent: "codex", Window: "5h", UsedPercent: 40, ReadAt: now, ResetsAt: now.Add(time.Hour)}
	set := func(u allocate.Usage, ok bool) allocate.Config {
		t.Helper()
		if _, err := setUsage(root, u); (err == nil) != ok {
			t.Fatal(u, err)
		}
		raw, _ := os.ReadFile(filepath.Join(dir, autopilot.AgentsFile))
		c, err := allocate.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	set(u, true)
	week := u
	week.Window, week.UsedPercent = "week", 7
	set(week, true)
	other := u
	other.Agent = "claude-code"
	set(other, true)
	u.UsedPercent, u.ReadAt = 0, now.Add(-time.Minute) // Even an older reading replaces.
	c := set(u, true)
	if len(c.Agents) != 2 || len(c.Usage) != 3 || c.Usage[0] != week || c.Usage[1] != other || c.Usage[2] != u {
		t.Fatal(c)
	}
	before, _ := os.ReadFile(filepath.Join(dir, autopilot.AgentsFile))
	for _, change := range []func(*allocate.Usage){
		func(u *allocate.Usage) { u.Agent = "gemini" },
		func(u *allocate.Usage) { u.Window = " " },
		func(u *allocate.Usage) { u.UsedPercent = 101 },
		func(u *allocate.Usage) { u.UsedPercent = -1 },
		func(u *allocate.Usage) { u.ResetsAt = u.ReadAt },
	} {
		bad := u
		change(&bad)
		set(bad, false)
	}
	if after, _ := os.ReadFile(filepath.Join(dir, autopilot.AgentsFile)); !bytes.Equal(before, after) {
		t.Fatal("changed")
	}

	// Writers at the same time never damage the file. One that loses is told.
	var wait sync.WaitGroup
	results := make([]error, 8)
	for i := range results {
		wait.Go(func() {
			v := u
			v.Window = string(rune('a' + i))
			_, results[i] = setUsage(root, v)
		})
	}
	wait.Wait()
	raw, _ := os.ReadFile(filepath.Join(dir, autopilot.AgentsFile))
	c, err = allocate.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	saved := 0
	for _, err := range results {
		if err == nil {
			saved++
		}
	}
	_, leftover := root.Stat(autopilot.AgentsFile + ".committing")
	if saved == 0 || len(c.Usage) != 3+saved || leftover == nil {
		t.Fatal(saved, c)
	}
}
