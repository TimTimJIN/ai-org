package mcp

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// The same script as extensions/relay/uia_relay.ps1. It finds the app, never
// overwrites a draft, writes once, and presses the send button at most once.
//
//go:embed desktop.ps1
var desktopScript []byte

// Desktop asks the chat apps of this PC through their screens. It never sends
// twice: only a try that is known to have sent nothing is made again.
type Desktop struct {
	// Run lets one step of the script finish even if the work was stopped, or it
	// could not give the user's window back. What the script starts must live on,
	// because that can be the app itself.
	Run func(dir string, argv []string, input string) ([]byte, error)

	sleep func(context.Context, time.Duration) error // Nil waits.
	now   func() time.Time                           // Nil is the clock.

	script string
}

const (
	chatPoll    = 2 * time.Second
	chatStable  = 3 * time.Second
	chatIdle    = 3 * time.Minute
	chatForward = 15 * time.Second // Between two short looks in front.
)

type screenRequest struct {
	Action      string `json:"action"`
	App         string `json:"app"`
	Kind        string `json:"kind"`
	Switch      bool   `json:"switch"`
	Completion  bool   `json:"completion_check"`
	Locate      string `json:"locate,omitempty"`
	Verify      string `json:"verify,omitempty"`
	Text        string `json:"text,omitempty"`
	Nonce       string `json:"nonce,omitempty"`
	Create      bool   `json:"create,omitempty"`
	Launch      bool   `json:"launch,omitempty"`
	LaunchWait  bool   `json:"launch_wait,omitempty"`
	PendingOnly bool   `json:"pending_only,omitempty"`
	Foreground  bool   `json:"foreground,omitempty"`
}

type screenReply struct {
	OK            bool
	Error, Text   string
	Launched      bool
	Scoped        bool
	Complete      bool `json:"response_complete"`
	RetryInput    bool `json:"retry_input"`
	InputPending  bool `json:"input_pending"`
	RestoreFailed bool `json:"restore_failed"`
}

// input: the text did not get in, or it is not known yet whether it did.
func (r screenReply) input() bool { return r.RetryInput || r.InputPending }

// busy: nothing was sent, and it may be tried again. A window that could not be
// given back is not touched again.
func (r screenReply) busy(send bool) bool {
	return !r.OK && !r.RestoreFailed && (strings.HasPrefix(r.Error, "BUSY:") || send && r.input())
}

var (
	chatNonce  = regexp.MustCompile("^[0-9a-f]{32}$")
	chatMarker = regexp.MustCompile("(?m)^[ \t>*`]*RELAY:[ \t]*(READY_FOR_REVIEW|BLOCKED|APPROVED|CHANGES_REQUESTED|PLANNED|ANSWERED|CONSULT|REPLAN)[ \t]+`?([0-9A-Za-z-]+)")
)

// Ask opens a new chat, sends the prompt and returns the finished answer.
func (d Desktop) Ask(ctx context.Context, app, nonce, prompt string) (string, error) {
	if d.Run == nil || app != "claude" && app != "gemini" || !chatNonce.MatchString(nonce) {
		return "", ErrArguments
	}
	if d.sleep == nil {
		d.sleep = func(ctx context.Context, t time.Duration) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(t):
				return nil
			}
		}
	}
	if d.now == nil {
		d.now = time.Now
	}
	dir, err := os.MkdirTemp("", "ai-org-screen-")
	if err != nil {
		return "", ErrStorage
	}
	defer os.RemoveAll(dir)
	d.script = filepath.Join(dir, "desktop.ps1")
	if os.WriteFile(d.script, desktopScript, 0600) != nil {
		return "", ErrStorage
	}
	id := "relay-id: " + nonce
	text := id + "\n" + prompt + "\n\n最初の行は RESEARCH_BEGIN " + nonce + "、最後の行は RELAY: <印> " + nonce +
		" とする。印は指定の英字に置換。両行は独立した通常の段落とし、本文との間を1行空ける。\n" + id
	if err := d.send(ctx, screenRequest{Action: "send", App: app, Text: text, Nonce: nonce, Create: true, Launch: true}); err != nil {
		return "", err
	}
	return d.receive(ctx, screenRequest{Action: "read", App: app, Locate: nonce, Verify: nonce}, id)
}

func (d Desktop) step(ctx context.Context, r screenRequest) (screenReply, error) {
	if err := ctx.Err(); err != nil {
		return screenReply{}, err
	}
	r.Kind, r.Switch, r.Completion = "chat", true, true
	powershell := filepath.Join(os.Getenv("SYSTEMROOT"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	raw, err := d.Run(filepath.Dir(d.script), []string{powershell, "-NoProfile", "-STA", "-ExecutionPolicy", "Bypass", "-File", d.script}, encode(r))
	var reply screenReply
	if err != nil || len(raw) > maxModelReply || json.Unmarshal(bytes.TrimPrefix(raw, []byte("\ufeff")), &reply) != nil {
		return screenReply{}, ErrOperation // After a send, nobody knows whether it went out.
	}
	return reply, nil
}

func (d Desktop) send(ctx context.Context, r screenRequest) error {
	for began := d.now(); ; {
		reply, err := d.step(ctx, r)
		if err != nil || reply.OK {
			return err
		}
		if !reply.busy(true) {
			return ErrOperation
		}
		wait := 5 * time.Second
		if reply.Launched && r.Launch {
			r.Launch, r.LaunchWait = false, true // One start for one request.
		}
		if reply.input() {
			wait = 3 * time.Second
		}
		if reply.InputPending {
			// The user may have sent it by hand. Never write it again.
			r.PendingOnly, r.Launch, r.LaunchWait = true, false, false
		}
		if err = d.sleep(ctx, wait); err != nil {
			return err
		}
		if d.now().Sub(began) >= chatIdle {
			return ErrOperation // Too late to send now.
		}
	}
}

// receive waits for the answer to this request: its closing mark, unchanged for
// a while, and the app's own sign that it is finished.
func (d Desktop) receive(ctx context.Context, r screenRequest, id string) (string, error) {
	changed, front := d.now(), d.now()
	last, begun, marked := "", false, false
	for {
		if err := d.sleep(ctx, chatPoll); err != nil {
			return "", err
		}
		r.Foreground = !marked && d.now().Sub(front) >= chatForward
		if r.Foreground {
			front = d.now()
		}
		reply, err := d.step(ctx, r)
		if err != nil {
			return "", err
		}
		if !reply.OK && !reply.busy(false) {
			return "", ErrOperation
		}
		if reply.OK {
			// What was sent also holds marks, so only what follows it counts.
			text := reply.Text
			if i := strings.LastIndex(text, id); i >= 0 {
				text = text[i+len(id):]
			}
			text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
			begun = begun || !reply.Complete && hasLine(text, "RESEARCH_BEGIN "+r.Verify)
			marked = false
			for _, m := range chatMarker.FindAllStringSubmatch(text, -1) {
				marked = marked || m[2] == r.Verify
			}
			if text != last {
				last, changed = text, d.now()
			} else if marked && reply.Complete && (begun || reply.Scoped) && d.now().Sub(changed) >= chatStable {
				// An old sign of completion is not enough: this answer was seen
				// unfinished, or the script tied the sign to it.
				return text, nil
			}
		}
		if d.now().Sub(changed) >= chatIdle {
			return "", ErrOperation
		}
	}
}

func hasLine(text, line string) bool {
	for l := range strings.SplitSeq(text, "\n") {
		if strings.TrimSpace(l) == line {
			return true
		}
	}
	return false
}
