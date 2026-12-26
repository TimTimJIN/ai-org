package relay

import (
	"ai-org/native/extensions/dev"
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

// The test binary stands in for both commands. No AI is ever started.
type fakeCall struct {
	Args, Env  []string
	Input, Dir string
}

func TestMain(m *testing.M) {
	if log := os.Getenv("FAKE_LOG"); log != "" {
		os.Exit(fakeCLI(log, os.Getenv("FAKE_SCENE"), os.Args[1:]))
	}
	os.Exit(m.Run())
}

func fakeCLI(log, scene string, args []string) int {
	if scene == "child" {
		time.Sleep(3 * time.Second)
		os.WriteFile(log+".survived", nil, 0600)
		return 0
	}
	input := ""
	if scene != "unread" {
		b, _ := io.ReadAll(os.Stdin)
		input = string(b)
	}
	dir, _ := os.Getwd()
	line, _ := json.Marshal(fakeCall{args, os.Environ(), input, dir})
	f, err := os.OpenFile(log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return 9
	}
	f.Write(append(line, '\n'))
	f.Close()
	if scene == "hang" || scene == "leftover" {
		child := exec.Command(os.Args[0])
		child.Env = append(os.Environ(), "FAKE_SCENE=child")
		child.Stdout, child.Stderr = os.Stdout, os.Stderr
		if child.Start() != nil {
			return 9
		}
		if scene == "hang" {
			time.Sleep(time.Minute)
		}
	}
	fmt.Fprintln(os.Stderr, "診断の行")
	if args[0] != "exec" {
		switch scene {
		case "error":
			fmt.Print(`{"is_error":true,"result":"usage limit reached","session_id":"s1"}`)
			return 1
		case "garbage":
			fmt.Print("not json")
			return 0
		}
		fmt.Print(`{"result":"答え","session_id":"s1","usage":{"input_tokens":3,"output_tokens":-1,"other":7,"cache_read_input_tokens":"x"}}`)
		return 0
	}
	if scene == "error" {
		fmt.Println(`{"type":"error","message":"model_not_found"}`)
		return 1
	}
	if scene == "silent" {
		return 0
	}
	fmt.Println(`{"type":"thread.started","thread_id":"t1"}`)
	fmt.Println(`{"type":"turn.completed","usage":{"input_tokens":2}}`)
	fmt.Println(`{"type":"turn.completed","usage":{"input_tokens":5,"reasoning_output_tokens":4}}`)
	if os.WriteFile(args[slices.Index(args, "-o")+1], []byte("答え"), 0600) != nil {
		return 9
	}
	return 0
}

func fakeRunner(timeout time.Duration) func(context.Context, string, []string, []string, string, io.Writer, io.Writer) error {
	return func(ctx context.Context, dir string, argv, env []string, input string, out, problems io.Writer) error {
		return dev.RunTool(ctx, dir, argv, env, input, out, problems, timeout)
	}
}

func exited(err error) bool { var code dev.ExitError; return errors.As(err, &code) }

func newFake(t *testing.T, side, scene string, unattended bool) (*CLI, func() []fakeCall) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	log, home := filepath.Join(t.TempDir(), "calls"), t.TempDir()
	t.Setenv("FAKE_LOG", log)
	t.Setenv("FAKE_SCENE", scene)
	t.Setenv("CODEX_HOME", home)
	config := "model = \"m-1\"\nmodel_reasoning_effort = 'high' # x\nsandbox_mode = \"danger-full-access\"\n[windows]\nsandbox = \"elevated\"\n[profiles.p]\nmodel = \"other\"\n"
	if err = os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	c := &CLI{Side: side, Program: exe, Project: t.TempDir(), Writable: []string{`C:\w 1`, `C:\w2`}, Unattended: unattended, Run: fakeRunner(30 * time.Second), Exited: exited}
	return c, func() []fakeCall {
		b, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		var calls []fakeCall
		for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
			var call fakeCall
			if err = json.Unmarshal([]byte(line), &call); err != nil {
				t.Fatal(err)
			}
			calls = append(calls, call)
		}
		return calls
	}
}

