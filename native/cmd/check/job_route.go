package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Run only a synthetic validator built in this temporary workspace. Nothing
// from a user's project configuration is evaluated.
func checkJobRoute(dir, tools, git string, put func(string, string), invoke func(string, bool, ...string) []byte) {
	const id = "case-00000000000000000000000000000002"
	const projectName = "validation project"
	put("cases/"+id+"/TASK.json", `{"id":"`+id+`","title":"job","created_at":"t","objective":"o","acceptance":"a","schema_version":1}`)
	prepareSyntheticCase(filepath.Join(dir, "cases"), id)
	project := filepath.Join(dir, projectName)
	helper := filepath.Join(dir, "test validator.exe")
	marker := filepath.Join(dir, "test receipt")
	token := filepath.Join(dir, "validation.token")
	run("", "", 0, "go", "build", "-trimpath", "-o", helper, "cmd/check/testdata/job_validator.go")
	config, err := json.Marshal(map[string]any{"case": id, "check": []string{helper, "two words", marker}})
	if err != nil {
		panic(err)
	}
	put(projectName+"/.ai-org.json", string(config))
	repo := func(args ...string) { invoke(git, true, append([]string{"-C", project}, args...)...) }
	repo("init", "-q")
	repo("add", ".ai-org.json")
	repo("-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "fixture")
	ai := filepath.Join(tools, "ai-org.exe")
	invoke(ai, true, "start", "--case", id, "--agent", "Codex synthetic", "--token-file", token)
	finish := []string{"dev", "finish", "--project", project, "--token-file", token, "--status-unchanged", "--case-status-unchanged"}
	invoke(ai, false, finish...)
	if string(read(marker)) != "child failed" {
		panic("validator did not report failure")
	}
	invoke(ai, true, "guard", "--case", id, "--token-file", token)
	invoke(ai, true, finish...)
	if _, e := os.Lstat(token); !os.IsNotExist(e) || string(read(marker)) != "child passed" {
		panic("validation cleanup")
	}
	// A missing token alone does not prove that another session can start.
	next := filepath.Join(dir, "next-validation.token")
	invoke(ai, true, "start", "--case", id, "--agent", "Codex next synthetic", "--token-file", next)
	invoke(ai, true, "guard", "--case", id, "--token-file", next)
	invoke(ai, true, "finish", "--case", id, "--token-file", next, "--status-unchanged")
	if _, err := os.Lstat(next); !os.IsNotExist(err) {
		panic("next owner cleanup")
	}
	// The CLI only searches this process's disposable LOCALAPPDATA.
	// Reject wildcard roots before client discovery can look outside the fixture.
	if !filepath.IsAbs(dir) || strings.ContainsAny(dir, "*?[") {
		panic("invalid probe root")
	}
	for _, rel := range []string{"OpenAI/Codex/bin/test/codex.exe", "Claude-Data/test/claude-code/test/test/claude.exe"} {
		dest := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
			panic(err)
		}
		if err := os.Link(helper, dest); err != nil {
			panic(err)
		}
	}
	raw := invoke(ai, true, "autopilot", "doctor")
	if string(raw) != `[{"client":"claude","installed":true},{"client":"codex","installed":true}]` {
		panic("isolated version diagnostics")
	}
	fmt.Println("Isolated version diagnostics passed with two local fixtures")
	checkReadRoutes(dir, ai, put, invoke)
	fmt.Println("Isolated validation job and child passed: failed check retained ownership, successful check released it")
}

// Only run through the caller's isolated environment. Real clients must never
// appear in this temporary LOCALAPPDATA tree.
func checkReadRoutes(dir, ai string, put func(string, string), invoke func(string, bool, ...string) []byte) {
	for _, tc := range []struct {
		mode          string
		claude, codex bool
	}{
		{"none", true, true},
		{"claude.exe", false, true},
		{"codex.exe", true, false},
		{"both", false, false},
		{"exit-claude.exe", false, true},
		{"exit-codex.exe", true, false},
		{"exit", false, false},
	} {
		mode := tc.mode
		put("reply-mode", mode)
		raw := invoke(ai, mode == "none", "autopilot", "doctor", "--live")
		want := fmt.Sprintf(`[{"client":"claude","installed":true,"read":%t},{"client":"codex","installed":true,"read":%t}]`, tc.claude, tc.codex)
		if string(raw) != want {
			panic("unexpected synthetic read report: " + mode)
		}
		for _, client := range []string{"claude.exe", "codex.exe"} {
			if string(read(filepath.Join(dir, "receipt-"+mode+"-"+client+".txt"))) != "sent" {
				panic("missing diagnostic receipt")
			}
		}
		left, err := filepath.Glob(filepath.Join(dir, "ai-org-probe-*"))
		if err != nil || len(left) != 0 {
			panic("probe cleanup")
		}
	}
	fmt.Println("Isolated CLI read diagnostics passed: 7 scenarios, 14 fixture receipts")
}
