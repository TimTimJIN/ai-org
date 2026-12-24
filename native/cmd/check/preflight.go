package main

import (
	"encoding/json"
	"io"
	"os"

	"path/filepath"
	"runtime"
)

// Discovery only. Never execute a candidate or expose its location.
type inventory struct {
	Missing    []string
	Unverified []string
}

func nonempty(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Size() > 0
}
func preflight(out io.Writer, lookup func(string) (string, error)) int {
	r := inventory{Missing: []string{}, Unverified: []string{"tool execution", "fixture integrity", "test results", "live integrations"}}
	require := func(name string, ok bool) {
		if !ok {
			r.Missing = append(r.Missing, name)
		}
	}
	require("windows", runtime.GOOS == "windows")
	for _, name := range standaloneTools() {
		path, err := lookup(name)
		require(name, err == nil && filepath.IsAbs(path) && nonempty(path))
	}
	host := filepath.Join(os.Getenv("SYSTEMROOT"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	require("powershell.exe", filepath.IsAbs(host) && nonempty(host))
	driver, browser := os.Getenv("PHASE_TEST_DRIVER"), os.Getenv("PHASE_TEST_CHROME")
	if driver != "" || browser != "" {
		require("PHASE_TEST_DRIVER", filepath.IsAbs(driver) && nonempty(driver))
		require("PHASE_TEST_CHROME", filepath.IsAbs(browser) && nonempty(browser))
	}
	jar := os.Getenv("TLA_JAR")
	require("TLA_JAR", filepath.IsAbs(jar) && nonempty(jar))
	root := os.Getenv("CORPUS")
	for _, name := range []string{"files.json", "corpus.jsonl"} {
		require("CORPUS/"+name, filepath.IsAbs(root) && nonempty(filepath.Join(root, name)))
	}
	for _, name := range []string{
		"go.mod", "cmd/check/claims.smt2", "cmd/complexity/baseline.json",
		"../tools/experiments/Claims.cfg", "../tools/experiments/Claims.tla",
		"../tools/experiments/Continuous.cfg", "../tools/experiments/Continuous.tla",
		"internal/policy/contracts.json", "internal/policy/policy.go",
		"cmd/check/testdata/job_validator.go", "../extensions/autopilot/test-queue-service.ps1",
	} {
		require(name, nonempty(name))
	}
	if json.NewEncoder(out).Encode(r) != nil {
		return 2
	}
	if len(r.Missing) > 0 {
		return 1
	}
	return 0
}
func standaloneTools() []string { return []string{"go.exe", "git.exe", "java.exe", "z3.exe"} }
