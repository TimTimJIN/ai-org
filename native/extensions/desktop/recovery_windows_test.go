package desktop

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const syntheticID = "case-00112233445566778899aabbccddeeff"

// Exit without releasing the claim. Do not read settings or any live store.
func TestDesktopInterruptedOwnerChild(t *testing.T) {
	if os.Getenv("TEST_DESKTOP_EXIT") != "synthetic" {
		t.Skip()
	}
	if b, e := os.ReadFile("synthetic-test"); e != nil || string(b) != "fixture" {
		t.Fatal("fixture")
	}
	root, e := os.Getwd()
	if e != nil {
		t.Fatal(e)
	}
	s, e := casestore.Open(root, syntheticID)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = editing.New(s).Acquire("Codex 合成試験"); e != nil {
		t.Fatal(e)
	}
	os.Exit(27)
}

func TestDesktopInterruptedOwner(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, syntheticID)
	if e := os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(dir, "TASK.json"), []byte(`{"id":"`+syntheticID+`","schema_version":1,"title":"合成試験","objective":"","acceptance":"","created_at":"t"}`), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(root, "synthetic-test"), []byte("fixture"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, o := ownerDetails(root, syntheticID); o != nil {
		t.Fatal("unexpected owner")
	}
	if _, e := os.Lstat(filepath.Join(dir, ".editing")); !os.IsNotExist(e) {
		t.Fatal("read created state")
	}
	exe, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	cmd := exec.Command(exe, "-test.run=^TestDesktopInterruptedOwnerChild$")
	cmd.Dir = root
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = append(os.Environ(), "TEST_DESKTOP_EXIT=synthetic")
	if e = cmd.Run(); e == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 27 {
		t.Fatal("child", e)
	}
	text, o := ownerDetails(root, syntheticID)
	if o == nil || len(o.Claim) != 32 || !strings.Contains(text, "Codex 合成試験") || !strings.Contains(text, o.Claim) || !strings.Contains(text, o.Since) {
		t.Fatal("identity")
	}
	s, e := casestore.Open(root, syntheticID)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	m := editing.New(s)
	if _, e = m.Acquire("Codex other"); e == nil {
		t.Fatal("unattended takeover")
	}
	if _, e = m.RequestPause(); e != nil {
		t.Fatal(e)
	}
	if _, e = m.Recover(o.Claim, "operator", ""); e == nil {
		t.Fatal("empty reason")
	}
	if _, e = m.Recover(o.Claim, "operator", "synthetic exit verified"); e != nil {
		t.Fatal(e)
	}
	st, e := m.Observe()
	if e != nil || st.Owner != nil || st.Phase != "unassigned" || st.RequestID == nil {
		t.Fatal("pause changed")
	}
	if _, e = m.Resume(*st.RequestID, ""); e != nil {
		t.Fatal(e)
	}
	if _, e = m.Acquire("Codex other"); e != nil {
		t.Fatal(e)
	}
	if _, e = m.Recover(o.Claim, "operator", "obsolete"); e == nil {
		t.Fatal("stale release")
	}
	_, current := ownerDetails(root, syntheticID)
	if current == nil || current.Claim == o.Claim || current.Agent != "Codex other" {
		t.Fatal("wrong claim")
	}
	h, e := m.History()
	if e != nil || len(h.Recoveries) != 1 {
		t.Fatal("audit", e)
	}
}
