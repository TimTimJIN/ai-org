package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Limit executable discovery for this test process and its children only.
// This is not a sandbox against absolute paths or an inventory of installed software.
func standalone() {
	tools := []string{"go.exe", "git.exe", "java.exe", "z3.exe"}
	var dirs []string
	for _, tool := range tools {
		path, err := exec.LookPath(tool)
		if err != nil || !filepath.IsAbs(path) {
			panic("missing " + tool)
		}
		dirs = append(dirs, filepath.Dir(path))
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
	for _, name := range []string{"python", "python3", "pythonw", "py", "pyw", "pypy", "pypy3"} {
		if _, err := exec.LookPath(name); !errors.Is(err, exec.ErrNotFound) {
			panic("unexpected Python launcher: " + name)
		}
	}
	fmt.Println("Standalone PATH checked; Python launchers unavailable")
}
