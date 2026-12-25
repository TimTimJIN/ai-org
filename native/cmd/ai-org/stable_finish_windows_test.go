package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Reuse only the registered temporary checkout. No installed release or
// real promotion program is used, even on the successful finish path.
func testStableFinish(t *testing.T, exe, source, id, token string) {
	project, err := os.Getwd()
	check(t, err)
	base := filepath.Join(t.TempDir(), "一時 install")
	root, home := filepath.Join(base, "current"), filepath.Join(base, "v1.0.0-rc.1")
	for _, dir := range []string{root, filepath.Join(home, "native")} {
		check(t, os.MkdirAll(dir, 0700))
	}
	data := os.Getenv("AI_ORG_DATA")
	ptr := filepath.Join(data, "ai-org-home.txt")
	if _, err := os.Lstat(ptr); !os.IsNotExist(err) {
		t.Fatal("unexpected pointer")
	}
	check(t, os.WriteFile(ptr, []byte(home), 0600))
	defer os.Remove(ptr)
	loc, err := json.Marshal(map[string]string{"project": project, "data": data})
	check(t, err)
	check(t, os.WriteFile(filepath.Join(root, "location.json"), loc, 0600))
	raw, err := os.ReadFile(exe)
	check(t, err)
	check(t, os.WriteFile(filepath.Join(home, "native", "ai-org.exe"), raw, 0700))
	wrapper := filepath.Join(root, "dev.exe")
	build := exec.Command("go", "build", "-trimpath", "-o", wrapper, "../forward")
	build.Dir = source
	check(t, build.Run())
	command(t, "start", id, "--agent", "Codex", "--token-file", token)
	args := []string{"finish", "--token-file", token, "--project", project}
	call := func(name string, success bool, extra ...string) {
		t.Helper()
		out, e := exec.Command(wrapper, append(args, extra...)...).CombinedOutput()
		if (e == nil) != success || bytes.Contains(out, []byte("release pending")) != success {
			t.Fatalf("%s unexpected finish result", name)
		}
		if !success {
			command(t, "guard", id)
		}
	}
	check(t, os.WriteFile(filepath.Join(root, "ready.json"), []byte("{}"), 0600))
	call("missing case update", false)
	check(t, os.WriteFile(filepath.Join(data, "cases", id, "STATUS.md"), []byte("更新: "+time.Now().Format("2006-01-02")), 0600))
	call("repeated project", false, "--project", project)
	call("repeated token", false, "--token-file", token)
	call("skip", false, "--skip-check")
	call("dirty override", false, "--allow-dirty")
	call("status override", false, "--case-status-unchanged")
	check(t, os.WriteFile("untracked", nil, 0600))
	call("dirty", false)
	check(t, os.Remove("untracked"))
	call("release without promoter", true)
	if _, err := os.Lstat(token); !os.IsNotExist(err) {
		t.Fatal("claim file remains")
	}
	if err := exec.Command(wrapper, args...).Run(); err == nil {
		t.Fatal("replayed finish")
	}

	// Another registered repository finishes too, but deploys nothing.
	loc, err = json.Marshal(map[string]string{"project": base, "data": data})
	check(t, err)
	check(t, os.WriteFile(filepath.Join(root, "location.json"), loc, 0600))
	command(t, "start", id, "--agent", "Codex", "--token-file", token)
	call("missing project", false, "--project", filepath.Join(project, "none"))
	out, err := exec.Command(wrapper, args...).CombinedOutput()
	if err != nil || bytes.Contains(out, []byte("release pending")) {
		t.Fatal(err, string(out))
	}
	if _, err := os.Lstat(token); !os.IsNotExist(err) {
		t.Fatal("claim file remains")
	}
}
