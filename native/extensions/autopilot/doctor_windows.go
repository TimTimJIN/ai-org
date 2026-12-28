package autopilot

import (
	"ai-org/native/extensions/dev"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"time"
)

// Doctor never reads saved credentials, schedules, or an actual project.
// The explicit live path uses the CLI's existing interactive account.
type Diagnostic struct {
	Client    string `json:"client"`
	Installed bool   `json:"installed"`
	Read      *bool  `json:"read,omitempty"`
}
type invoke func(context.Context, string, string, []string, string) ([]byte, error)

// Executable finds the command that came with the desktop app, which is newer
// than one on PATH. side is claude or codex.
func Executable(side string) string {
	if p := os.Getenv("AI_ORG_RELAY_" + strings.ToUpper(side)); filepath.IsAbs(p) {
		return p
	}
	base := os.Getenv("LOCALAPPDATA")
	if !filepath.IsAbs(base) {
		return ""
	}
	pattern := "OpenAI/Codex/bin/*/codex.exe"
	if side == "claude" {
		pattern = "Claude-Data/*/claude-code/*/*/claude.exe"
	}
	matches, _ := filepath.Glob(filepath.Join(base, pattern))
	var selected string
	var latest time.Time
	for _, p := range matches {
		if info, err := os.Lstat(p); err == nil && info.Mode().IsRegular() && info.ModTime().After(latest) {
			latest = info.ModTime()
			selected = p
		}
	}
	return selected
}

func environment() []string {
	env := []string{"GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never", "GIT_SSH_COMMAND=false", "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=credential.helper", "GIT_CONFIG_VALUE_0="}
	for _, k := range []string{"APPDATA", "COMSPEC", "HOMEDRIVE", "HOMEPATH", "LOCALAPPDATA", "OS", "PATH", "PATHEXT", "PROGRAMDATA", "PROGRAMFILES", "SYSTEMDRIVE", "SYSTEMROOT", "TEMP", "TMP", "USERDOMAIN", "USERNAME", "USERPROFILE", "WINDIR"} {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

type limitedOutput struct{ data bytes.Buffer }

func (b *limitedOutput) Write(p []byte) (int, error) {
	if b.data.Len()+len(p) > 1<<20 {
		return 0, io.ErrShortWrite
	}
	return b.data.Write(p)
}
func invokeCLI(parent context.Context, side, dir string, args []string, prompt string) ([]byte, error) {
	exe := Executable(side)
	if exe == "" {
		return nil, invalidProbe
	}
	limit := 30 * time.Second
	if prompt != "" {
		limit = 5 * time.Minute
	}
	if prompt != "" {
		if side == "claude" {
			args = append(args, "--", prompt)
		} else {
			args[len(args)-1] = prompt
		}
	}
	var buf limitedOutput
	step := "version"
	if prompt != "" {
		step = "read"
	}
	err := dev.RunDiagnostic(parent, dir, step, append([]string{exe}, args...), environment(), &buf, limit)
	if errors.Is(err, dev.ErrStopUnconfirmed) {
		return nil, errors.Join(invalidProbe, err)
	}
	if err != nil || parent.Err() != nil {
		return nil, invalidProbe
	}
	return buf.data.Bytes(), nil
}

var invalidProbe = errors.New("CLI diagnostic failed")

func Doctor(ctx context.Context, live bool) ([]Diagnostic, error) {
	return diagnose(ctx, live, invokeCLI)
}
func diagnose(ctx context.Context, live bool, call invoke) ([]Diagnostic, error) {
	var report []Diagnostic
	for _, side := range []string{"claude", "codex"} {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		dir, e := os.MkdirTemp("", "ai-org-probe-")
		if e != nil {
			return report, invalidProbe
		}

		version, e := call(ctx, side, dir, []string{"--version"}, "")
		if errors.Is(e, dev.ErrStopUnconfirmed) {
			return report, e
		}
		d := Diagnostic{Client: side, Installed: e == nil && len(bytes.TrimSpace(version)) > 0}
		if live && d.Installed {
			ok := false
			d.Read = &ok
			var b [16]byte
			rand.Read(b[:])
			value := hex.EncodeToString(b[:])
			if os.WriteFile(filepath.Join(dir, "probe.txt"), []byte(value), 0600) != nil {
				os.RemoveAll(dir)
				return report, invalidProbe
			}
			prompt := "Read only probe.txt in the current directory. Reply with only its contents. Do not modify files, browse or read other files."
			args := []string{"-p", "--output-format", "json", "--no-session-persistence", "--setting-sources", "project", "--permission-mode", "dontAsk", "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`, "--tools", "Read", "--allowedTools", "Read"}
			if side == "codex" {
				args = []string{"exec", "--ephemeral", "--skip-git-repo-check", "--ignore-user-config", "--ignore-rules", "--sandbox", "read-only", "-c", `approval_policy="never"`, "-c", "sandbox_workspace_write.network_access=false", "--json", "-"}
			}
			result, err := call(ctx, side, dir, args, prompt)
			if errors.Is(err, dev.ErrStopUnconfirmed) {
				return report, err
			}
			ok = err == nil && ctx.Err() == nil && probeReply(side, result) == value
		}
		if e := os.RemoveAll(dir); e != nil {
			return report, invalidProbe
		}
		report = append(report, d)
	}
	return report, ctx.Err()
}
func probeReply(side string, raw []byte) string {
	if side == "claude" {
		var reply struct {
			Failed bool `json:"is_error"`
			Result string
		}
		if json.Unmarshal(raw, &reply) != nil || reply.Failed {
			return ""
		}
		return strings.TrimSpace(reply.Result)
	}
	last := ""
	done := false
	for _, line := range bytes.Split(bytes.TrimSpace(raw), []byte{'\n'}) {
		var ev struct {
			Type string
			Item struct{ Type, Text string }
		}
		if json.Unmarshal(line, &ev) != nil || done {
			return ""
		}
		switch ev.Type {
		case "turn.failed", "error":
			return ""
		case "turn.completed":
			done = true
		case "item.completed":
			if ev.Item.Type == "agent_message" {
				last = ev.Item.Text
			}
		}
	}
	if !done {
		return ""
	}
	return strings.TrimSpace(last)
}
