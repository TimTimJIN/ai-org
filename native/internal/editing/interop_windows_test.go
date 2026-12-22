//go:build windows

package editing

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"testing"
)

// Optional differential check against an explicitly selected, frozen legacy
// hub. The runtime and all native tests are independent of this interpreter.
func TestLegacyRoundTrip(t *testing.T) {
	hub := os.Getenv("AI_ORG_TEST_LEGACY_HUB")
	if hub == "" {
		t.Skip("optional legacy interop")
	}
	m, base := fixture(t)
	script := `
import sys,json
sys.path.insert(0,sys.argv[1])
from pathlib import Path
from workspace_hub import CaseStore
from case_editing import CaseEditing
e=CaseEditing(CaseStore(Path(sys.argv[2])),sys.argv[3])
cmd=json.load(sys.stdin)
if cmd["action"]=="first":
 t=e.acquire("旧担当")
 print(json.dumps({"token":t}))
elif cmd["action"]=="check":
 e.require_owner(cmd["token"])
 assert e.control_view()["phase"]=="pending"
 e.acknowledge_pause(cmd["token"],cmd["id"])
elif cmd["action"]=="last":
 e.require_owner(cmd["token"])
 assert e.control_view()["direction"]=="引継ぎ🦀"
 assert not e.control_view()["needs_direction_confirmation"]
 e.release(cmd["token"])
`
	old := func(action, token, id string) []byte {
		in, e := json.Marshal(object{"action": action, "token": token, "id": id})
		must(e)
		cmd := exec.Command("python", "-I", "-B", "-X", "utf8", "-c", script, hub, base, testID)
		cmd.Stdin = bytes.NewReader(in)
		out, err := cmd.Output()
		if err != nil {
			t.Fatal("interop failed at", action, err)
		}
		return out
	}
	var data map[string]string
	must(json.Unmarshal(old("first", "", ""), &data))
	must(m.Verify(data["token"]))
	must(m.Release(data["token"]))
	token, e := m.Acquire("Go担当")
	must(e)
	view, e := m.RequestPause()
	must(e)
	var obj object
	must(json.Unmarshal(view, &obj))
	id := obj["request_id"].(string)
	old("check", token, id)
	_, e = m.Resume(id, "引継ぎ🦀")
	must(e)
	_, e = m.ConfirmDirection(token, id)
	must(e)
	old("last", token, id)
	if m.Verify(token) == nil {
		t.Fatal("stale credentials")
	}
}
