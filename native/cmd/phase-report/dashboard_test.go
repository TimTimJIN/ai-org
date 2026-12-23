package main

import (
	"ai-org/native/extensions/autopilot"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDashboard(t *testing.T) {
	rate := 0.75
	r := report{AsOf: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC), Monitor: "healthy", Evidence: map[string]audit{}, Runs: autopilot.Metrics{WorkSeconds: 180, IdleSeconds: 60, Utilization: &rate}, Release: release{InstalledTag: "v1.0.0", Tracking: delta{Ahead: 2}, Installed: delta{Ahead: 4}}, Handoff: handoff{State: "ready", Steps: []step{{ID: "P1-76", Actions: []string{"gemini"}}}}}
	for id := range names {
		r.Evidence[id] = audit{Stage: "review"}
	}
	r.Evidence["P1-73"] = audit{Stage: "accepted"}
	r.Evidence["P1-74"] = audit{Stage: "accepted", Missing: []string{"private"}}
	r.Evidence["P1-75"] = audit{Stage: "measuring"}
	r.Evidence["P1-77"] = audit{Stage: "accepted"}
	r.Handoff.Deferred = map[string]string{"P1-77": "dependency"}
	var b bytes.Buffer
	if err := dashboard(&b, r); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"75.0%", "1 / 20", "Geminiの確認", "監視正常", "未送信 2 件", "開発版のみ 4 件", "記録を確認"} {
		if !strings.Contains(b.String(), s) {
			t.Fatal(s)
		}
	}
	if strings.Contains(b.String(), "private") {
		t.Fatal("raw evidence")
	}
	if dir := os.Getenv("PHASE_REPORT_TEST_DIR"); dir != "" {
		raw, err := json.MarshalIndent(r, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		for name, data := range map[string][]byte{"before.json": raw, "after.html": b.Bytes()} {
			f, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = f.Write(data); err != nil {
				t.Fatal(err)
			}
			if err = f.Close(); err != nil {
				t.Fatal(err)
			}
		}
	}
	r.Monitor = "paused"
	r.Release.InstalledTag = "<script>bad()</script>"
	r.Runs.Utilization = nil
	b.Reset()
	if err := dashboard(&b, r); err != nil || strings.Contains(b.String(), "<script>") || strings.Contains(b.String(), "Geminiの確認") || !strings.Contains(b.String(), "未計測") {
		t.Fatal(err)
	}
}
