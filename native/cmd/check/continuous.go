package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Each fault must fail for the intended property. A parser error, timeout or
// unrelated counterexample never counts as a successful negative test.
func continuousModels(jar string) {
	for _, tc := range []struct {
		fault, msg string
		code       int
	}{
		{"none", "No error has been found", 0},
		{"race", "Invariant Exclusive is violated", 12},
		{"stop", "Action property NoStart is violated", 13},
		{"replay", "Action property NoReplay is violated", 13},
		{"retry", "Action property NoSkip is violated", 13},
		{"approval", "Invariant Authorized is violated", 12},
		{"stall", "Temporal property Completion was violated", 13},
		{"stuck", "Temporal property Progress was violated", 13},
	} {
		continuousTrial(jar, tc.fault, tc.msg, tc.code)
	}
}

func continuousTrial(jar, fault, msg string, code int) {
	dir, e := os.MkdirTemp("", "continuous-model")
	if e != nil {
		panic(e)
	}
	defer os.RemoveAll(dir)
	for _, name := range []string{"Continuous.cfg", "Continuous.tla"} {
		data := read(filepath.Join("..", "tools", "experiments", name))
		if name == "Continuous.cfg" {
			data = []byte(strings.Replace(string(data), `"none"`, fmt.Sprintf("%q", fault), 1))
		}
		if e = os.WriteFile(filepath.Join(dir, name), data, 0600); e != nil {
			panic(e)
		}
	}
	out := run(dir, "", code, "java", "-cp", jar, "tlc2.TLC", "-workers", "1", "Continuous")
	if !strings.Contains(out, msg) || code == 0 && !strings.Contains(out, ", 36 distinct states found,") {
		panic(out)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "distinct states found") && !strings.HasPrefix(line, "Progress") {
			fmt.Println("Continuous", fault, msg, line)
		}
	}
}