func TestCLIConversation(t *testing.T) {
	long := strings.Repeat("長い依頼\n", 60000) // More than a pipe holds.
	for _, unattended := range []bool{false, true} {
		for _, side := range []string{claudeSide, codexSide} {
			t.Run(fmt.Sprint(side, unattended), func(t *testing.T) {
				c, calls := newFake(t, side, "", unattended)
				for _, step := range []string{"implement", "review"} {
					reply, err := c.Send(t.Context(), Target{Step: step, Endpoint: side}, long+step)
					if err != nil || reply != "答え" {
						t.Fatal(reply, err)
					}
				}
				want := map[string]int64{"input_tokens": 3}
				if side == codexSide {
					want = map[string]int64{"input_tokens": 7, "reasoning_output_tokens": 4}
				}
				if fmt.Sprint(c.Usage) != fmt.Sprint(want) {
					t.Fatal(c.Usage)
				}
				got := calls()
				if len(got) != 2 || got[0].Input != long+"implement" || got[1].Input != long+"review" || !strings.EqualFold(got[0].Dir, c.Project) {
					t.Fatal("prompt or folder differs", len(got))
				}
				write, read := strings.Join(got[0].Args, "|"), strings.Join(got[1].Args, "|")
				has := func(text string, parts ...string) {
					t.Helper()
					for _, p := range parts {
						if !strings.Contains(text, p) {
							t.Error("missing", p, "in", text)
						}
					}
				}
				lacks := func(text string, parts ...string) {
					t.Helper()
					for _, p := range parts {
						if strings.Contains(text, p) {
							t.Error("unexpected", p, "in", text)
						}
					}
				}
				if side == claudeSide {
					has(write, `--add-dir|C:\w 1|C:\w2|`+os.TempDir(), `\scratchpad|--permission-mode|acceptEdits|--allowedTools|Read|Edit|Write|Glob|Grep|Bash`)
					lacks(write, "--resume")
					has(read, "|Bash(git diff:*)|", "--disallowedTools|Edit|Write|NotebookEdit", "--resume|s1")
					lacks(read, "acceptEdits", "--add-dir")
					if unattended {
						has(write, `--strict-mcp-config|--mcp-config|{"mcpServers":{}}|--disallowedTools|WebFetch|WebSearch`)
						has(read, "NotebookEdit|WebFetch|WebSearch")
					} else {
						lacks(write+read, "mcp", "WebFetch")
						lacks(write, "--disallowedTools")
					}
				} else {
					has(write, `sandbox_mode="workspace-write"`, `sandbox_workspace_write.writable_roots=["C:\\w 1", "C:\\w2"]`)
					lacks(write, "resume")
					has(read, "exec|resume|t1|", `sandbox_mode="read-only"`)
					lacks(read, "writable_roots")
					lacks(write+read, "danger", "other")
					if unattended {
						for _, text := range []string{write, read} {
							has(text, "--ignore-user-config|--ignore-rules", `model="m-1"`, `model_reasoning_effort="high"`, `windows.sandbox="elevated"`, `approval_policy="never"`, "sandbox_workspace_write.network_access=false")
						}
					} else {
						lacks(write+read, "--ignore", "approval_policy", "m-1")
					}
				}
			})
		}
	}
	if left, _ := filepath.Glob(filepath.Join(os.TempDir(), "ai-org-relay-*", "reply.txt")); len(left) != 0 {
		t.Error("reply files were left behind")
	}
}

