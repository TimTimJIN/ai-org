package editing

import (
	"crypto/sha256"
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

// The only input is the private fixture created by this test. Both candidate
// and rollback are new directories, never a restore over existing data.
func frozenFiles(t *testing.T, base string) map[string][32]byte {
	t.Helper()
	files := map[string][32]byte{}
	tree := os.DirFS(base)
	err := fs.WalkDir(tree, ".", func(name string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			t.Fatal("nonregular fixture entry")
		}
		b, e := fs.ReadFile(tree, name)
		if e != nil {
			return e
		}
		files[name] = sha256.Sum256(b)
		return nil
	})
	if err != nil || len(files) == 0 {
		t.Fatal("invalid snapshot", err)
	}
	return files
}

func TestPausedCopyRehearsal(t *testing.T) {
	pausedCopy(t, false)
}

// Exercise a mixed tree. A successful transport alone is not evidence
// that a restored case can be reopened with its original permissions.
func TestProtectedRollback(t *testing.T) {
	pausedCopy(t, true)
}

func pausedCopy(t *testing.T, protected bool) {
	m, base := fixture(t)
	writeRoles(t, base, "codex-implements", true)
	retired, e := m.Acquire("Codex synthetic")
	must(e)
	_, e = m.Recover(ownerClaim(t, base), "fixture", "synthetic process ended")
	must(e)
	token, e := m.Acquire("Codex synthetic")
	must(e)
	claim := ownerClaim(t, base)
	_, e = m.ReleaseTurn(token)
	must(e)
	_, e = m.RequestPause()
	must(e)
	status, e := m.Observe()
	must(e)
	if status.State != "paused" || status.Owner != nil {
		t.Fatal("not stopped")
	}
	history, e := m.History()
	must(e)
	if len(history.Recoveries) != 1 {
		t.Fatal("fixture history")
	}
	must(m.store.Close())
	system := filepath.Join(os.Getenv("SYSTEMROOT"), "System32")
	if !filepath.IsAbs(system) {
		t.Fatal("system tools unavailable")
	}
	acl := func(dir, flag string) {
		t.Helper()
		must(exec.Command(filepath.Join(system, "icacls.exe"), filepath.Join(caseDir(dir), "TASK.json"), flag).Run())
	}
	if protected {
		must(os.Mkdir(filepath.Join(caseDir(base), "空 directory"), 0700))
		acl(base, "/inheritance:d")
	}
	expected := frozenFiles(t, base)
	permissions := frozenPermissions(t, base)
	copyNew := func(from string) string {
		t.Helper()
		dest := filepath.Join(t.TempDir(), "停止コピー")
		if protected {
			// No privileges, owner changes or existing destinations. Require
			// the exact same owner and group as well as the protected DACL.
			if _, err := os.Lstat(dest); !os.IsNotExist(err) {
				t.Fatal("destination not fresh")
			}
			cmd := exec.Command(filepath.Join(system, "robocopy.exe"), from, dest, "/E", "/COPY:DATS", "/XJ", "/R:0", "/W:0", "/NFL", "/NDL", "/NJH", "/NJS")
			err := cmd.Run()
			if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1 {
				t.Fatal("fixture transfer", err)
			}
		} else {
			must(os.CopyFS(dest, os.DirFS(from)))
		}
		if !maps.Equal(expected, frozenFiles(t, dest)) {
			t.Fatal("copy changed")
		}
		if !maps.Equal(permissions, frozenPermissions(t, dest)) {
			t.Fatal("copy permissions changed")
		}
		return dest
	}
	backup := copyNew(base)
	candidate := copyNew(backup)
	if protected {
		acl(candidate, "/reset")
		if !maps.Equal(expected, frozenFiles(t, candidate)) || maps.Equal(permissions, frozenPermissions(t, candidate)) {
			t.Fatal("permission-only damage not isolated")
		}
		// Never open the damaged copy as a case.
		candidate = copyNew(backup)
		empty := filepath.Join(caseDir(candidate), "空 directory")
		must(os.Rename(empty, empty+"-moved"))
		if !maps.Equal(expected, frozenFiles(t, candidate)) || maps.Equal(permissions, frozenPermissions(t, candidate)) {
			t.Fatal("empty directory drift not isolated")
		}
		candidate = copyNew(backup)
		records, err := filepath.Glob(filepath.Join(caseDir(candidate), ".editing", "recovery-*.json"))
		if err != nil || len(records) != 1 {
			t.Fatal("expected one synthetic recovery")
		}
		must(os.WriteFile(records[0], []byte("{}"), 0600))
		if maps.Equal(expected, frozenFiles(t, candidate)) || !maps.Equal(permissions, frozenPermissions(t, candidate)) {
			t.Fatal("history-only damage not isolated")
		}
		candidate = copyNew(backup)
	}
	check := func(dir string) {
		t.Helper()
		for range 2 {
			reader := openCase(t, dir)
			got, e := reader.Observe()
			must(e)
			records, e := reader.History()
			must(e)
			if !reflect.DeepEqual(status, got) || !reflect.DeepEqual(history, records) {
				t.Fatal("state changed")
			}
			if reader.Verify(token) == nil || reader.Verify(retired) == nil {
				t.Fatal("old token accepted")
			}
			if _, e = reader.Acquire("Codex synthetic"); e == nil {
				t.Fatal("claim on stopped copy")
			}
			must(reader.store.Close())
		}
		if !maps.Equal(expected, frozenFiles(t, dir)) {
			t.Fatal("read or denial changed content")
		}
		if !maps.Equal(permissions, frozenPermissions(t, dir)) {
			t.Fatal("read or denial changed permissions")
		}
	}
	check(candidate)
	// Model a legacy save that drops the turn identifier entirely in memory.
	roles := readJSON(t, filepath.Join(caseDir(candidate), rolesFile))
	if roles[turnClaimKey] != claim {
		t.Fatal("turn not recorded")
	}
	before, e := json.Marshal(roles)
	must(e)
	delete(roles, turnClaimKey)
	legacy, e := json.Marshal(roles)
	must(e)
	simulated := maps.Clone(expected)
	key := filepath.ToSlash(filepath.Join(testID, rolesFile))
	if _, ok := expected[key]; !ok {
		t.Fatal("role record not inventoried")
	}
	if sha256.Sum256(before) == sha256.Sum256(legacy) {
		t.Fatal("unchanged role record")
	}
	simulated[key] = sha256.Sum256(legacy)
	if maps.Equal(expected, simulated) {
		t.Fatal("missing turn not detected")
	}
	must(os.WriteFile(filepath.Join(caseDir(candidate), "TASK.json"), []byte("{}"), 0600))
	if maps.Equal(expected, frozenFiles(t, candidate)) {
		t.Fatal("corrupt copy accepted")
	}
	rollback := copyNew(backup)
	check(rollback)
	if os.CopyFS(rollback, os.DirFS(candidate)) == nil {
		t.Fatal("overwrote rollback")
	}
	for _, dir := range []string{base, backup, rollback} {
		if !maps.Equal(expected, frozenFiles(t, dir)) {
			t.Fatal("protected snapshot changed")
		}
		if !maps.Equal(permissions, frozenPermissions(t, dir)) {
			t.Fatal("snapshot permissions changed")
		}
	}
	t.Logf("verified %d files, %d descriptors and one recovery", len(expected), len(permissions))
}
