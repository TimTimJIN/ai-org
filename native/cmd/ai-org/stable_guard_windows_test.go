package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"

	"testing"
)

// Exercise only the registered, temporary repository created by TestDevLifecycle.
func testStableGitGuards(t *testing.T, exe, guardSource string) {
	project, e := os.Getwd()
	check(t, e)
	data := os.Getenv("AI_ORG_DATA")
	base := filepath.Join(t.TempDir(), "隔離 tree")
	current := filepath.Join(base, "current")
	hooks := filepath.Join(current, "githooks")
	chain := filepath.Join(base, "chain")
	home := filepath.Join(base, "v1.0.0-rc.1")
	scripts := filepath.Join(home, "extensions", "dev", "githooks")
	for _, dir := range []string{hooks, chain, scripts, filepath.Join(home, "native")} {
		check(t, os.MkdirAll(dir, 0700))
	}
	write := func(t *testing.T, path string, b []byte) { t.Helper(); check(t, os.WriteFile(path, b, 0700)) }
	read := func(t *testing.T, path string) []byte { t.Helper(); b, e := os.ReadFile(path); check(t, e); return b }
	location, e := json.Marshal(map[string]string{"project": project, "data": data})
	check(t, e)
	write(t, filepath.Join(current, "location.json"), location)
	ptr := filepath.Join(data, "ai-org-home.txt")
	if _, err := os.Lstat(ptr); !os.IsNotExist(err) {
		t.Fatal("unexpected pointer")
	}
	write(t, ptr, []byte(home))
	defer os.Remove(ptr)
	write(t, filepath.Join(home, "native", "ai-org.exe"), read(t, exe))
	write(t, filepath.Join(scripts, "_chain.sh"), read(t, filepath.Join(guardSource, "../../../extensions/dev/githooks/_chain.sh")))
	build := exec.Command("go", "build", "-trimpath", "-o", filepath.Join(current, "dev.exe"), "../forward")
	build.Dir = guardSource
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	wrapper := read(t, filepath.Join(guardSource, "../forward/guard.sh"))
	token := os.Getenv("AI_ORG_TOKEN_FILE")
	if token == "" {
		t.Fatal("expected fixture claim")
	}
	input := filepath.Join(base, "input")
	write(t, input, []byte("synthetic input\n"))
	runHook := func(t *testing.T, name, claim string, allowed, called bool) {
		t.Helper()
		result := filepath.Join(base, "seen-"+name)
		c := exec.Command("git", "-c", "core.hooksPath="+hooks, "-c", "ai-org.chainHooksPath="+chain, "hook", "run", "--to-stdin="+input, name, "--", "first argument", "last")
		c.Env = append(os.Environ(), "AI_ORG_TOKEN_FILE="+claim, "SYNTH_MARK="+filepath.ToSlash(result))

		if output, err := c.CombinedOutput(); (err == nil) != allowed {
			t.Fatalf("hook %s allowed=%v error=%v output=%s", name, allowed, err, output)
		}
		raw, err := os.ReadFile(result)
		if !called {
			if !os.IsNotExist(err) {
				t.Fatal("chain reached on denial")
			}
			return
		}
		if err != nil || !bytes.Equal(bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n")), []byte("first argument|last|synthetic input\n")) {
			t.Fatal("chain arguments or stdin", name)
		}
		check(t, os.Remove(result))
	}
	script := []byte("#!/bin/sh\nread -r line\nprintf '%s|%s|%s\\n' \"$1\" \"$2\" \"$line\" >\"$SYNTH_MARK\"\n")
	for _, name := range []string{"pre-commit", "prepare-commit-msg", "pre-merge-commit", "pre-applypatch", "pre-push"} {
		write(t, filepath.Join(hooks, name), wrapper)
		write(t, filepath.Join(chain, name), script)
		runHook(t, name, "", false, false)
		runHook(t, name, token, true, true)
		write(t, filepath.Join(chain, name), append(script, []byte("exit 1\n")...))
		runHook(t, name, token, false, true)
	}
	// These hooks check no claim and use files of their own, so a few run at a time.
	slots := make(chan struct{}, 4)
	t.Run("Chained", func(t *testing.T) {
		for _, name := range []string{"applypatch-msg", "commit-msg", "post-applypatch", "post-checkout", "post-commit", "post-merge", "post-receive", "post-rewrite", "post-update", "pre-auto-gc", "pre-rebase", "pre-receive", "proc-receive", "push-to-checkout", "update"} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				slots <- struct{}{}
				defer func() { <-slots }()
				write(t, filepath.Join(hooks, name), wrapper)
				write(t, filepath.Join(scripts, name), read(t, filepath.Join(guardSource, "../../../extensions/dev/githooks", name)))
				write(t, filepath.Join(chain, name), script)
				runHook(t, name, "", true, true)
				write(t, filepath.Join(chain, name), append(script, []byte("exit 1\n")...))
				runHook(t, name, "", false, true)
			})
		}
	})

	write(t, ptr, []byte(filepath.Join(base, "v2.0.0")))
	runHook(t, "pre-push", token, false, false)
	runHook(t, "post-commit", token, false, false)
}
