package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Real launcher and guard, with a disposable session and no external model.
func TestStableClaudeGuard(t *testing.T) {
	if apart(t) {
		return
	}
	id, _ := setup(t)
	data := os.Getenv("AI_ORG_DATA")
	base := filepath.Join(t.TempDir(), "試験 install")
	root := filepath.Join(base, "current")
	home := filepath.Join(base, "v1.0.0-rc.2")
	exe := filepath.Join(root, "dev.exe")
	target := filepath.Join(home, "native", "ai-org.exe")
	for _, b := range []struct{ dest, src string }{{exe, "../forward"}, {target, "."}} {
		if raw, e := exec.Command("go", "build", "-trimpath", "-o", b.dest, b.src).CombinedOutput(); e != nil {
			t.Fatal(e, string(raw))
		}
	}
	tmp := t.TempDir()
	t.Setenv("TMP", tmp)
	t.Setenv("TEMP", tmp)
	t.Setenv("AI_ORG_CONFIG", filepath.Join(tmp, "absent.json"))
	location, e := json.Marshal(map[string]string{"data": data, "project": base})
	check(t, e)
	check(t, os.WriteFile(filepath.Join(root, "location.json"), location, 0600))
	ptr := filepath.Join(data, "ai-org-home.txt")
	check(t, os.WriteFile(ptr, []byte(home), 0600))
	path := filepath.Join(tmp, "claude", "proj", "abc", "scratchpad", "ai-org-"+id+".token")
	command(t, "start", id, "--agent", "Claude Code fixture", "--token-file", path)
	payload := func(name, kind, sub string) []byte {
		raw, e := json.Marshal(map[string]any{"session_id": "abc", "agent_id": sub, "tool_input": map[string]string{kind: filepath.Join(data, "cases", id, name)}})
		check(t, e)
		return raw
	}
	call := func(name string, raw []byte, want int, extra ...string) {
		t.Helper()
		c := exec.Command(exe, append([]string{"claude-guard"}, extra...)...)
		c.Stdin = bytes.NewReader(raw)
		c.Env = append(os.Environ(), "PATH="+tmp)
		out, err := c.Output()
		if c.ProcessState == nil || c.ProcessState.ExitCode() != want || len(out) != 0 || (err == nil) != (want == 0) {
			t.Fatalf("scenario %s expected %d got %v", name, want, err)
		}
		t.Logf("%s exit=%d", name, want)
	}
	valid := payload("STATUS.md", "file_path", "")
	call("owner", valid, 0)
	call("notebook", payload("outputs/x.ipynb", "notebook_path", ""), 0)
	call("sub", payload("STATUS.md", "file_path", "sub"), 2)
	call("roles", payload("ROLES.json", "file_path", ""), 2)
	call("internal", payload(".editing/owner.json", "file_path", ""), 2)
	call("malformed", []byte("{"), 2)
	call("null", []byte("null"), 2)
	call("non-utf8", []byte("{\"name\":\"\xff\"}"), 2)
	call("oversize", append(bytes.Repeat([]byte(" "), 8<<20), valid...), 2)
	for _, raw := range []string{"null", "{\"name\":\"\xff\"}"} {
		child := exec.Command(target, "dev", "claude-guard")
		child.Stdin = bytes.NewBufferString(raw)
		if err := child.Run(); err == nil || child.ProcessState == nil || child.ProcessState.ExitCode() != 2 {
			t.Fatal("direct guard accepted malformed event")
		}
	}
	call("extra", valid, 2, "extra")
	command(t, "finish", id, "--token-file", path, "--status-unchanged")
	call("released", valid, 2)
	check(t, os.WriteFile(ptr, []byte("missing"), 0600))
	call("selector", valid, 2)
	check(t, os.WriteFile(ptr, []byte(home), 0600))
	check(t, os.WriteFile(target, []byte("not an executable"), 0700))
	call("bad-image", valid, 2)
}
