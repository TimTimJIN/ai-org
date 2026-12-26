package relay

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const (
	claudeSide = "claude-code"
	codexSide  = "codex"
	planToken  = "CLAUDE_CODE_OAUTH_TOKEN"
	maxOutput  = 64 << 20
)

// CLI is one conversation with an AI through its own command, on the plan the
// user is signed in to. Later messages continue the same conversation. The
// permissions are given anew each time, by role. It is not safe for concurrent
// use.
type CLI struct {
	Side, Program, Project string
	Writable               []string // Folders the implementer may change.
	Unattended             bool
	Status                 string // Reads whether the case is stopped. A reviewer may run it.
	// Run executes one command with the prompt on its standard input. It must
	// end the whole process tree when ctx ends. The command's own exit code is
	// reported as an error for which Exited is true.
	Run    func(ctx context.Context, dir string, argv, env []string, input string, out, problems io.Writer) error
	Exited func(error) bool

	session string
	Usage   map[string]int64 // Of the last message. Numbers only.
}

var sessionID = regexp.MustCompile("^[0-9A-Za-z][0-9A-Za-z_-]{0,127}$")

// Send delivers one prompt. Only the implementing step may change files.
func (c *CLI) Send(ctx context.Context, target Target, prompt string) (string, error) {
	c.Usage = map[string]int64{}
	if c.Run == nil || c.Exited == nil || target.Endpoint != c.Side || !filepath.IsAbs(c.Program) || !filepath.IsAbs(c.Project) || strings.TrimSpace(prompt) == "" {
		return "", ErrStopped
	}
	writes := target.Step == "implement"
	switch c.Side {
	case claudeSide:
		return c.claude(ctx, writes, prompt)
	case codexSide:
		return c.codex(ctx, writes, prompt)
	}
	return "", ErrStopped
}

func (c *CLI) call(ctx context.Context, args []string, prompt string) (out, problems limited, err error) {
	err = c.Run(ctx, c.Project, append([]string{c.Program}, args...), Environment(os.Environ(), c.Side, c.Unattended), prompt, &out, &problems)
	if e := ctx.Err(); e != nil {
		return out, problems, e
	}
	if err != nil && c.Exited(err) {
		err = nil // The reply decides. Both commands also fail with a readable one.
	}
	return out, problems, err
}

