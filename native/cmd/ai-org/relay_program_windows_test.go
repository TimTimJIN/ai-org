package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// The test binary also stands in for the commands of both AIs and, since the
// relay names its own program to them, for ai-org itself. No model is called.
func TestMain(m *testing.M) {
	if dir := os.Getenv("AI_ORG_TEST_AI"); dir != "" && len(os.Args) > 1 {
		switch os.Args[1] {
		case "-p", "exec":
			if err := fakeAI(dir, os.Args[1:]); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(3)
			}
			os.Exit(0)
		case "start", "finish", "status", "dev", "relay":
			if err := run(os.Args[1:], os.Stdout); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			os.Exit(0)
		}
	}
	os.Exit(m.Run())
}

// fakeAI follows the numbered commands of a request in the shell of its side.
func fakeAI(dir string, args []string) error {
	b, err := io.ReadAll(os.Stdin)
	if err != nil {
		return err
	}
	prompt := string(b)
	id := regexp.MustCompile(`relay-id: (\S+)`).FindStringSubmatch(prompt)[1]
	claude := args[0] == "-p"
	marker := "APPROVED"
	if strings.Contains(prompt, "この案件の実装担当です") {
		marker = "READY_FOR_REVIEW"
	}
	if held, _ := os.ReadFile(filepath.Join(dir, "blocked")); len(held) != 0 && strings.Contains(prompt, string(held)) {
		marker = "BLOCKED"
	}
	_, err = os.Stat(filepath.Join(dir, "undo")) // The review objects, and the fix takes the change back.
	undo := err == nil
	if undo && marker == "APPROVED" {
		marker = "CHANGES_REQUESTED"
	}
	shell := func(line string) error {
		cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", line+"; exit $LASTEXITCODE")
		if claude {
			git, err := exec.Command("git", "--exec-path").Output()
			if err != nil {
				return err
			}
			cmd = exec.Command(filepath.Join(strings.TrimSpace(string(git)), "..", "..", "..", "bin", "bash.exe"), "-c", line)
		}
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("%s: %w: %s", line, err, out)
		}
		return nil
	}
	for _, line := range regexp.MustCompile("`([^`]* (?:status --case|start --case|finish --)[^`]*)`").FindAllStringSubmatch(prompt, -1) {
		command := line[1]
		if strings.Contains(command, "dev finish") {
			command = strings.Replace(command, " --token-file", " --case-status-unchanged --token-file", 1)
		}
		if err = shell(command); err != nil {
			return err
		}
		if claude && strings.Contains(command, " start --") {
			if err = askGuard(prompt, args); err != nil {
				return err
			}
		}
	}
	if !claude && marker == "READY_FOR_REVIEW" { // The relay holds the claim and commits.
		if regexp.MustCompile("`[^`]* (start|finish) --").MatchString(prompt) || strings.Contains(prompt, ".token") {
			return errors.New("Codex was told to claim")
		}
		project := regexp.MustCompile(`作業フォルダー: (.+)`).FindStringSubmatch(prompt)[1]
		if err = os.WriteFile(filepath.Join(strings.TrimSpace(project), "made.txt"), []byte(id), 0600); err != nil {
			return err
		}
	}
	if undo && marker == "READY_FOR_REVIEW" {
		project := strings.TrimSpace(regexp.MustCompile(`作業フォルダー: (.+)`).FindStringSubmatch(prompt)[1])
		if out, err := exec.Command("git", "-C", project, "revert", "--no-edit", "HEAD").CombinedOutput(); err != nil {
			return fmt.Errorf("%w: %s", err, out)
		}
	}
	if err = os.WriteFile(filepath.Join(dir, id+".prompt"), []byte(prompt), 0600); err != nil {
		return err
	}
	reply := "終えた\nRELAY: " + marker + " " + id
	if claude {
		return json.NewEncoder(os.Stdout).Encode(map[string]any{"result": reply, "session_id": "s1"})
	}
	return os.WriteFile(args[slices.Index(args, "-o")+1], []byte(reply), 0600)
}