// The claim must be where the edit guard looks: in a folder named after the
// conversation, also when the implementer continues one begun as a reviewer.
func TestCLIScratchpad(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("TMP", temp)
	t.Setenv("TEMP", temp)
	c, calls := newFake(t, claudeSide, "", true)
	run, kept := c.Run, true
	c.Run = func(ctx context.Context, dir string, argv, env []string, input string, out, problems io.Writer) error {
		if folder, ok := strings.CutPrefix(input, "token: "); ok {
			if info, err := os.Stat(folder); err != nil || !info.IsDir() {
				t.Error("no scratchpad", err)
			}
			if kept {
				if err := os.WriteFile(filepath.Join(folder, "x.token"), nil, 0600); err != nil {
					t.Error(err)
				}
			}
		}
		return run(ctx, dir, argv, env, input, out, problems)
	}
	for _, step := range []string{"implement", "review", "implement"} {
		if _, err := c.Send(t.Context(), Target{Step: step, Endpoint: claudeSide}, map[bool]string{true: "token: "}[step == "implement"]+scratchpadMark); err != nil {
			t.Fatal(err)
		}
		kept = false
	}
	got := calls()
	at := slices.Index(got[0].Args, "--session-id")
	if at < 0 || slices.Contains(got[1].Args, "--session-id") || slices.Contains(got[2].Args, "--session-id") {
		t.Fatal("the conversation is named once, when it begins")
	}
	id := got[0].Args[at+1]
	if !regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$").MatchString(id) || newSession() == id {
		t.Fatal(id)
	}
	for i, session := range map[int]string{0: id, 2: "s1"} { // The fake answers as s1.
		folder := filepath.Join(temp, "claude", "ai-org-relay", session, "scratchpad")
		if got[i].Input != "token: "+folder || !slices.Contains(got[i].Args, folder) {
			t.Error(i, got[i].Input)
		}
		if _, err := os.Stat(filepath.Dir(folder)); (err == nil) != (i == 0) {
			t.Error("only a folder that still holds a claim stays", i, err)
		}
	}
	if !strings.Contains(got[1].Input, scratchpadMark) {
		t.Error("a reviewer was given a scratchpad")
	}
}

func TestCLIFailures(t *testing.T) {
	for _, x := range []struct{ side, scene, kind, text string }{
		{claudeSide, "error", "usage_limit", "usage limit reached"},
		{claudeSide, "garbage", "error", "診断の行"},
		{codexSide, "error", "error", "model_not_found"},
		{codexSide, "silent", "error", "診断の行"},
	} {
		t.Run(x.side+x.scene, func(t *testing.T) {
			c, calls := newFake(t, x.side, x.scene, true)
			reply, err := c.Send(t.Context(), Target{Step: "review", Endpoint: x.side}, "依頼")
			if err == nil || reply != "" || !strings.Contains(err.Error(), x.text) || Classify(err) != x.kind || len(calls()) != 1 {
				t.Fatal(reply, err)
			}
		})
	}
	c, _ := newFake(t, claudeSide, "", true)
	for _, bad := range []func(*CLI){
		func(c *CLI) { c.Program = "claude.exe" }, func(c *CLI) { c.Project = "." }, func(c *CLI) { c.Side = "chatgpt" }, func(c *CLI) { c.Run = nil },
	} {
		x := *c
		bad(&x)
		if _, err := x.Send(t.Context(), Target{Step: "review", Endpoint: claudeSide}, "依頼"); err != ErrStopped {
			t.Error("accepted a bad setting", err)
		}
	}
	if _, err := c.Send(t.Context(), Target{Step: "review", Endpoint: claudeSide}, " "); err != ErrStopped {
		t.Error("accepted an empty prompt")
	}
	if _, err := os.Stat(os.Getenv("FAKE_LOG")); !errors.Is(err, os.ErrNotExist) {
		t.Error("a refused call was started")
	}
}

