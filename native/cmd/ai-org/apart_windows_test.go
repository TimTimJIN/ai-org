package main

import (
	"context"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

const apartEnv = "AI_ORG_TEST_APART"

// Few at a time: the child processes have time limits.
var apartSlots = make(chan struct{}, 4)

// together lets the parts of a test that all use apart run beside other tests.
func together(t *testing.T) {
	if os.Getenv(apartEnv) == "" {
		t.Parallel()
	}
}

// apart runs the calling test in a process of its own, beside others, because
// it changes environment variables. It is true in the process that has only
// started the other one and seen that very test pass there; a skip or a missing
// test is a failure.
func apart(t *testing.T) bool {
	t.Helper()
	if os.Getenv(apartEnv) != "" {
		return false
	}
	t.Parallel()
	apartSlots <- struct{}{}
	defer func() { <-apartSlots }()
	names := strings.Split(t.Name(), "/")
	for i, name := range names {
		names[i] = "^" + regexp.QuoteMeta(name) + "$"
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run="+strings.Join(names, "/"), "-test.v", "-test.count=1", "-test.timeout=2m")
	cmd.Env = append(os.Environ(), apartEnv+"=1")
	out, err := cmd.CombinedOutput()
	if err != nil || strings.Count(string(out), "--- PASS: "+t.Name()+" (") != 1 {
		t.Fatalf("%v\n%s", err, out)
	}
	return true
}
