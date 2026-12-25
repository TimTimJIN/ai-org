package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestInPlace(t *testing.T) {
	base := t.TempDir()
	real, link := filepath.Join(base, "real"), filepath.Join(base, "link")
	if e := os.MkdirAll(filepath.Join(real, "版"), 0700); e != nil {
		t.Fatal(e)
	}
	if out, e := exec.Command("cmd", "/c", "mklink", "/J", link, real).CombinedOutput(); e != nil {
		t.Fatal(e, string(out))
	}
	if e := inPlace(filepath.Join(real, "版")); e != nil {
		t.Fatal(e)
	}
	file := filepath.Join(real, "版", "file")
	if e := os.WriteFile(file, nil, 0600); e != nil {
		t.Fatal(e)
	}
	if e := errors.Join(inPlace(file), inPlace(strings.ToUpper(file))); e != nil {
		t.Fatal(e)
	}
	if inPlace(filepath.Join(link, "版", "file")) == nil {
		t.Fatal("file elsewhere accepted")
	}
	if e := inPlace(filepath.Join(link, "版")); e == nil || !strings.Contains(e.Error(), real) {
		t.Fatal(e)
	}
	if inPlace(filepath.Join(base, "none")) == nil {
		t.Fatal("missing folder accepted")
	}
	// Nothing is installed or left behind through such a folder.
	if e := (release{Base: link, To: "v0.3.0-rc.99"}).check("版"); e == nil || !strings.Contains(e.Error(), "ordinary terminal") {
		t.Fatal(e)
	}
}
