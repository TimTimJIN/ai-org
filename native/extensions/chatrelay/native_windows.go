package chatrelay

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// The reading half of hub/uia.ps1. It has no code that writes or presses.
//
//go:embed read.ps1
var readScript []byte

var errConnect = errors.New("Windows接続に失敗しました。対象のアプリを開き直して、もう一度確認してください。")

var readErrors = map[string]error{
	"window":  errors.New("対象のアプリのウィンドウを1つだけ開いてください。"),
	"chat":    errors.New("指定した会話が開かれていません。対象の会話を選択してください。"),
	"editor":  errors.New("入力欄を識別できません。停止しました。"),
	"content": errors.New("会話を読み取れません。文章だけの既存の会話を使ってください。"),
}

type native struct{ kind, target string }

func (native) Send(context.Context, string) error { return ErrPending }

func (n native) Snapshot(ctx context.Context) (Snapshot, error) {
	dir, err := os.MkdirTemp("", "ai-org-chat-read-")
	if err != nil {
		return Snapshot{}, errConnect
	}
	defer os.RemoveAll(dir)
	script := filepath.Join(dir, "read.ps1")
	if os.WriteFile(script, readScript, 0600) != nil {
		return Snapshot{}, errConnect
	}
	input, err := json.Marshal(map[string]string{"kind": n.kind, "target": n.target})
	if err != nil {
		return Snapshot{}, errConnect
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	shell, err := readHost()
	if err != nil {
		return Snapshot{}, err
	}
	cmd := exec.CommandContext(ctx, shell, "-NoProfile", "-STA", "-ExecutionPolicy", "Bypass", "-File", script)
	cmd.Stdin = bytes.NewReader(input)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	cmd.WaitDelay = time.Second
	raw, _ := cmd.Output() // The script reports a failure as JSON as well.
	return parseRead(raw)
}

func parseRead(raw []byte) (Snapshot, error) {
	var r struct {
		OK, Busy, Ready      bool
		Error, Target, Draft string
		Turns                [][]string
	}
	if json.Unmarshal(bytes.TrimPrefix(raw, []byte("\ufeff")), &r) != nil {
		return Snapshot{}, errConnect
	}
	if !r.OK {
		if err := readErrors[r.Error]; err != nil {
			return Snapshot{}, err
		}
		return Snapshot{}, errConnect
	}
	s := Snapshot{Target: r.Target, Draft: r.Draft, Busy: r.Busy, Ready: r.Ready}
	for _, t := range r.Turns {
		if len(t) != 2 {
			return Snapshot{}, errConnect
		}
		s.Turns = append(s.Turns, Turn{t[0], t[1]})
	}
	return s, nil
}

func readHost() (string, error) {
	shell := filepath.Join(os.Getenv("SYSTEMROOT"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	var buf [syscall.MAX_PATH]uint16
	n, _, _ := kernel.NewProc("GetSystemDirectoryW").Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 || n >= uintptr(len(buf)) {
		return "", errConnect
	}
	trusted := filepath.Join(syscall.UTF16ToString(buf[:n]), "WindowsPowerShell", "v1.0", "powershell.exe")
	if !filepath.IsAbs(trusted) || !strings.EqualFold(shell, trusted) {
		return "", errConnect
	}
	return trusted, nil
}
