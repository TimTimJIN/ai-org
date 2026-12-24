package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Only this fixture additionally exposes the installed Git executable directory.
// The child has a disposable home, data root, project and no model executable.
func reserveQueue(dir, tools, id string, put func(string, string)) (string, string) {
	git, err := exec.LookPath("git.exe")
	if err != nil || !filepath.IsAbs(git) {
		panic("Git required for queue reservation")
	}
	gitDir := filepath.Dir(git)
	for _, name := range []string{"python.exe", "python3.exe", "py.exe", "pythonw.exe"} {
		if _, e := os.Lstat(filepath.Join(gitDir, name)); !os.IsNotExist(e) {
			panic("Git path contains Python or cannot be checked")
		}
	}
	project := filepath.Join(dir, "sample project")
	put("sample project/.ai-org.json", `{"case":"`+id+`"}`)
	run := func(program string, ok bool, args ...string) []byte {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, program, args...)
		cmd.Dir = dir
		if filepath.Base(program) == "phase-report.exe" {
			cmd.Dir = project
		}
		cmd.Env = []string{"WINDIR=" + os.Getenv("SYSTEMROOT"), "SYSTEMROOT=" + os.Getenv("SYSTEMROOT"), "TEMP=" + dir, "TMP=" + dir, "USERPROFILE=" + dir, "HOME=" + dir, "LOCALAPPDATA=" + dir, "PATHEXT=.EXE", "PATH=" + tools + string(os.PathListSeparator) + gitDir, "AI_ORG_DATA=" + dir, "GIT_CONFIG_NOSYSTEM=1"}
		raw, e := cmd.Output()
		diagnostic := filepath.Base(program) == "ai-org.exe" && len(args) == 3 && args[0] == "autopilot" && args[1] == "doctor" && args[2] == "--live"
		if ctx.Err() != nil || cmd.ProcessState == nil || (e == nil) != ok || (!ok && (cmd.ProcessState.ExitCode() != 1 || (!diagnostic && len(raw) != 0))) {
			panic(fmt.Sprintf("isolated %s %s failed: %v", filepath.Base(program), args[0], e))
		}
		if !ok && filepath.Base(program) == "phase-report.exe" {
			return bytes.TrimSpace(e.(*exec.ExitError).Stderr)
		}
		return bytes.TrimSpace(raw)
	}
	checkJobRoute(dir, tools, git, put, run)
	repo := func(args ...string) { run(git, true, append([]string{"-C", project}, args...)...) }
	repo("init", "-q")
	repo("add", ".ai-org.json")
	repo("-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "fixture")
	checkReportRoutes(dir, tools, id, put, repo, run)
	projectJSON, _ := json.Marshal(project)
	task := `{"case":"` + id + `","project":` + string(projectJSON) + `,"steps":[{"id":"one","task":"sample"}]}`
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(task)))
	put("autopilot/limits.json", `{"windows":[{"start":"00:00","end":"12:00","mode":"unattended"},{"start":"12:00","end":"00:00","mode":"unattended"}]}`)
	base := "autopilot/queue-" + id
	put(base+".json", task)
	initial := `{"digest":"` + digest + `","next":0,"pending":""}`
	put(base+".state.json", initial)
	ai := filepath.Join(tools, "ai-org.exe")
	plan := string(run(ai, true, "autopilot", "queue-plan", id))
	if !strings.Contains(plan, `"state":"ready"`) {
		panic("queue unavailable: " + plan)
	}
	day := time.Now().Format("2006-01-02")
	put("autopilot/LOCK", fmt.Sprintf(`{"case":"%s","run_id":"worker","pid":%d,"day":"%s","at":"%sT00:00:00"}`, id, os.Getpid(), day, day))
	if string(run(ai, true, "autopilot", "queue-plan", id, "worker")) != plan {
		panic("selection changed")
	}
	reserve := func(ok bool) string { return string(run(ai, ok, "autopilot", "queue-pending", id, "worker", plan)) }
	state := func() string { return strings.TrimSpace(string(read(filepath.Join(dir, base+".state.json")))) }
	put("sample project/untracked", "dirty")
	reserve(false)
	if state() != initial {
		panic("dirty reservation")
	}
	if err := os.Remove(filepath.Join(project, "untracked")); err != nil {
		panic(err)
	}
	put("cases/"+id+"/relay/STOP", "")
	reserve(false)
	if state() != initial {
		panic("stopped reservation")
	}
	if err := os.Remove(filepath.Join(dir, "cases", id, "relay", "STOP")); err != nil {
		panic(err)
	}
	repo("-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "new head")
	reserve(false)
	if state() != initial {
		panic("stale preview")
	}
	plan = string(run(ai, true, "autopilot", "queue-plan", id, "worker"))
	saved := reserve(true)
	if !strings.Contains(saved, `"next":0,"pending":"worker"`) || saved != state() {
		panic("reservation missing")
	}
	reserve(false)
	verify := func(ok bool) string { return string(run(ai, ok, "autopilot", "queue-verify", id, "worker", plan)) }
	if verify(true) != saved {
		panic("verification mismatch")
	}
	put("sample project/late", "changed after reservation")
	verify(false)
	if err := os.Remove(filepath.Join(project, "late")); err != nil {
		panic(err)
	}
	if saved != state() {
		panic("duplicated reservation")
	}
	begin := func(ok bool) string { return string(run(ai, ok, "autopilot", "queue-begin", id, "worker", plan)) }
	if begin(true) != saved {
		panic("missing start")
	}
	begin(false)
	verify(false)
	fmt.Println("Isolated Git queue checks passed 13")
	return digest, day
}
