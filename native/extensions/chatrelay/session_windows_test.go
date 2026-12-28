package chatrelay

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

var sample = Config{ChatGPT: "例", Claude: claudeChat + "x"}

func exists(path string) bool { _, err := os.Lstat(path); return err == nil }

func TestSession(t *testing.T) {
	r := Runner{Data: filepath.Join(t.TempDir(), "データ")}
	s, err := r.Begin(sample, " 例：<案> & 確認 ", 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Begin(sample, "題", 1); !errors.Is(err, errRunning) {
		t.Fatal("second run", err)
	}
	var lines []string
	if err = s.Run(t.Context(), func(l string) { lines = append(lines, l) }); err != nil || len(lines) != 5 {
		t.Fatal(err, lines)
	}
	if exists(filepath.Join(r.Data, "RUNNING.lock")) {
		t.Fatal("lock remains")
	}
	f, err := os.Open(s.Log)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var events []string
	for scan := bufio.NewScanner(f); scan.Scan(); {
		var e struct {
			Time  float64
			Event string
		}
		if json.Unmarshal(scan.Bytes(), &e) != nil || time.Since(time.Unix(int64(e.Time), 0)).Abs() > time.Minute {
			t.Fatal(scan.Text())
		}
		events = append(events, e.Event)
	}
	if len(events) != 10 || events[0] != "start" || events[9] != "completed" {
		t.Fatal(events)
	}
}

func TestStopFile(t *testing.T) {
	r := Runner{Data: t.TempDir()}
	if err := r.Stop(); err != nil || !r.stopped() {
		t.Fatal(err)
	}
	s, err := r.Begin(sample, "題", 5)
	if err != nil || r.stopped() {
		t.Fatal("an old request must end with a new start", err)
	}
	if _, err = r.Begin(sample, "題", 1); err == nil {
		t.Fatal("second run")
	}
	if err = r.Stop(); err != nil {
		t.Fatal(err)
	}
	if _, err = r.Begin(sample, "題", 1); !errors.Is(err, errRunning) || !r.stopped() {
		t.Fatal("a refused start cleared the stop request", err)
	}
	if err = s.Run(t.Context(), func(string) {}); !errors.Is(err, errStopped) {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(s.Log)
	if err != nil || !strings.Contains(string(raw), `"event":"stopped"`) || strings.Contains(string(raw), "send_") {
		t.Fatal(string(raw), err)
	}
}

func TestBeginRefuses(t *testing.T) {
	r := Runner{Data: filepath.Join(t.TempDir(), "none")}
	real := sample
	real.Native = true
	if _, err := r.Begin(real, "題", 1); !errors.Is(err, ErrPending) {
		t.Fatal(err)
	}
	for _, c := range []Config{{}, {ChatGPT: "例"}, {ChatGPT: "例", Claude: claudeChat}, {ChatGPT: "例", Claude: "https://example.com/chat/x"}} {
		if _, err := r.Begin(c, "題", 1); err == nil || c.Check(t.Context()) == nil {
			t.Fatal(c)
		}
	}
	if _, err := r.Begin(sample, "", 1); !errors.Is(err, ErrTopic) {
		t.Fatal(err)
	}
	if exists(r.Data) {
		t.Fatal("a refused start wrote files")
	}
}

func TestLockRecovery(t *testing.T) {
	if os.Getenv("AI_ORG_LOCK_CHILD") != "" {
		if _, err := takeLock(os.Getenv("AI_ORG_LOCK_CHILD")); err != nil {
			t.Fatal(err)
		}
		os.Stdout.WriteString("held\n")
		time.Sleep(time.Minute)
		return
	}
	path := filepath.Join(t.TempDir(), "RUNNING.lock")
	cmd := exec.Command(os.Args[0], "-test.run=^TestLockRecovery$")
	cmd.Env = append(os.Environ(), "AI_ORG_LOCK_CHILD="+path)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, _ := bufio.NewReader(out).ReadString('\n')
	_, busy := takeLock(path)
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	if strings.TrimSpace(line) != "held" || !errors.Is(busy, errRunning) || exists(path) {
		t.Fatal("held by another process", line, busy, exists(path))
	}

	// What the Python window leaves: a closed file with its process number.
	dead := strconv.Itoa(cmd.Process.Pid)
	for text, ok := range map[string]bool{dead: true, strconv.Itoa(os.Getpid()): false, "": false, "x": false, "0": false, "-1": false, "000000000000000012": false} {
		if err = os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		l, err := takeLock(path)
		if (err == nil) != ok {
			t.Fatal(text, err)
		}
		if ok {
			l.release()
		} else if raw, _ := os.ReadFile(path); string(raw) != text {
			t.Fatal("a lock in doubt was changed")
		}
	}
}

func TestReadRequiresAbsoluteHost(t *testing.T) {
	system := os.Getenv("SYSTEMROOT")
	for _, root := range []string{"", "relative", "C:relative", t.TempDir()} {
		t.Setenv("SYSTEMROOT", root)
		if path, err := readHost(); !errors.Is(err, errConnect) || path != "" {
			t.Fatal(root, path, err)
		}
	}
	t.Setenv("SYSTEMROOT", system)
	if path, err := readHost(); err != nil || !strings.EqualFold(path, filepath.Join(system, "System32", "WindowsPowerShell", "v1.0", "powershell.exe")) {
		t.Fatal(path, err)
	}
}

func TestReadOnlyScript(t *testing.T) {
	text := string(readScript)
	for _, bad := range []string{"SetValue", "Invoke", "SendKeys", "SetFocus", "Clipboard", "stop_file", "action"} {
		if strings.Contains(text, bad) {
			t.Fatal(bad)
		}
	}
	if err := (native{}).Send(t.Context(), "x"); !errors.Is(err, ErrPending) {
		t.Fatal(err)
	}
	// Runs the script itself with a kind that matches no app.
	if s, err := (native{kind: "none", target: "例"}).Snapshot(t.Context()); !errors.Is(err, errConnect) || s.Ready {
		t.Fatal(s, err)
	}
}

func TestParseRead(t *testing.T) {
	s, err := parseRead([]byte("\ufeff" + `{"ok":true,"target":"例","draft":"","busy":true,"ready":true,"turns":[["user","問"],["assistant","答"]]}`))
	if err != nil || s.Target != "例" || !s.Busy || !s.Ready || s.Completed || len(s.Turns) != 2 || s.Turns[1] != (Turn{"assistant", "答"}) {
		t.Fatal(s, err)
	}
	for raw, want := range map[string]error{`{"ok":false,"error":"chat"}`: readErrors["chat"], `{"ok":false,"error":"x"}`: errConnect,
		"": errConnect, `{"ok":true,"turns":[["user"]]}`: errConnect} {
		if _, err := parseRead([]byte(raw)); err != want {
			t.Fatal(raw, err)
		}
	}
	for _, code := range []string{"window", "chat", "editor", "content"} {
		if !strings.Contains(string(readScript), "throw '"+code+"'") || readErrors[code] == nil {
			t.Fatal(code)
		}
	}
}

func TestStopDuringAcquire(t *testing.T) {
	for _, previous := range []bool{false, true} {
		r := Runner{Data: t.TempDir()}
		if previous {
			if err := r.Stop(); err != nil {
				t.Fatal(err)
			}
		}
		done := make(chan error, 1)
		l, err := r.acquire(func(path string) (*lock, error) {
			l, e := takeLock(path)
			if previous {
				go func() { done <- r.Stop() }()
				time.Sleep(20 * time.Millisecond)
			} else {
				done <- r.Stop()
			}
			return l, e
		})
		if err != nil {
			t.Fatal(err)
		}
		defer l.release()
		if err := <-done; err != nil || !r.stopped() {
			t.Fatal(previous, err)
		}
	}
}