func (c *CLI) claude(ctx context.Context, writes bool, prompt string) (string, error) {
	args := []string{"-p", "--output-format", "json"}
	var denied []string
	if writes {
		// The edit guard finds the claim by the conversation, and a conversation
		// without the app is not told of a scratchpad. So the relay names both.
		id := c.session
		if id == "" {
			id = newSession()
			args = append(args, "--session-id", id)
		}
		dir := scratchpad(id)
		if err := os.MkdirAll(dir, 0700); err != nil {
			return "", err
		}
		defer func() { // Only empty folders go. A claim that was not returned stays.
			if os.Remove(dir) == nil {
				os.Remove(filepath.Dir(dir))
			}
		}()
		prompt = strings.ReplaceAll(prompt, scratchpadMark, dir)
		args = append(append(append(args, "--add-dir"), c.Writable...), dir, "--permission-mode", "acceptEdits",
			"--allowedTools", "Read", "Edit", "Write", "Glob", "Grep", "Bash")
	} else {
		// The user's own settings may allow more, so this is not a full barrier.
		args = append(args, "--allowedTools", "Read", "Glob", "Grep", "Bash(git diff:*)", "Bash(git log:*)", "Bash(git show:*)", "Bash(git status:*)")
		if c.Status != "" {
			args = append(args, "Bash("+c.Status+":*)")
		}
		denied = append(denied, "Edit", "Write", "NotebookEdit")
	}
	if c.Unattended {
		args = append(args, "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`)
		denied = append(denied, "WebFetch", "WebSearch")
	}
	if len(denied) != 0 {
		args = append(append(args, "--disallowedTools"), denied...)
	}
	if c.session != "" {
		args = append(args, "--resume", c.session)
	}
	out, problems, err := c.call(ctx, args, prompt)
	if err != nil {
		return "", err
	}
	var reply struct {
		Result  *string
		Failed  bool   `json:"is_error"`
		Session string `json:"session_id"`
		Usage   map[string]json.RawMessage
	}
	if json.Unmarshal(out.Bytes(), &reply) != nil {
		return "", errors.New("Claude の出力を読めません：" + clip(problems.String(), 300))
	}
	c.count(reply.Usage)
	c.remember(reply.Session)
	text := ""
	if reply.Result != nil {
		text = *reply.Result
	}
	if reply.Failed {
		return "", errors.New("Claude がエラーを返しました：" + clip(text, 300))
	}
	return text, nil
}

// scratchpadMark stands in a request for the scratchpad of the conversation.
const scratchpadMark = "<あなたの会話用の一時フォルダー（scratchpad）>"

// scratchpad is a folder the edit guard takes for that of the conversation.
func scratchpad(session string) string {
	return filepath.Join(os.TempDir(), "claude", "ai-org-relay", session, "scratchpad")
}

// newSession is a random UUID (version 4), the only form Claude Code accepts.
func newSession() string {
	var b [16]byte
	rand.Read(b[:]) // Never fails.
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func (c *CLI) codex(ctx context.Context, writes bool, prompt string) (string, error) {
	dir, err := os.MkdirTemp("", "ai-org-relay-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	answer := filepath.Join(dir, "reply.txt")
	args := []string{"exec"}
	if c.session != "" {
		args = append(args, "resume", c.session)
	}
	if c.Unattended {
		// Neither the user's plugins and MCP servers nor the rules that let
		// commands leave the sandbox. The sign-in still works.
		args = append(args, "--ignore-user-config", "--ignore-rules")
		args = append(args, codexChoices()...)
	}
	// The sandbox is given as an override because resume accepts no other form.
	mode := "read-only"
	if writes {
		mode = "workspace-write"
	}
	args = append(args, "-c", `sandbox_mode="`+mode+`"`)
	if writes {
		roots := make([]string, len(c.Writable))
		for i, root := range c.Writable {
			b, err := json.Marshal(root)
			if err != nil {
				return "", err
			}
			roots[i] = string(b)
		}
		args = append(args, "-c", "sandbox_workspace_write.writable_roots=["+strings.Join(roots, ", ")+"]")
	}
	if c.Unattended {
		args = append(args, "-c", `approval_policy="never"`, "-c", "sandbox_workspace_write.network_access=false")
	}
	out, problems, err := c.call(ctx, append(args, "--json", "-o", answer, "-"), prompt)
	if err != nil {
		return "", err
	}
	failure := ""
	for _, line := range bytes.Split(out.Bytes(), []byte{'\n'}) {
		if bytes.Contains(line, []byte(`"error"`)) {
			failure = string(line)
		}
		var event struct {
			Type   string
			Thread string `json:"thread_id"`
			Usage  map[string]json.RawMessage
		}
		if json.Unmarshal(line, &event) != nil {
			continue
		}
		switch event.Type {
		case "thread.started":
			c.remember(event.Thread)
		case "turn.completed":
			c.count(event.Usage)
		}
	}
	info, err := os.Lstat(answer)
	if errors.Is(err, os.ErrNotExist) {
		if failure == "" {
			failure = tailOf(problems.String(), 300)
		}
		return "", errors.New("Codex が返答しませんでした：" + clip(failure, 300))
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxOutput {
		return "", errors.New("Codex の返答を読めません。")
	}
	b, err := os.ReadFile(answer)
	return string(b), err
}

// remember keeps the conversation to continue. A value that could be taken for
// an option is not accepted.
func (c *CLI) remember(id string) {
	if sessionID.MatchString(id) {
		c.session = id
	}
}

func (c *CLI) count(usage map[string]json.RawMessage) {
	for _, key := range []string{"input_tokens", "output_tokens", "cached_input_tokens", "cache_read_input_tokens", "cache_creation_input_tokens", "reasoning_output_tokens"} {
		var n *int64
		if json.Unmarshal(usage[key], &n) == nil && n != nil {
			if sum, err := add(c.Usage[key], *n); err == nil {
				c.Usage[key] = sum
			}
		}
	}
}

// Environment is what an AI command may see of base. API keys would switch the
// commands to metered billing. Unattended runs also lose other secrets and every
// way for git to ask for or find a credential.
func Environment(base []string, side string, unattended bool) []string {
	billed := []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "OPENAI_API_KEY", "CODEX_API_KEY"}
	secret := []string{"_TOKEN", "_KEY", "_SECRET", "_PASSWORD", "_CREDENTIALS"}
	var fixed []string
	if unattended {
		fixed = []string{"GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never", "GIT_SSH_COMMAND=false", "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=credential.helper", "GIT_CONFIG_VALUE_0="}
	}
	var env []string
	for _, v := range base {
		name, _, ok := strings.Cut(v, "=")
		name = strings.ToUpper(name)
		switch {
		case !ok || name == "" || slices.Contains(billed, name): // "=C:" and the like are not variables.
		case side != claudeSide && (name == planToken || name == "CODEX_WINDOWS_REGISTERED_CORE"):
			// The mark of the desktop app breaks commands of a separate Codex.
		case unattended && name != planToken && !strings.HasPrefix(name, "AI_ORG_") && slices.ContainsFunc(secret, func(s string) bool { return strings.HasSuffix(name, s) }):
		case slices.ContainsFunc(fixed, func(f string) bool { return strings.HasPrefix(f, name+"=") }):
		default:
			env = append(env, v)
		}
	}
	return append(env, fixed...)
}

// codexChoices carries over only the model, its effort and the kind of Windows
// sandbox from the user's settings, which unattended runs do not read.
func codexChoices() []string {
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		user, err := os.UserHomeDir()
		if err != nil {
			return nil
		}
		home = filepath.Join(user, ".codex")
	}
	b, err := os.ReadFile(filepath.Join(home, "config.toml"))
	if err != nil || len(b) > 4<<20 {
		return nil
	}
	var args []string
	picked := pickSettings(string(b))
	for _, key := range []string{"model", "model_reasoning_effort", "windows.sandbox"} {
		if v := picked[key]; v != "" {
			args = append(args, "-c", fmt.Sprintf("%s=%q", key, v))
		}
	}
	return args
}

var (
	tomlTable = regexp.MustCompile(`^\s*\[+\s*([^\]]*?)\s*\]+\s*(#.*)?$`)
	tomlPlain = regexp.MustCompile(`^\s*([0-9A-Za-z_.-]+)\s*=\s*(?:"([0-9A-Za-z._-]{1,80})"|'([0-9A-Za-z._-]{1,80})')\s*(#.*)?$`)
)

// pickSettings reads plain one-line strings of a TOML file and nothing else.
// Text inside multi-line strings is skipped, so it cannot pose as a setting.
func pickSettings(text string) map[string]string {
	picked, table, open := map[string]string{}, "", ""
	for _, line := range strings.Split(strings.TrimPrefix(text, "\ufeff"), "\n") {
		line = strings.TrimRight(line, "\r")
		if open != "" {
			if strings.Contains(line, open) {
				open = ""
			}
			continue
		}
		if m := tomlTable.FindStringSubmatch(line); m != nil {
			table = m[1] + "."
			continue
		}
		if m := tomlPlain.FindStringSubmatch(line); m != nil {
			picked[strings.TrimPrefix(table+m[1], ".")] = m[2] + m[3]
			continue
		}
		for _, quote := range []string{`"""`, `'''`} {
			if strings.Count(line, quote)%2 == 1 {
				open = quote
				break
			}
		}
	}
	return picked
}

var ErrTimeLimit = errors.New("時間の上限に達しました。")
var ErrUserStop = errors.New("利用者の操作で止めました。")

var stopReasons = []struct {
	kind string
	text *regexp.Regexp
}{
	{"usage_limit", regexp.MustCompile(`(?i)usage limit|rate limit|hit your|quota|too many requests|\b429\b|利用上限`)},
	{"auth", regexp.MustCompile(`(?i)log ?in|authenticat|unauthori[sz]ed|\b401\b|credential|sign in|ログイン`)},
	{"blocked", regexp.MustCompile("BLOCKED")},
}

// Classify names why a relay stopped. The two kinds after which a case may run
// again are decided by the error alone, never by words an AI wrote.
func Classify(err error) string {
	switch {
	case errors.Is(err, ErrTimeLimit):
		return "time_limit"
	case errors.Is(err, ErrUserStop):
		return "user_stop"
	}
	for _, r := range stopReasons {
		if err != nil && r.text.MatchString(err.Error()) {
			return r.kind
		}
	}
	return "error"
}

// limited keeps the output of a command in memory, up to a bound.
type limited struct{ bytes.Buffer }

func (l *limited) Write(p []byte) (int, error) {
	if l.Len()+len(p) > maxOutput {
		return 0, io.ErrShortWrite
	}
	return l.Buffer.Write(p)
}

func clip(s string, n int) string {
	if r := []rune(strings.TrimSpace(s)); len(r) > n {
		return string(r[:n])
	}
	return strings.TrimSpace(s)
}

func tailOf(s string, n int) string {
	if r := []rune(strings.TrimSpace(s)); len(r) > n {
		return string(r[len(r)-n:])
	}
	return strings.TrimSpace(s)
}
