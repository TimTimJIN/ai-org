// Command codex-watch observes a Codex heartbeat. It never starts an agent,
// removes a hold, or treats a scheduler tick as evidence of worker progress.
package main

import (
	"ai-org/native/extensions/autopilot"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

type monitor struct{ data, state, config, id, thread string }

func exists(path string) bool { _, e := os.Lstat(path); return !os.IsNotExist(e) }
func (m monitor) gate() string {
	p := filepath.Join(m.data, "cases", m.id)
	a := filepath.Join(m.data, "autopilot")
	if exists(filepath.Join(a, "STOP")) || exists(filepath.Join(p, "relay", "STOP")) {
		return "stopped"
	}
	if exists(filepath.Join(a, "holds", m.id+".json")) || exists(m.state+".hold") {
		return "held"
	}
	var control struct {
		State        string
		Request      string `json:"request_id"`
		Confirmation *struct{ At time.Time }
	}
	raw, err := os.ReadFile(filepath.Join(p, ".editing", "work-control.json"))
	if err != nil || json.Unmarshal(raw, &control) != nil || control.State != "active" || control.Request == "" || control.Confirmation == nil || control.Confirmation.At.IsZero() {
		return "case_blocked"
	}
	if _, e := os.Stat(filepath.Join(p, "TASK.json")); e != nil {
		return "missing_case"
	}
	cfg, e := os.ReadFile(m.config)
	if e != nil {
		return "missing_automation"
	}
	var status, thread []string
	for _, line := range strings.Split(string(cfg), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch strings.TrimSpace(k) {
		case "status":
			status = append(status, strings.TrimSpace(v))
		case "target_thread_id":
			thread = append(thread, strings.TrimSpace(v))
		}
	}
	if len(status) != 1 || status[0] != "\"ACTIVE\"" {
		return "paused"
	}
	if len(thread) != 1 || thread[0] != "\""+m.thread+"\"" {
		return "wrong_thread"
	}
	return ""
}
func stamp(path string) time.Time {
	f, e := os.Stat(path)
	if e != nil || !f.Mode().IsRegular() {
		return time.Time{}
	}
	return f.ModTime()
}
func (m monitor) sample(now time.Time, watch time.Time) string {
	if s := m.gate(); s != "" {
		return s
	}
	worker := stamp(m.state + ".pulse")
	if worker.IsZero() {
		return "no_heartbeat"
	}
	return autopilot.Observe(now, worker, watch, false, false)
}
func record(path, status string) error {
	f, e := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	_, e = fmt.Fprintln(f, time.Now().UTC().Format(time.RFC3339Nano), status)
	if err := f.Close(); e == nil {
		e = err
	}
	return e
}
func alert(status string) (uintptr, error) {
	proc := syscall.NewLazyDLL("user32.dll").NewProc("MessageBoxTimeoutW")
	if e := proc.Find(); e != nil {
		return 0, e
	}
	msg, _ := syscall.UTF16PtrFromString("ai-org Codex: " + status + "\nCheck progress and holds before resuming.")
	title, _ := syscall.UTF16PtrFromString("ai-org")
	r, _, err := proc.Call(0, uintptr(unsafe.Pointer(msg)), uintptr(unsafe.Pointer(title)), 0x40030, 0, 15000)
	if r == 0 {
		return 0, err
	}
	return r, nil
}

// The host result does not identify who saw the dialog. Only the OK
// button code is distinguished. Timeouts and other returns are unconfirmed.
func (m monitor) tickDialog(show func(string) (uintptr, error)) error {
	return m.tickWith(func(s string) error {
		code, e := show(s)
		if e != nil {
			return e
		}
		if code == 0 {
			return fmt.Errorf("no dialog result")
		}
		event := "dialog_unconfirmed"
		if code == 1 {
			event = "dialog_ok"
		}
		return record(m.state+".events", event)
	})
}
func (m monitor) tick() error {
	return m.tickDialog(alert)
}
func (m monitor) tickWith(send func(string) error) error {
	prior := stamp(m.state + ".watch")
	now := time.Now()
	// Preserve a missing observation so tick and check agree.
	s := m.sample(now, prior)
	if e := record(m.state+".events", s); e != nil {
		return e
	}
	// Keep the previous observation until delivery succeeds. In particular,
	// a failed notification about the watcher itself must remain retryable.
	if e := m.deliver(s, now, send); e != nil {
		if logErr := record(m.state+".events", "delivery_failed"); logErr != nil {
			return logErr
		}
		return e
	}
	return os.WriteFile(m.state+".watch", []byte(s), 0600)
}
func (m monitor) deliver(s string, now time.Time, send func(string) error) error {
	if send == nil {
		return fmt.Errorf("missing delivery function")
	}
	if s == "healthy" {
		return os.WriteFile(m.state+".alarm", nil, 0600)
	}
	if strings.HasSuffix(s, "_notify") || s == "no_heartbeat" || s == "invalid_clock_or_missing" || s == "missing_automation" || s == "wrong_thread" || s == "missing_case" {
		b, _ := os.ReadFile(m.state + ".alarm")
		age := now.Sub(stamp(m.state + ".alarm"))
		if string(b) != s || age < 0 || age >= 10*time.Minute {
			if e := send(s); e != nil {
				return e
			}
			return os.WriteFile(m.state+".alarm", []byte(s), 0600)
		}
	}
	return nil
}
func (m monitor) run(mode string) error {
	switch mode {
	case "check":
		fmt.Println(m.sample(time.Now(), stamp(m.state+".watch")))
		return nil
	case "pulse":
		if s := m.gate(); s != "" {
			return fmt.Errorf("blocked: %s", s)
		}
		last := stamp(m.state + ".watch")
		worker := stamp(m.state + ".pulse")
		now := time.Now()
		if last.IsZero() || last.After(now) || now.Sub(last) >= 3*time.Minute || worker.After(now) {
			return fmt.Errorf("watch stale or missing, or clock invalid")
		}
		return os.WriteFile(m.state+".pulse", []byte(now.UTC().Format(time.RFC3339Nano)), 0600)
	case "watch":
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		wake := syscall.NewLazyDLL("kernel32.dll").NewProc("SetThreadExecutionState")
		if m.gate() == "" {
			wake.Call(0x80000001)
			defer wake.Call(0x80000000)
		}
		timer := time.NewTimer(autopilot.PulseEvery)
		defer timer.Stop()
		if err := m.tick(); err != nil {
			return err
		}
		<-timer.C
		return m.tick()
	default:
		return fmt.Errorf("unknown mode")
	}
}
func main() {
	if len(os.Args) != 7 || !regexp.MustCompile("^case-[0-9a-f]{32}$").MatchString(os.Args[5]) || !regexp.MustCompile("^[0-9a-f-]{36}$").MatchString(os.Args[6]) {
		os.Exit(2)
	}
	m := monitor{os.Args[2], os.Args[3], os.Args[4], os.Args[5], os.Args[6]}
	if err := m.run(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
