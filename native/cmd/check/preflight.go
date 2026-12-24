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
	jar := os.Getenv("TLA_JAR")
	require("TLA_JAR", filepath.IsAbs(jar) && nonempty(jar))
	root := os.Getenv("CORPUS")
	for _, name := range []string{"files.json", "corpus.jsonl"} {
		require("CORPUS/"+name, filepath.IsAbs(root) && nonempty(filepath.Join(root, name)))
	}
	for _, name := range []string{"go.mod", "cmd/check/claims.smt2", "cmd/complexity/baseline.json", "../tools/experiments/Claims.cfg", "../tools/experiments/Claims.tla"} {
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
