package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

var fakeToken = "sk-ant-oat01-" + strings.Repeat("Zz9_-", 18)

func TestClaudeToken(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("AI_ORG_AUTOPILOT_RUN", "")
	c, e := userToken()
	check(t, e)
	if !strings.HasPrefix(c.path, home) {
		t.Fatal("not isolated", c.path)
	}
	do := func(ok bool, want, input string, args ...string) {
		t.Helper()
		in, e := os.CreateTemp(t.TempDir(), "in")
		check(t, e)
		defer in.Close()
		_, e = in.WriteString(input)
		check(t, e)
		_, e = in.Seek(0, 0)
		check(t, e)
		var out bytes.Buffer
		e = claudeTokenCommand(args, in, &out)
		text := out.String()
		if e != nil {
			text += e.Error()
		}
		if (e == nil) != ok || !strings.Contains(text, want) || strings.Contains(text, "Zz9") {
			t.Fatal(args, text)
		}
	}
	do(true, `"saved":false`, "", "status")
	do(false, "ありません", "", "clear")
	for _, bad := range []string{"", "\n", "hello\n", fakeToken[:60] + "\n" + fakeToken[60:], fakeToken + " x\n", "x" + fakeToken + "\n", "sk-ant-oat" + strings.Repeat("a", 401)} {
		do(false, "形ではありません", bad, "set")
	}
	for _, args := range [][]string{{}, {"set", fakeToken}, {"show"}, {fakeToken}} {
		do(false, "claude-token", fakeToken, args...)
	}
	if _, e = os.Stat(c.path); e == nil {
		t.Fatal("saved a refused value")
	}
	do(true, `"days_left":365`, "  "+fakeToken+"\r\nignored", "set")
	if s, ok := c.read(); !ok || s.Token != fakeToken {
		t.Fatal("not read back")
	}
	acl, e := exec.Command("icacls", c.path).Output()
	check(t, e)
	if bytes.Contains(acl, []byte("(I)")) || bytes.Count(acl, []byte(":(")) != 2 || !bytes.Contains(acl, []byte("SYSTEM:(F)")) {
		t.Fatal("permissions", string(acl))
	}

	t.Setenv("AI_ORG_AUTOPILOT_RUN", "run")
	do(false, "自動運転", fakeToken, "set")
	do(false, "自動運転", "", "clear")
	do(true, `"saved":true`, "", "status")
	t.Setenv("AI_ORG_AUTOPILOT_RUN", "")

	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.Local)
	for _, x := range []struct {
		age  time.Duration
		left int
		warn bool
	}{{0, 365, false}, {23 * time.Hour, 365, false}, {24 * time.Hour, 364, false}, {334 * 24 * time.Hour, 31, false}, {335 * 24 * time.Hour, 30, true}, {400 * 24 * time.Hour, -35, true}, {-time.Hour, 366, false}} {
		check(t, c.save(fakeToken, now.Add(-x.age))) // Also replaces the earlier one.
		if s := c.status(now); s["days_left"] != x.left || (s["warning"] != "") != x.warn {
			t.Error(x.age, s)
		}
	}
	for _, text := range []string{"{", "[]", `{"token":"short"}`, `{"token":"` + fakeToken + `"}` + strings.Repeat(" ", 5000)} {
		check(t, os.WriteFile(c.path, []byte(text), 0600))
		do(true, "保存し直して", "", "status")
	}
	check(t, os.WriteFile(c.path, []byte(`{"token":"`+fakeToken+`"}`), 0600))
	do(true, `"days_left":null`, "", "status")
	do(true, `"cleared":true`, "", "clear")
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(c.path), "*"))
	if len(left) != 0 {
		t.Fatal(left)
	}
}

// TestHiddenChild types into its own, invisible console.
func TestHiddenChild(t *testing.T) {
	report := os.Getenv("AI_ORG_TEST_CONSOLE")
	if report == "" {
		t.Skip("child process only")
	}
	in, e := os.OpenFile("CONIN$", os.O_RDWR, 0)
	check(t, e)
	handle := syscall.Handle(in.Fd())
	mode := func() (m uint32) {
		check(t, syscall.GetConsoleMode(handle, &m))
		return m
	}
	before := mode()
	got := make(chan string, 1)
	go func() {
		line, e := readHidden(in, "?")
		if e != nil {
			line = e.Error()
		}
		got <- line
	}()
	for i := 0; mode()&4 != 0 && i < 100; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	during := mode()
	type key struct {
		event, _           uint16
		down               int32
		repeat, code, scan uint16
		char               uint16
		control            uint32
	}
	write := syscall.NewLazyDLL("kernel32.dll").NewProc("WriteConsoleInputW")
	for _, c := range fakeToken + "\r" {
		for down := int32(1); down >= 0; down-- {
			k, n := key{event: 1, down: down, repeat: 1, char: uint16(c)}, uint32(0)
			if ok, _, e := write.Call(uintptr(handle), uintptr(unsafe.Pointer(&k)), 1, uintptr(unsafe.Pointer(&n))); ok == 0 {
				t.Fatal(e)
			}
		}
	}
	select {
	case line := <-got:
		if before&4 == 0 || during&4 != 0 || mode() != before || strings.TrimSpace(line) != fakeToken {
			t.Fatal("echo", before, during, mode(), len(line))
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no line")
	}
	check(t, os.WriteFile(report, []byte("hidden"), 0600))
}

func TestReadHidden(t *testing.T) {
	report := filepath.Join(t.TempDir(), "report")
	child := exec.Command(os.Args[0], "-test.run=^TestHiddenChild$")
	child.Env = append(os.Environ(), "AI_ORG_TEST_CONSOLE="+report)
	child.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x10} // CREATE_NEW_CONSOLE
	out, e := child.CombinedOutput()
	if b, _ := os.ReadFile(report); e != nil || string(b) != "hidden" {
		t.Fatal(e, string(out))
	}
}
