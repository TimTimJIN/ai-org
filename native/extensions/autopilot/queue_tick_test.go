package autopilot

import (
	"strings"
	"testing"
)

func TestParseQueueTick(t *testing.T) {
	id := "case-" + strings.Repeat("a0", 16)
	for _, mode := range []string{"--dry-run", "--log"} {
		for _, args := range [][]string{{"tick", "--queue", id, mode}, {"tick", mode, "--queue", id}} {
			got, preview, ok := ParseQueueTick(args)
			if !ok || got != id || preview != (mode == "--dry-run") {
				t.Fatal(args)
			}
		}
	}
	for _, args := range [][]string{nil, {"tick"}, {"tick", "--queue", id}, {"tick", "--log", "--log", id}, {"tick", "--queue", id, "--queue"}, {"tick", "--queue=" + id, "--log", ""}, {"tick", "--queue", id, "--dry-run", "--log"}, {"tick", "--queue", id, "--log "}, {"tick", "--queue", id, "--dry"}, {"Tick", "--queue", id, "--log"}, {"tick", "--queue", " " + id, "--log"}, {"tick", "--queue", strings.ToUpper(id), "--log"}, {"tick", "--queue", id[:36], "--log"}, {"tick", "--queue", id + "0", "--log"}, {"tick", "--queue", id[:36] + "g", "--log"}, {"tick", "--queue", id[:36] + "\x00", "--log"}} {
		if got, p, ok := ParseQueueTick(args); got != "" || p || ok {
			t.Fatal(args)
		}
	}
}
