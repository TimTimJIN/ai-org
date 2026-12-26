package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLauncherDir(t *testing.T) {
	root := t.TempDir()
	bin, cmd := filepath.Join(root, "mingw64", "bin"), filepath.Join(root, "cmd")
	for _, dir := range []string{bin, cmd} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if launcherDir(bin) != bin {
		t.Fatal("no launcher there")
	}
	if err := os.WriteFile(filepath.Join(cmd, "git.exe"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(root, "go", "bin")
	if launcherDir(bin) != cmd || launcherDir(cmd) != cmd || launcherDir(other) != other {
		t.Fatal(launcherDir(bin))
	}
}