func TestCLIProcessTree(t *testing.T) {
	target := Target{Step: "review", Endpoint: claudeSide}
	survived := func() bool {
		time.Sleep(3500 * time.Millisecond)
		_, err := os.Stat(os.Getenv("FAKE_LOG") + ".survived")
		return err == nil
	}
	t.Run("stop", func(t *testing.T) {
		c, calls := newFake(t, claudeSide, "hang", true)
		ctx, cancel := context.WithCancelCause(t.Context())
		go func() {
			for i := 0; i < 100; i++ {
				if _, err := os.Stat(os.Getenv("FAKE_LOG")); err == nil {
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
			time.Sleep(300 * time.Millisecond)
			cancel(ErrUserStop)
		}()
		start := time.Now()
		_, err := c.Send(ctx, target, "依頼")
		if !errors.Is(err, context.Canceled) || time.Since(start) > 10*time.Second || len(calls()) != 1 || survived() {
			t.Fatal("not stopped as a tree", err)
		}
	})
	t.Run("timeout", func(t *testing.T) {
		c, _ := newFake(t, claudeSide, "hang", true)
		c.Run = fakeRunner(1500 * time.Millisecond)
		if _, err := c.Send(t.Context(), target, "依頼"); err == nil || Classify(err) != "error" || survived() {
			t.Fatal("not timed out as a tree", err)
		}
	})
	t.Run("leftover", func(t *testing.T) {
		c, _ := newFake(t, claudeSide, "leftover", true)
		if reply, err := c.Send(t.Context(), target, "依頼"); err != nil || reply != "答え" {
			t.Fatal(reply, err)
		}
	})
	t.Run("unread", func(t *testing.T) {
		c, _ := newFake(t, claudeSide, "unread", true)
		if reply, err := c.Send(t.Context(), target, strings.Repeat("x", 1<<20)); err != nil || reply != "答え" {
			t.Fatal(reply, err)
		}
	})
}

func TestCLIEnvironment(t *testing.T) {
	base := []string{"=C:=C:\\", "Keep=1", "anthropic_api_key=x", "OPENAI_API_KEY=x", "GH_TOKEN=x", "Aws_Secret=x", "AI_ORG_TOKEN_FILE=f", planToken + "=p", "codex_windows_registered_core=1", "git_ssh_command=ssh"}
	for _, x := range []struct {
		side       string
		unattended bool
		want       string
	}{
		{claudeSide, false, "Keep=1 GH_TOKEN=x Aws_Secret=x AI_ORG_TOKEN_FILE=f " + planToken + "=p codex_windows_registered_core=1 git_ssh_command=ssh"},
		{codexSide, false, "Keep=1 GH_TOKEN=x Aws_Secret=x AI_ORG_TOKEN_FILE=f git_ssh_command=ssh"},
		{claudeSide, true, "Keep=1 AI_ORG_TOKEN_FILE=f " + planToken + "=p codex_windows_registered_core=1 "},
		{codexSide, true, "Keep=1 AI_ORG_TOKEN_FILE=f "},
	} {
		if x.unattended {
			x.want += "GIT_TERMINAL_PROMPT=0 GCM_INTERACTIVE=never GIT_SSH_COMMAND=false GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=credential.helper GIT_CONFIG_VALUE_0="
		}
		if got := strings.Join(Environment(base, x.side, x.unattended), " "); got != x.want {
			t.Errorf("%s %v\n got %s\nwant %s", x.side, x.unattended, got, x.want)
		}
	}
}

func TestPickSettings(t *testing.T) {
	got := pickSettings("\ufeffnote = \"\"\"\nmodel = \"fake\"\n\"\"\"\r\nmodel = \"a;b\"\n[ windows ] # x\nsandbox = 'elevated'\r\n[[x]]\nmodel = \"y\"\n")
	if fmt.Sprint(got) != "map[windows.sandbox:elevated x.model:y]" {
		t.Fatal(got)
	}
}

func TestClassify(t *testing.T) {
	for text, want := range map[string]string{"Claude AI usage limit reached": "usage_limit", "error 429": "usage_limit", "Please run /login": "auth", "返答が BLOCKED でした": "blocked", "時間の上限に達しました。": "error", "停止ファイル": "error"} {
		if got := Classify(errors.New(text)); got != want {
			t.Error(text, got)
		}
	}
	if Classify(fmt.Errorf("x: %w", ErrTimeLimit)) != "time_limit" || Classify(fmt.Errorf("x: %w", ErrUserStop)) != "user_stop" || Classify(nil) != "error" {
		t.Error("kind by error")
	}
}
