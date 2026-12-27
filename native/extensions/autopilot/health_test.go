package autopilot

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"
)

func TestWatchdog(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	now := time.Date(2026, 12, 23, 2, 0, 0, 0, time.Local)
	write := func(name, data string) {
		t.Helper()
		if e := root.WriteFile(name, []byte(data), 0600); e != nil {
			t.Fatal(e)
		}
	}
	want := func(reason string, alert bool) {
		t.Helper()
		h := Health(root, a, now)
		if h.Status != reason || h.Alert != alert {
			t.Fatal(h, reason)
		}
	}
	base := "queue-" + a
	beat := func(status string, minutes int) {
		t.Helper()
		b, _ := json.Marshal(pulse{At: now.Add(-time.Duration(minutes) * time.Minute).Unix(), Status: status})
		write(base+".pulse.json", string(b))
	}
	want("no_queue", true)
	q := `{"case":"` + a + `","project":"test","steps":[{"id":"first","task":"test"}]}`
	write(base+".json", q)
	want("uninitialized", true)
	write(base+".state.json", fmt.Sprintf(`{"digest":"%x","next":0,"pending":""}`, sha256.Sum256([]byte(q))))
	want("no_heartbeat", true)
	beat("usage", 34)
	want("usage", false)
	beat("usage", 35)
	want("missed_ticks", true)
	beat("idle", 34)
	want("idle", false)
	beat("idle", 35)
	want("missed_ticks", true)
	beat("idle", 507)
	want("missed_ticks", true)
	beat("running", 7)
	want("worker_lost", true)
	write("LOCK", "{}")
	want("running", false)
	beat("running", 80)
	want("overdue", true)
	beat("git_changed", 0)
	want("git_changed", true)
	write("limits.json", `{"max_runs_per_day":0}`)
	want("limit", false)
	write(base+".state.json", fmt.Sprintf(`{"digest":"%x","next":0,"pending":"first"}`, sha256.Sum256([]byte(q))))
	want("interrupted", true)
	beat("running", 80)
	want("overdue", true)
	now = now.Add(10 * time.Hour)
	want("overdue", true)
	write("STOP", "")
	want("stopped", false)
}
