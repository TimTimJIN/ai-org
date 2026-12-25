package main

import (
	"ai-org/native/extensions/mcp"
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestMCPCommand(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.json")
	in, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	for _, args := range [][]string{nil, {"serve"}, {"other", "--config", config}, {"serve", "--config", "config.json"}, {"serve", "--config", config, "x"}, {"approve", "--code", "x", "--config", config}} {
		if err := mcpCommand(args, in, io.Discard); err == nil || !strings.HasPrefix(err.Error(), "mcp serve") {
			t.Error(args, err)
		}
	}
	for _, name := range []string{"approve", "enrol"} {
		if err := mcpCommand([]string{name, "--config", config}, in, io.Discard); err == nil || !strings.Contains(err.Error(), "ターミナル") {
			t.Error(name, err)
		}
	}
	if err := mcpCommand([]string{"serve", "--config", config}, in, io.Discard); err == nil || strings.Contains(err.Error(), "ターミナル") {
		t.Error("no setup", err)
	}
	t.Setenv("AI_ORG_AUTOPILOT_RUN", "1")
	for _, name := range []string{"serve", "approve", "enrol"} {
		if err := mcpCommand([]string{name, "--config", config}, in, io.Discard); err == nil || !strings.Contains(err.Error(), "自動運転") {
			t.Error(name, err)
		}
	}
}

func TestMCPEngines(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	e := engines()
	if e.App == nil || e.Page == nil || e.Models.Token() != "" {
		t.Error("the way to an app, a page or a sign-in")
	}
	token := "sk-ant-oat" + strings.Repeat("x", 60)
	path := filepath.Join(home, ".ai-org", "secrets", "claude-oauth.json")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"token":"`+token+`","saved_at":"2026-01-01T00:00:00"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if e.Models.Token() != token {
		t.Error("the saved sign-in")
	}
	t.Setenv("AI_ORG_RELAY_CODEX", `C:\synthetic\codex.exe`)
	if e.Models.Path("codex") != `C:\synthetic\codex.exe` {
		t.Error(e.Models.Path("codex"))
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var out, problems bytes.Buffer
	env := slices.DeleteFunc(os.Environ(), func(v string) bool { return strings.HasPrefix(v, "TEST_") })
	err = e.Models.Run(context.Background(), home, []string{exe, "-test.run=TestMCPChild", "-test.v"}, append(env, "TEST_MCP_CHILD=1"), "入力", &out, &problems)
	if err != nil || !strings.Contains(out.String(), "got:入力") {
		t.Error(err, out.String(), problems.String())
	}
	var _ mcp.Work = e.Work
	// The step on a screen: the same way in and out, but nothing is touched.
	step := func(more ...string) string {
		b, err := screenStep(home, append([]string{exe, "-test.run=TestMCPChild", "-test.v"}, more...), "入力")
		if err != nil {
			t.Error(err)
		}
		return string(b)
	}
	t.Setenv("TEST_MCP_CHILD", "1")
	if out := step(); !strings.Contains(out, "got:入力") {
		t.Error(out)
	}
	t.Setenv("TEST_MCP_CHILD", "start")
	if out := step(); !strings.Contains(out, "got:入力") {
		t.Error("held up by what it started", out)
	}
	if _, err := os.Stat(filepath.Join(home, "alive")); err == nil {
		t.Error("too early to tell")
	}
	for range 100 {
		if _, err = os.Stat(filepath.Join(home, "alive")); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		t.Error("what the step started was ended with it")
	}
	if _, err := screenStep(home, []string{filepath.Join(home, "none.exe")}, ""); err == nil {
		t.Error("no program")
	}
}

func TestMCPChild(t *testing.T) {
	if os.Getenv("TEST_MCP_CHILD") == "" {
		return // TestMCPEngines runs this one.
	}
	if mode := os.Getenv("TEST_MCP_CHILD"); mode == "app" {
		time.Sleep(3 * time.Second)
		_ = os.WriteFile("alive", nil, 0600)
		return
	} else if mode == "start" {
		exe, _ := os.Executable()
		c := exec.Command(exe, "-test.run=TestMCPChild")
		c.Env, c.Stdout = append(os.Environ(), "TEST_MCP_CHILD=app"), os.Stdout
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
	}
	b, err := io.ReadAll(os.Stdin)
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout.WriteString("got:" + string(b) + "\n")
}
