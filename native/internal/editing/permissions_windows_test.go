package editing

import (
	"crypto/sha256"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"unsafe"
)

func fixtureDescriptor(t *testing.T, file string) []byte {
	t.Helper()
	get := syscall.NewLazyDLL("advapi32.dll").NewProc("GetFileSecurityW")
	const sections = 1 | 2 | 4
	path, e := syscall.UTF16PtrFromString(file)
	if e != nil {
		t.Fatal(e)
	}
	var n uint32
	// Self-relative descriptors contain offsets, not process pointers.
	read := func(b []byte) error {
		var p *byte
		if len(b) > 0 {
			p = &b[0]
		}
		ok, _, err := get.Call(uintptr(unsafe.Pointer(path)), sections, uintptr(unsafe.Pointer(p)), uintptr(len(b)), uintptr(unsafe.Pointer(&n)))
		if ok == 0 {
			return err
		}
		return nil
	}
	if read(nil) != syscall.ERROR_INSUFFICIENT_BUFFER || n == 0 {
		t.Fatal("cannot size security descriptor")
	}
	b := make([]byte, n)
	if e = read(b); e != nil {
		t.Fatal(e)
	}
	if int(n) != len(b) {
		t.Fatal("descriptor length changed")
	}
	return b
}

// Only compare descriptors inside private fixtures. No identifiers or
// access entries are printed. The audit covers owner, group and DACL, not SACL.
func frozenPermissions(t *testing.T, base string) map[string][32]byte {
	t.Helper()
	out := map[string][32]byte{}
	must(fs.WalkDir(os.DirFS(base), ".", func(name string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if !d.IsDir() && !d.Type().IsRegular() {
			t.Fatal("unexpected fixture entry")
		}
		b := fixtureDescriptor(t, filepath.Join(base, name))
		out[name] = sha256.Sum256(b)
		return nil
	}))
	return out
}

func TestPermissionOnlyChange(t *testing.T) {
	base := t.TempDir()
	name := filepath.Join(base, "sample.txt")
	must(os.WriteFile(name, []byte("sample"), 0600))
	initial := frozenPermissions(t, base)
	files := frozenFiles(t, base)
	// Keep existing permissions but make inherited entries explicit on
	// this disposable file. Never modify the case fixture or a real ACL.
	exe := filepath.Join(os.Getenv("SYSTEMROOT"), "System32", "icacls.exe")
	if !filepath.IsAbs(exe) {
		t.Fatal("missing system directory")
	}
	if err := exec.Command(exe, name, "/inheritance:d").Run(); err != nil {
		t.Fatal(err)
	}
	explicit := frozenPermissions(t, base)
	if maps.Equal(initial, explicit) || !maps.Equal(files, frozenFiles(t, base)) {
		t.Fatal("permission-only drift not isolated")
	}
	// A byte copy may silently return to inherited permissions. Such a
	// candidate must not be counted as a verified restore.
	copyDir := filepath.Join(t.TempDir(), "copy")
	must(os.CopyFS(copyDir, os.DirFS(base)))
	if !maps.Equal(files, frozenFiles(t, copyDir)) || maps.Equal(explicit, frozenPermissions(t, copyDir)) {
		t.Fatal("expected descriptor mismatch despite equal contents")
	}
	// Only this fixture's inheritance policy changed. Reapply that policy
	// to its disposable copy and verify the entire descriptor. This does
	// not demonstrate restoration of arbitrary custom access entries.
	must(exec.Command(exe, filepath.Join(copyDir, "sample.txt"), "/inheritance:d").Run())
	if !maps.Equal(explicit, frozenPermissions(t, copyDir)) || !maps.Equal(files, frozenFiles(t, copyDir)) || !maps.Equal(explicit, frozenPermissions(t, base)) {
		t.Fatal("descriptor restore failed")
	}
}
