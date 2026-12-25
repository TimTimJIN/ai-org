package autopilot

import (
	"strings"
	"testing"
	"time"
)

func TestRecoverPlan(t *testing.T) {
	id := "case-" + strings.Repeat("a", 32)
	good := `{"case":"` + id + `","run_id":"20260102-030405-ab","day":"2026-01-02","pid":1}`
	old := time.Hour
	for _, x := range []struct {
		name, lock  string
		age         time.Duration
		lock1, rel1 bool
		want        string
	}{
		{"absent", "", old, false, false, "none"},
		{"ok", good, old, false, false, "recover"},
		{"young-readable", good, 0, false, false, "recover"},
		{"lock-alive", good, old, true, false, "wait"},
		{"relay-alive", good, old, false, true, "wait"},
		{"half-young", "{", 59 * time.Second, false, false, "wait"},
		{"half-future", "{", -time.Hour, false, false, "wait"},
		{"half-old", "{", time.Minute, false, false, "review"},
		{"blank", " ", old, false, false, "review"},
		{"trailing", good + "{}", old, false, false, "review"},
		{"array", "[]", old, false, false, "review"},
		{"utf8", good[:len(good)-1] + ",\"x\":\"\xff\"}", old, false, false, "review"},
		{"large", good + strings.Repeat(" ", 65536), old, false, false, "review"},
		{"duplicate", strings.Replace(good, `"pid"`, `"day"`, 1), old, false, false, "review"},
		{"escaped-duplicate", strings.Replace(good, `"pid"`, `"d\u0061y"`, 1), old, false, false, "review"},
		{"other-case-key", strings.Replace(good, `"day"`, `"Day"`, 1), old, false, false, "review"},
		{"no-case", strings.Replace(good, `"case"`, `"x"`, 1), old, false, false, "review"},
		{"upper-id", strings.Replace(good, id, strings.ToUpper(id), 1), old, false, false, "review"},
		{"path-run", strings.Replace(good, "2026010", "../2026", 1), old, false, false, "review"},
		{"dash-run", strings.Replace(good, `"20260102-`, `"-`, 1), old, false, false, "review"},
		{"number-run", strings.Replace(good, `"20260102-030405-ab"`, "1", 1), old, false, false, "review"},
		{"bad-day", strings.Replace(good, "2026-01-02", "2026-02-30", 1), old, false, false, "review"},
		{"short-day", strings.Replace(good, "2026-01-02", "2026-1-2", 1), old, false, false, "review"},
	} {
		action, c, r, d := RecoverPlan([]byte(x.lock), x.age, x.lock1, x.rel1)
		if action != x.want || (action == "recover") != (c == id && r != "" && d == "2026-01-02") || action != "recover" && c+r+d != "" {
			t.Error(x.name, action, c, r, d)
		}
	}
}
