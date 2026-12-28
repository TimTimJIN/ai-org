package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ai-org/turn"
)

func TestCommand(t *testing.T) {
	now := time.Date(2026, 1, 1, 10, 11, 12, 0, time.FixedZone("test", 3600))
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	cfg := turn.Config{Data: filepath.Join(dir, "data"), Local: filepath.Join(dir, "local"), RootCase: "case-" + strings.Repeat("0", 32), ChildCase: "case-" + strings.Repeat("1", 32), CodexHold: "00000000-0000-4000-8000-000000000001", Thread: "00000000-0000-4000-8000-000000000002", Schedules: []turn.Schedule{{Name: "next-1", Cron: "*/5 * * * *"}}}
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{nil, {"--config", path}, {"--config", "config.json", "pause"}, {"--config", path, "begin"}} {
		if out, code := run(args, now); code != 1 || !strings.HasPrefix(out, "ERROR ") {
			t.Fatal(out)
		}
	}
	if out, code := run([]string{"--config", path, "pause"}, now); code != 0 || out != "PAUSED 10:11:12 []\n" {
		t.Fatal(out)
	}
	if _, err = os.Stat(cfg.Data); !os.IsNotExist(err) {
		t.Fatal("pause touched data")
	}
	if out, code := run([]string{"--config", path, "begin", "test"}, now); code != 0 || !strings.HasPrefix(out, "PAUSE 進められる案件なし") {
		t.Fatal(out)
	}
}