// askGuard asks the edit guard as Claude Code does before it writes a file.
func askGuard(prompt string, args []string) error {
	at := slices.Index(args, "--session-id")
	if at < 0 {
		at = slices.Index(args, "--resume")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	status := filepath.Join(strings.TrimSpace(regexp.MustCompile(`案件フォルダー: (.+)`).FindStringSubmatch(prompt)[1]), "STATUS.md")
	for session, allowed := range map[string]bool{args[at+1]: true, "another-session": false} {
		b, err := json.Marshal(map[string]any{"session_id": session, "tool_input": map[string]string{"file_path": status}})
		if err != nil {
			return err
		}
		cmd := exec.Command(exe, "dev", "claude-guard")
		cmd.Stdin = strings.NewReader(string(b))
		if out, err := cmd.CombinedOutput(); (err == nil) != allowed {
			return fmt.Errorf("the edit guard answered %v for %s: %s", err, session, out)
		}
	}
	return nil
}

// TestRelayChild is the relay program of TestRelayProgram.
func TestRelayChild(t *testing.T) {
	if os.Getenv("AI_ORG_TEST_AI") == "" {
		t.Skip("child process only")
	}
	args := os.Args[slices.Index(os.Args, "run"):]
	if err := relayProgram(context.Background(), args, os.Stdout); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func projectOf(t *testing.T, folder string) string {
	t.Helper()
	var plan struct{ Entries []struct{ Project string } }
	b, err := os.ReadFile(filepath.Join(folder, "schedule.json"))
	check(t, err)
	check(t, json.Unmarshal(b, &plan))
	return plan.Entries[0].Project
}

// relayFixture lets both agents finish in the project of the schedule.
func relayFixture(t *testing.T, id, cases, folder string) (dir, roles, exe string) {
	t.Helper()
	project := projectOf(t, folder)
	putFile(t, filepath.Join(project, ".ai-org.json"), `{"case":"`+id+`","status_files":[],"check":["git","rev-parse","--verify","HEAD"]}`)
	if out, err := exec.Command("git", "-C", project, "-c", "user.name=test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "-c", "core.hooksPath="+filepath.Join(project, "no-hooks"), "commit", "-qam", "y").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	roles = filepath.Join(cases, id, "ROLES.json")
	putFile(t, roles, `{"case_id":"`+id+`","plan":"claude-implements","implementer":"Claude Code","reviewer":"Codex","alternate":true,"schema_version":1}`)
	exe, err := os.Executable()
	check(t, err)
	dir = t.TempDir()
	temp := t.TempDir()
	settings := filepath.Join(t.TempDir(), "gitconfig") // Not the hooks of this machine.
	putFile(t, settings, "[user]\n\tname = test\n\temail = test@example.invalid\n")
	for name, v := range map[string]string{"GIT_CONFIG_GLOBAL": settings, "TMP": temp, "AI_ORG_TEST_AI": dir, "AI_ORG_RELAY_CLAUDE": exe, "AI_ORG_RELAY_CODEX": exe, "AI_ORG_CONFIG": "", "TEMP": temp} {
		t.Setenv(name, v)
	}
	return
}

// One whole unattended turn: reserve, start the relay, let both agents claim,
// finish and review with the real commands, swap the two and tidy up.
func TestRelayProgram(t *testing.T) {
	if apart(t) {
		return
	}
	id, _, cases, folder := scheduledFixture(t)
	dir, roles, exe := relayFixture(t, id, cases, folder)
	r, err := os.OpenRoot(folder)
	check(t, err)
	defer r.Close()
	for i, implementer := range []string{"Codex", "Claude Code"} { // After each turn.
		d, err := turn(t.Context(), r, cases, func(string, string, int) bool { return true }, relaySink(r, cases, []string{exe, "-test.run=^TestRelayChild$"}))
		logs, _ := filepath.Glob(filepath.Join(cases, id, "relay", "*", "events.jsonl"))
		if err != nil || d.Action != "ran" || d.Why != "done" || len(logs) != i+1 {
			days, _ := filepath.Glob(filepath.Join(folder, "runs", "*"))
			last := ""
			for _, name := range append(days, logs...) {
				b, _ := os.ReadFile(name)
				last += string(b)
			}
			t.Fatal(d, err, last)
		}
		raw, err := os.ReadFile(roles)
		check(t, err)
		if !strings.Contains(string(raw), `"implementer": "`+implementer+`"`) && !strings.Contains(string(raw), `"implementer":"`+implementer+`"`) {
			t.Fatal("not swapped", string(raw))
		}
		for _, name := range []string{filepath.Join(cases, id, "relay", "RUNNING"), filepath.Join(cases, id, "relay", "STOP"), filepath.Join(cases, id, ".editing", "owner.json"), filepath.Join(folder, "LOCK"), filepath.Join(folder, "holds", id+".json")} {
			if _, err := os.Stat(name); err == nil {
				t.Fatal("left", name)
			}
		}
		if i == 1 {
			project := projectOf(t, folder)
			state, err := exec.Command("git", "-C", project, "status", "--porcelain").Output()
			check(t, err)
			last, err := exec.Command("git", "-C", project, "log", "-1", "--format=%s", "--", "made.txt").Output()
			check(t, err)
			if len(state) != 0 || !strings.HasPrefix(string(last), "Apply Codex changes from relay ") {
				t.Fatal("not committed", string(state), string(last))
			}
		}
		prompts, _ := filepath.Glob(filepath.Join(dir, "*.prompt"))
		if len(prompts) != 2*(i+1) {
			t.Fatal(prompts)
		}
	}
	tokens, _ := filepath.Glob(filepath.Join(os.Getenv("TEMP"), "ai-org", "*"))
	if more, _ := filepath.Glob(filepath.Join(os.Getenv("TEMP"), "claude", "ai-org-relay", "*")); len(tokens)+len(more) != 0 {
		t.Fatal("tokens left", tokens, more)
	}
}

// The command itself looks at the project again before the second review.
func TestRelayProgramStopsWhenTheFixUndoesTheChange(t *testing.T) {
	if apart(t) {
		return
	}
	id, _, cases, folder := scheduledFixture(t)
	dir, _, _ := relayFixture(t, id, cases, folder)
	putFile(t, filepath.Join(dir, "undo"), "")
	report := filepath.Join(t.TempDir(), "report.md")
	putFile(t, report, "実装した")
	var out bytes.Buffer
	err := relayProgram(t.Context(), []string{"run", "--case", id, "--project", projectOf(t, folder), "--review-from", "HEAD~1", "--report-file", report, "--keep-roles"}, &out)
	prompts, _ := filepath.Glob(filepath.Join(dir, "*.prompt"))
	if err == nil || !strings.Contains(err.Error(), "変更がありません") || len(prompts) != 2 {
		t.Fatal(err, len(prompts), out.String())
	}
}

func TestRelayProgramArguments(t *testing.T) {
	id, _ := setup(t)
	project, result := t.TempDir(), filepath.Join(t.TempDir(), "result.json")
	t.Setenv("LOCALAPPDATA", t.TempDir()) // No AI is installed here.
	t.Setenv("AI_ORG_RELAY_CLAUDE", "")
	t.Setenv("AI_ORG_RELAY_CODEX", "")
	base := []string{"run", "--case", id, "--project", project, "--result-file", result}
	repo, report, empty := t.TempDir(), filepath.Join(project, "report.md"), filepath.Join(project, "empty.md")
	putFile(t, report, "\ufeff実装した\n")
	putFile(t, empty, "\ufeff\n")
	git := func(args ...string) string {
		out, err := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + filepath.Join(repo, "none")}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	for i, text := range []string{"x", "xa", "x", "xa"} { // The third undoes the second.
		putFile(t, filepath.Join(repo, "file"), text)
		git("add", "file")
		git("commit", "-q", "-m", "change")
		if i == 0 {
			git("branch", "side")
		}
	}
	git("checkout", "-q", "side")
	git("commit", "-q", "--allow-empty", "-m", "other")
	git("checkout", "-q", "-")
	for _, x := range []struct {
		args []string
		text string
	}{
		{[]string{"--next"}, "実行ファイルが見つかりません"},
		{[]string{"--task=--next"}, "実行ファイルが見つかりません"},
		{nil, "引数が不正"},
		{[]string{"--next", "--task=x"}, "引数が不正"},
		{[]string{"--next", "--mode", "app"}, "引数が不正"},
		{[]string{"--next", "--turn-minutes", "0"}, "引数が不正"},
		{[]string{"--review-from", "HEAD~1"}, "--report-file と一緒"},
		{[]string{"--next", "--report-file", report}, "--report-file と一緒"},
		{[]string{"--review-from", "HEAD~1", "--report-file", report, "--rounds", "2"}, "1ラウンド"},
		{[]string{"--review-from", "HEAD~1", "--report-file", report, "--next"}, "引数が不正"},
		{[]string{"--review-from", "HEAD~1", "--report-file", empty}, "報告が空"},
		{[]string{"--review-from", "HEAD~1", "--report-file", report}, "作業フォルダーにありません"},
		{[]string{"--review-from", "HEAD~1", "--report-file", report, "--keep-roles", "--project", repo}, "実行ファイルが見つかりません"},
		{[]string{"--review-from", "", "--report-file", report, "--project", repo}, "作業フォルダーにありません"},
		{[]string{"--review-from", "HEAD", "--report-file", report, "--project", repo}, "変更がありません"},
		{[]string{"--review-from", "HEAD~2", "--report-file", report, "--project", repo}, "変更がありません"},
		{[]string{"--review-from", "side", "--report-file", report, "--project", repo}, "HEAD より前"},
		{[]string{"--next", "--project", filepath.Join(project, "none")}, "作業フォルダーがありません"},
	} {
		os.Remove(result)
		var out bytes.Buffer
		err := relayProgram(t.Context(), append(slices.Clone(base), x.args...), &out)
		var r struct {
			Outcome, Kind, Reason string
			Run                   *string `json:"run_id"`
		}
		b, _ := os.ReadFile(result)
		if err == nil || !strings.Contains(err.Error(), x.text) || json.Unmarshal(b, &r) != nil || r.Outcome != "stopped" || r.Kind != "error" || r.Run != nil || r.Reason != err.Error() {
			t.Error(x.args, err, string(b))
		}
	}
	from := func() error {
		return relayProgram(t.Context(), append(slices.Clone(base), "--review-from", "HEAD~1", "--report-file", report, "--project", repo), io.Discard)
	}
	git("commit", "-q", "--allow-empty", "-m", "empty")
	if err := from(); err == nil || !strings.Contains(err.Error(), "変更がありません") {
		t.Error("empty commit", err)
	}
	git("reset", "-q", "--hard", "HEAD~1")
	tree := git("rev-parse", "HEAD~1^{tree}")
	if err := os.Remove(filepath.Join(repo, ".git", "objects", tree[:2], tree[2:])); err != nil {
		t.Fatal(err)
	}
	if err := from(); err == nil || !strings.Contains(err.Error(), "確かめられません") {
		t.Error("unreadable commit", err)
	}
	if relayProgram(t.Context(), []string{"stop"}, io.Discard) != errArguments {
		t.Error("unknown command")
	}
	// Only the scheduler may start it.
	if err := run([]string{"relay", "run", "--case", id, "--project", project, "--next"}, io.Discard); err == nil || strings.Contains(err.Error(), "実行ファイル") {
		t.Error("the relay has an entry", err)
	}
}

func TestShellCommand(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "空 白's $x")
	check(t, os.MkdirAll(dir, 0700))
	program := filepath.Join(dir, "w.exe")
	b, err := os.ReadFile(filepath.Join(os.Getenv("SYSTEMROOT"), "System32", "whoami.exe"))
	check(t, err)
	check(t, os.WriteFile(program, b, 0700))
	if got := shellCommand("Codex", `C:\a\ai-org.exe`); got != "C:/a/ai-org.exe" {
		t.Error(got)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-Command", shellCommand("Codex", program)).CombinedOutput(); err != nil || len(out) == 0 {
		t.Error("PowerShell", err, string(out))
	}
	git, err := exec.Command("git", "--exec-path").Output()
	check(t, err)
	bash := filepath.Join(strings.TrimSpace(string(git)), "..", "..", "..", "bin", "bash.exe")
	if out, err := exec.CommandContext(ctx, bash, "-c", shellCommand("Claude Code", program)).CombinedOutput(); err != nil || len(out) == 0 {
		t.Error("Bash", err, string(out))
	}
}

func TestRelayStop(t *testing.T) {
	id, _ := setup(t)
	path := filepath.Join(os.Getenv("AI_ORG_DATA"), "cases", id, "relay", "STOP")
	relay := func(args ...string) error { return run(append([]string{"relay"}, args...), io.Discard) }
	check(t, relay("clear-stop", "--case", id)) // Nothing to clear.
	check(t, relay("stop", "--case", id))
	first, err := os.ReadFile(path)
	check(t, err)
	check(t, relay("stop", "--case", id))
	if again, _ := os.ReadFile(path); len(first) == 0 || string(again) != string(first) {
		t.Fatal("replaced the reason of the first stop")
	}
	t.Setenv("AI_ORG_AUTOPILOT_RUN", "x")
	if relay("clear-stop", "--case", id) == nil || relay("clear-stop", "--case", "case-x") == nil || relay("stop") == nil {
		t.Fatal("accepted")
	}
	if _, err = os.Stat(path); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AI_ORG_AUTOPILOT_RUN", "")
	check(t, relay("clear-stop", "--case", id))
	if _, err = os.Stat(path); err == nil {
		t.Fatal("still stopped")
	}
}
