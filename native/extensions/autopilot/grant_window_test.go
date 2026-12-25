package autopilot

import (
	"strings"
	"testing"
	"time"
)

func TestGrantWindow(t *testing.T) {
	const raw = `{"scope":"ok","starts":"2026-01-01T00:00:00Z","expires":"2026-01-01T01:00:00Z","revoked":false}`
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, at := range []time.Time{now, now.Add(time.Hour - time.Nanosecond), now.In(time.FixedZone("east", 3600))} {
		if !ValidateWindow([]byte(raw), "ok", at) {
			t.Fatal(at)
		}
	}
	for _, at := range []time.Time{{}, now.Add(-time.Nanosecond), now.Add(time.Hour), now.Add(time.Hour + 1)} {
		if ValidateWindow([]byte(raw), "ok", at) {
			t.Fatal(at)
		}
	}
	for _, pair := range [][2]string{{"false", "true"}, {"false", "null"}, {"false", `"false"`}, {"ok\"", "other\""}, {"scope", "Scope"}, {"false", `false,"rev\u006fked":false`}, {"false", `false,"extra":0`}, {`,"revoked":false`, ""}, {"00Z", "00.1Z"}, {"00Z", "00+00:00"}, {"01:00", "00:00"}, {"00Z", "00z"}, {"2026", "bad!"}, {"ok\"", string([]byte{255}) + "\""}, {"}", "}{}"}} {
		if ValidateWindow([]byte(strings.Replace(raw, pair[0], pair[1], 1)), "ok", now) {
			t.Fatal(pair)
		}
	}
	padded := raw + strings.Repeat(" ", 4096-len(raw))
	if !ValidateWindow([]byte(padded), "ok", now) || ValidateWindow([]byte(padded+" "), "ok", now) || ValidateWindow([]byte(raw), "", now) {
		t.Fatal("bounds")
	}
}
