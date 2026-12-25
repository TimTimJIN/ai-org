package autopilot

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestValidQueuePreview(t *testing.T) {
	id := "case-" + strings.Repeat("a", 32)
	for _, why := range strings.Fields("stopped held locked schedule_conflict interrupted no_queue uninitialized changed complete outside limit blocked") {
		b, _ := json.Marshal(Decision{Action: "none", Case: id, Why: why})
		if !ValidQueuePreview(b, id) {
			t.Fatal(why)
		}
	}
	b, _ := json.Marshal(Decision{Action: "would_run", Case: id, Minutes: 240, Mode: "unattended"})
	base := string(b)
	if !ValidQueuePreview(b, id) || ValidQueuePreview(b, "bad") {
		t.Fatal("binding")
	}
	for _, v := range []string{"0", "241", "1e0", "1.0", "null", "true", "-1"} {
		if ValidQueuePreview([]byte(strings.Replace(base, "240", v, 1)), id) {
			t.Fatal(v)
		}
	}
	for _, v := range []string{"null", base + base, base + "\xff", strings.Replace(base, "unattended", "watch", 1), strings.Replace(base, id, "case-"+strings.Repeat("b", 32), 1), `{"action":"none","why":"stop"}`, `{"action":"none","case":"` + id + `","why":"ready"}`} {
		if ValidQueuePreview([]byte(v), id) {
			t.Fatal(v)
		}
	}
	for _, v := range []string{`"\u0061ction":"would_run"`, `"Action":"none"`, `"skipped":[]`, `"why":"blocked"`} {
		if ValidQueuePreview([]byte(base[:len(base)-1]+","+v+"}"), id) {
			t.Fatal(v)
		}
	}
	limit := base + strings.Repeat(" ", 65536-len(base))
	if !ValidQueuePreview([]byte(limit), id) || ValidQueuePreview([]byte(limit+" "), id) {
		t.Fatal("limit")
	}
}
