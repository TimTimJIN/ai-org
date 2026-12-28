package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func pythonLaunchers() []string {
	return []string{"python", "python3", "pythonw", "py", "pyw", "pypy", "pypy3"}
}

// Route children receive PATHEXT=.EXE. Reject ambiguous PATH entries
// and check every exposed directory before starting a fixture.
func cleanRouteDir(dir string) bool {
	if !filepath.IsAbs(dir) || strings.ContainsAny(dir, ";\"") {
		return false
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return false
	}
	for _, name := range pythonLaunchers() {
		if _, e := os.Lstat(filepath.Join(dir, name+".exe")); !os.IsNotExist(e) {
			return false
		}
	}
	return true
}

// launcherDir prefers the launcher of Git for Windows, which finds sh by itself.
// A Git Bash caller finds mingw64\bin first, where git cannot start any hook.
func launcherDir(dir string) string {
	if strings.EqualFold(filepath.Base(dir), "bin") && strings.EqualFold(filepath.Base(filepath.Dir(dir)), "mingw64") {
		cmd := filepath.Join(filepath.Dir(filepath.Dir(dir)), "cmd")
		if _, err := os.Stat(filepath.Join(cmd, "git.exe")); err == nil {
			return cmd
		}
	}
	return dir
}

// Limit executable discovery for this test process and its children only.
// This is not a sandbox against absolute paths or an inventory of installed software.
func standalone() {
	tools := standaloneTools()
	var dirs []string
	for _, tool := range tools {
		path, err := exec.LookPath(tool)
		if err != nil || !filepath.IsAbs(path) {
			panic("missing " + tool)
		}
		dirs = append(dirs, launcherDir(filepath.Dir(path)))
	}
	system := filepath.Join(os.Getenv("SystemRoot"), "System32")
	if !filepath.IsAbs(system) {
		panic("invalid Windows root")
	}
	dirs = append(dirs, system, filepath.Join(system, "WindowsPowerShell", "v1.0"))
	for _, key := range []string{"AI_ORG_MCP_PYTHON", "PYTHONHOME", "PYTHONPATH", "VIRTUAL_ENV", "CONDA_PREFIX"} {
		if err := os.Unsetenv(key); err != nil {
			panic(err)
		}
	}
	if err := os.Setenv("PATH", strings.Join(dirs, ";")); err != nil {
		panic(err)
	}
	for _, tool := range tools {
		if _, err := exec.LookPath(tool); err != nil {
			panic(err)
		}
	}
	for _, name := range pythonLaunchers() {
		if _, err := exec.LookPath(name); !errors.Is(err, exec.ErrNotFound) {
			panic("unexpected Python launcher: " + name)
		}
	}
	fmt.Println("Standalone PATH checked; Python launchers unavailable")
	checkEmbeddedCheckout()
	run("../turn", "", 0, "go", "vet", "./...")
	fmt.Print("Turn module: ", run("../turn", "", 0, "go", "test", "-count=1", "./..."))
	if err := legacyUnchanged("..", legacyPin); err != nil {
		panic(err)
	}
	fmt.Println("Old Python code unchanged since its tests passed")
}
