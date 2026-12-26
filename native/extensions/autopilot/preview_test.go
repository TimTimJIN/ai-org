package autopilot

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestValidPreview(t *testing.T) {
	id := "case-" + strings.Repeat("a", 32)
	for _, why := range []string{"stop", "lock", "outside", "limit", "no_candidate", "usage", "blocked", "git_changed"} {
		d := Decision{Action: "none", Why: why}
		if why == "usage" {
			if b, _ := json.Marshal(d); ValidPreview(b) {
				t.Fatal("no time")
			}
			d.Until = "2026-12-26T12:00:00+09:00"
		}
		if why == "blocked" || why == "git_changed" {
			d.Case = id
		}
		b, _ := json.Marshal(d)
		if !ValidPreview(b) {
			t.Fatal(why)
		}
	}
	d := Decision{Action: "would_run", Case: id, Minutes: 240, Mode: "watch", Skipped: []string{id}}
	b, _ := json.Marshal(d)
	if !ValidPreview(b) {
		t.Fatal(d)
	}
	d.Mode = "unattended"
	d.Minutes = 1
	b, _ = json.Marshal(d)
	if !ValidPreview(b) {
		t.Fatal(d)
	}
	base := string(b)
	for _, v := range []string{"0", "241", "1e0", "1.0", "null", "true", "-1"} {
		if ValidPreview([]byte(strings.Replace(base, "minutes\":1", "minutes\":"+v, 1))) {
			t.Fatal(v)
		}
	}
	none := `{"action":"none","why":"stop"}`
	for _, v := range []string{"null", none + none, `{"action":"none"}`, `{"action":"none","why":"blocked"}`, strings.Replace(base, id, "bad", 1), strings.Replace(base, "unattended", "auto", 1), none + "\xff", strings.Replace(none, "stop", "unknown", 1)} {
		if ValidPreview([]byte(v)) {
			t.Fatal(v)
		}
	}
	for _, v := range []string{`"\u0061ction":"none"`, `"Action":"none"`, `"extra":1`, `"skipped":null`, `"skipped":[null]`, `"mode":"watch"`, `"minutes":1`, `"case":"` + id + `"`} {
		if ValidPreview([]byte(none[:len(none)-1] + "," + v + "}")) {
			t.Fatal(v)
		}
	}
	limit := none + strings.Repeat(" ", 65536-len(none))
	if !ValidPreview([]byte(limit)) || ValidPreview([]byte(limit+" ")) {
		t.Fatal("limit")
	}
}
