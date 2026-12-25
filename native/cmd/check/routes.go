package main

import (
	"bytes"
	"context"

	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// The build uses the development toolchain. Each launched program receives
// only the disposable data root and a PATH containing the compiled tools.
func isolatedRoutes() {
	if err := auditLaunches(routeTools); err != nil {
		panic(err)
	}
	dir, e := os.MkdirTemp("", "native-routes")
	if e != nil {
		panic(e)
	}
	defer os.RemoveAll(dir)
	path := func(name string) string { return filepath.Join(dir, name) }
	const id = "case-00000000000000000000000000000001"
	put := func(name, data string) {
		if err := os.MkdirAll(filepath.Dir(path(name)), 0700); err != nil {
			panic(err)
		}
		if err := os.WriteFile(path(name), []byte(data), 0600); err != nil {
			panic(err)
		}
	}
	put("cases/"+id+"/TASK.json", `{"id":"`+id+`","title":"sample","created_at":"t","objective":"o","acceptance":"a","schema_version":1}`)
	put("autopilot/schedule.json", `{"entries":[]}`)
	tools := offlineRoutes(dir)
	if !cleanRouteDir(tools) {
		panic("invalid isolated tools path")
	}
	bin := func(name string) string { return filepath.Join(tools, name+".exe") }
	calls := 0
	invoke := func(program, input string, args ...string) ([]byte, error) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, program, args...)
		cmd.Dir = dir
		cmd.Env = []string{"PATHEXT=.EXE", "WINDIR=" + os.Getenv("SYSTEMROOT"), "PATH=" + tools, "SYSTEMROOT=" + os.Getenv("SYSTEMROOT"), "TEMP=" + dir, "TMP=" + dir, "USERPROFILE=" + dir, "LOCALAPPDATA=" + dir, "AI_ORG_DATA=" + dir, "AI_ORG_TOKEN_DIR=" + path("tokens")}
		cmd.Stdin = strings.NewReader(input)
		return cmd.Output()
	}
	execute := func(program, input, want string, args ...string) {
		b, err := invoke(program, input, args...)
		if err != nil || !bytes.Contains(b, []byte(want)) {
			panic(fmt.Sprintf("isolated route %d (%s) failed: %v", calls+1, filepath.Base(program), err))
		}
		calls++
	}
	call := func(name, input, want string, args ...string) { execute(bin(name), input, want, args...) }
	put("ai-org-home.txt", filepath.Base(filepath.Dir(tools)))
	for _, name := range []string{"ai_org.exe", "workspace_hub.exe"} {
		if err := os.Link(bin("forward"), path(name)); err != nil {
			panic(err)
		}
	}
	execute(path("ai_org.exe"), "", `"phase":"active"`, "status", "--case", id, "--json")
	execute(path("workspace_hub.exe"), "", `"phase":"active"`, "work-state", "--case", id)
	token := path("session.token")
	call("ai-org", "", `"case_unavailable":false`, "autopilot", "status", id)
	digest, day := reserveQueue(dir, tools, id, put)
	common := `{"case":"` + id + `","day":"` + day + `","step":"one","run_id":"worker",`
	journal := "autopilot/runs/" + day + ".jsonl"
	start := read(path(journal))
	if !bytes.Equal(start, read(path("cases/"+id+"/autopilot.jsonl"))) || bytes.Count(start, []byte("\n")) != 1 || !bytes.Contains(start, []byte(`"event":"start"`)) {
		panic("invalid start")
	}
	finishRow := common + `"mode":"unattended","at":"` + day + `T00:01:00","event":"end","kind":"done","hold":false,"exit_code":0,"relay_run_id":"relay","minutes":1}`
	call("ai-org", finishRow, "true", "autopilot", "queue-end", id, "worker")
	if !bytes.Equal(read(path(journal)), append(start, []byte(finishRow+"\n")...)) || !bytes.Equal(read(path(journal)), read(path("cases/"+id+"/autopilot.jsonl"))) {
		panic("journal mismatch")
	}
	put("autopilot/results/worker.json", `{"kind":"done","outcome":"done","run_id":"relay"}`)
	call("ai-org", "", `"next":1,"pending":""`, "autopilot", "queue-confirm", id, "worker", "relay", "one", digest, "0", "0")
	saveArgs := []string{"autopilot", "queue-save", id, "worker", "relay", "one", digest, "0", "0"}
	mirror := "cases/" + id + "/autopilot.jsonl"
	state := path("autopilot/queue-" + id + ".state.json")
	pending := read(state)
	put(mirror, string(start))
	reject := exec.Command(bin("ai-org"), saveArgs...)
	reject.Dir = dir
	reject.Env = []string{"PATH=" + tools, "SYSTEMROOT=" + os.Getenv("SYSTEMROOT"), "AI_ORG_DATA=" + dir, "TEMP=" + dir, "TMP=" + dir, "USERPROFILE=" + dir}
	if err := reject.Run(); err == nil || reject.ProcessState == nil || reject.ProcessState.ExitCode() != 1 || !bytes.Equal(read(state), pending) {
		panic("cursor advanced without mirrored end")
	}
	fmt.Println("Missing case journal end blocked")
	put(mirror, string(read(path(journal))))
	call("ai-org", "", `"next":1,"pending":""`, saveArgs...)
	if !bytes.Contains(read(path("autopilot/queue-"+id+".state.json")), []byte(`"next":1,"pending":""`)) {
		panic("position not saved")
	}
	if err := os.Remove(path("autopilot/LOCK")); err != nil {
		panic(err)
	}
	prepareSyntheticCase(path("cases"), id)
	call("ai-org", "", `"case_unavailable":true`, "autopilot", "status", id)
	call("ai-org", "", "", "start", "--case", id, "--agent", "Codex synthetic", "--token-file", token)
	call("ai-org", "", "", "guard", "--case", id, "--token-file", token)
	call("ai-org", "", `"case_unavailable":true`, "autopilot", "status", id)
	call("ai-org", "", "", "finish", "--case", id, "--token-file", token, "--status-unchanged")
	if _, err := os.Lstat(token); !os.IsNotExist(err) {
		panic("token cleanup")
	}
	call("ai-org", "", `"needs_direction_confirmation":true`, "status", "--case", id, "--json")
	call("ai-org", "", `"action":"none"`, "autopilot", "tick", "--dry-run")
	put("autopilot/continuous-"+id+".lock", "")
	call("ai-org", "", `"continuous_lock":true`, "autopilot", "status", id)
	call("ai-org", "", `"state":"locked"`, "autopilot", "queue-plan", id)
	if err := os.Remove(path("autopilot/continuous-" + id + ".lock")); err != nil {
		panic(err)
	}
	const thread = "00000000-0000-0000-0000-000000000001"
	put("cfg", "status = \"ACTIVE\"\ntarget_thread_id = \""+thread+"\"")
	put("state.watch", "healthy")
	watch := func(mode, want string) {
		call("codex-watch", "", want, mode, dir, path("state"), path("cfg"), id, thread)
	}
	watch("pulse", "")
	watch("check", "healthy")
	calls += checkWatchRoutes(dir, bin("codex-watch"), id, thread, put, invoke)
	put("autopilot/STOP", "")
	watch("check", "stopped")
	call("ai-org", "", `"stopped":true`, "autopilot", "status", id)
	call("ai-org", "", `"why":"stop"`, "autopilot", "tick", "--dry-run")
	call("ai-org", "", `"status":"stopped"`, "autopilot", "queue-health", id)
	call("phase-next", `{"Revision":1,"Owner":"one","Items":[{"ID":"step","Block":"hold"}]}`, `"Action":"waiting"`, "one")
	call("runstats", `{"event":"start","case":"one","run_id":"one","at":"2026-01-01T00:00:00Z"}`, `"Open":1`)
	call("watch-report", time.Now().UTC().Format(time.RFC3339Nano)+" healthy", `"Samples":1`)
	payload, _ := json.Marshal(map[string]any{"Updates": []map[string]any{{"ID": "a", "Case": id, "Page": strings.Repeat("a", 32), "Revision": 1, "Note": "synthetic"}}})
	call("sync-plan", string(payload), `"Action":"refetch"`)
	rejectCLI := func(name, input string, code int, args ...string) {
		raw, e := invoke(bin(name), input, args...)
		exit, ok := e.(*exec.ExitError)
		if !ok || exit.ExitCode() != code || len(raw) != 0 {
			panic(fmt.Sprintf("unexpected rejection at isolated route %d (%s)", calls+1, name))
		}
		calls++
	}
	auditRoutes(id, call, rejectCLI)
	put("sample.go", "package sample\nimport _ \"io\"\n")
	call("complexity", "", `"Imports":["io"]`)
	put("sample.go", "package sample;func f(x string){if len(x)>3{return}}")
	const tests = "package sample;func TestOne(t *testing.T){t.Log(1)};func TestTwo(t *testing.T){t.Log(1)}"
	put("sample_test.go", tests)
	call("complexity", "", `"AdvisoryOnly":true,"TestBodies":2,"Matches":[["sample_test.go#TestOne","sample_test.go#TestTwo"]]`, "-test-plan")
	call("complexity", "", `"Sizes":[2,3,4]`, "-test-plan")
	put("sample.go", "broken")
	rejectCLI("complexity", "", 2, "-test-plan")
	if string(read(path("sample_test.go"))) != tests {
		panic("test plan changed input")
	}
	fmt.Println("Isolated native checks passed", calls)
	hostTest := path("queue-host.test.exe")
	run("", "", 0, "go", "test", "-c", "-o", hostTest, "./extensions/autopilot")
	execute(hostTest, "", "--- PASS: TestNativeQueueHost ", "-test.v", "-test.run=^TestNativeQueueHost$")
	execute(hostTest, "", "--- PASS: TestDispatchBoundary ", "-test.v", "-test.run=^TestDispatchBoundary$")
	relayTest := path("queue-relay.test.exe")
	run("", "", 0, "go", "test", "-c", "-o", relayTest, "./cmd/ai-org")
	execute(relayTest, "", "--- PASS: TestQueueRelayStep/process-ok ", "-test.v", "-test.run=^TestQueueRelayStep$")
	fmt.Println("Isolated native queue host passed")
	// A separate PowerShell host tests the Windows task adapter with mock tasks
	// and notifications. No Python executable is present on its isolated PATH.
	script, err := filepath.Abs("../extensions/autopilot/test-queue-service.ps1")
	if err != nil {
		panic(err)
	}
	host := filepath.Join(os.Getenv("SYSTEMROOT"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	execute(host, "", "PASS check / timeout / acknowledge / consecutive gaps / STOP", "-NoProfile", "-NonInteractive", "-File", script, "-Executable", bin("ai-org"))
	fmt.Println("Isolated PowerShell adapter passed")
}
