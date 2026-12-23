package editing

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"unsafe"
)

// Rehearse creation in a private temporary directory from a descriptor
// captured in this test. Never ingest external descriptors or write over
// existing files. The payload is synthetic and written only after checking
// the security descriptor on the newly created file.
func TestDescriptorAtCreation(t *testing.T) {
	src := filepath.Join(t.TempDir(), "source.txt")
	dst := filepath.Join(t.TempDir(), "restored.txt")
	payload := []byte("synthetic")
	must(os.WriteFile(src, payload, 0600))
	exe := filepath.Join(os.Getenv("SYSTEMROOT"), "System32", "icacls.exe")
	if !filepath.IsAbs(exe) {
		t.Fatal("missing system directory")
	}
	must(exec.Command(exe, src, "/inheritance:d").Run())
	sd := fixtureDescriptor(t, src)
	create := func(dst string, sd []byte) (*os.File, error) {
		name, e := syscall.UTF16PtrFromString(dst)
		if e != nil {
			return nil, e
		}
		var sa syscall.SecurityAttributes
		sa.Length = uint32(unsafe.Sizeof(sa))
		sa.SecurityDescriptor = uintptr(unsafe.Pointer(&sd[0]))
		h, e := syscall.CreateFile(name, syscall.GENERIC_WRITE, syscall.FILE_SHARE_READ, &sa, syscall.CREATE_NEW, syscall.FILE_ATTRIBUTE_NORMAL, 0)
		runtime.KeepAlive(sd)
		if e != nil {
			return nil, e
		}
		return os.NewFile(uintptr(h), dst), nil
	}
	// Compare a post-creation change with a file originally created
	// with a protected descriptor. Never reuse a mismatched destination.
	explicit := filepath.Join(t.TempDir(), "explicit.txt")
	source, e := create(explicit, sd)
	must(e)
	must(source.Close())
	must(os.WriteFile(explicit, payload, 0600))
	restore := func(src, dst string, replayInheritance bool) bool {
		t.Helper()
		expected := fixtureDescriptor(t, src)
		original, e := os.ReadFile(src)
		must(e)
		var file *os.File
		if replayInheritance {
			// Known policy of this fixture only. Prepare an empty sibling
			// with the same inherited entries and then disable inheritance.
			empty, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			must(err)
			must(empty.Close())
			must(exec.Command(exe, dst, "/inheritance:d").Run())
			file, e = os.OpenFile(dst, os.O_WRONLY, 0)
		} else {
			file, e = create(dst, expected)
		}
		must(e)
		defer file.Close()
		if !bytes.Equal(expected, fixtureDescriptor(t, dst)) {
			info, e := file.Stat()
			must(e)
			if info.Size() != 0 {
				t.Fatal("data before verification")
			}
			return false
		}
		_, e = file.Write(original)
		must(e)
		must(file.Close())
		if f, e := create(dst, expected); e == nil {
			f.Close()
			t.Fatal("overwrote destination")
		} else if !os.IsExist(e) {
			t.Fatal(e)
		}
		data, e := os.ReadFile(dst)
		must(e)
		if !bytes.Equal(data, payload) || !bytes.Equal(expected, fixtureDescriptor(t, dst)) || !bytes.Equal(expected, fixtureDescriptor(t, src)) {
			t.Fatal("restore changed")
		}
		return true
	}
	if !restore(explicit, dst, false) {
		t.Fatal("explicit descriptor not reproduced")
	}
	candidate := filepath.Join(t.TempDir(), "after-change.txt")
	if !restore(src, candidate, false) {
		t.Log("post-creation descriptor mismatch, candidate left empty")
		info, e := os.Stat(candidate)
		must(e)
		if info.Size() != 0 {
			t.Fatal("mismatched copy populated")
		}
	}
	if !restore(src, filepath.Join(t.TempDir(), "policy.txt"), true) {
		t.Fatal("known policy did not reproduce permissions")
	}
	if !bytes.Equal(sd, fixtureDescriptor(t, src)) {
		t.Fatal("source changed")
	}
}
