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
	for _, s := range []string{"75.0%", "1 / 20", "Geminiの確認", "監視正常", "未送信 2 件", "開発版のみ 4 件", "記録を確認", "GitHubへの送信には毎回確認", "差分全体が承認済みの通常更新", "検証に合格した場合だけ", "対象外の変更がある場合や判断できない場合は確認"} {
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

func TestDashboardGatedRecommendations(t *testing.T) {
	for _, monitor := range []string{"healthy", "testing", "paused", "stale_or_clock_error", "unknown", "held", "watch_notify"} {
		for _, open := range []int{0, 1} {
			r := report{
				Monitor: monitor, Runs: autopilot.Metrics{Open: open},
				Handoff: handoff{State: "ready", Deferred: map[string]string{}, Steps: []step{{ID: "P1-76", Actions: []string{"gemini"}}}},
				Release: release{Tracking: delta{Ahead: 3, Behind: 7}, Installed: delta{Ahead: 9, Behind: 1}},
			}
			r.selectNext("")
			var buf bytes.Buffer
			if err := dashboard(&buf, r); err != nil {
				t.Fatal(err)
			}
			html := buf.String()
			if strings.Contains(html, "Geminiの確認") != (monitor == "healthy" && open == 0) || strings.Contains(html, "終了記録のない実行") != (open == 1) {
				t.Fatal(monitor, open)
			}
			for _, want := range []string{"未送信 3 件", "未取得 7 件", "開発版のみ 9 件", "使用版のみ 1 件"} {
				if !strings.Contains(html, want) {
					t.Fatal(want)
				}
			}
		}
	}
}
