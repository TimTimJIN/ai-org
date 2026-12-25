package main

import (
	"ai-org/native/extensions/autopilot"
	"ai-org/native/extensions/dev"
	"ai-org/native/extensions/mcp"
	"context"
	"errors"
	"flag"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// modelLimit is beyond every limit of the server's own, which end a call first.
const modelLimit = 3 * time.Hour

const screenLimit = 90 * time.Second

// mcpCommand runs the server for requests from outside, and what only the owner
// does at this PC: approve one request, and register the authenticator.
func mcpCommand(args []string, in *os.File, out io.Writer) error {
	usage := errors.New("mcp serve | approve | enrol --config <MCPの設定ファイル>")
	if len(args) == 0 || args[0] != "serve" && args[0] != "approve" && args[0] != "enrol" {
		return usage
	}
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	config := fs.String("config", "", "")
	if fs.Parse(args[1:]) != nil || fs.NArg() != 0 || !filepath.IsAbs(*config) {
		return usage
	}
	if os.Getenv("AI_ORG_AUTOPILOT_RUN") != "" {
		return errors.New("自動運転の実行の中からは使えません（利用者が行います）。")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if args[0] == "serve" {
		return mcp.ServeRemote(ctx, *config, engines().Work)
	}
	// Most agents run commands without a console. This stops a mistake, not a
	// program that means to approve for the owner.
	var mode uint32
	if syscall.GetConsoleMode(syscall.Handle(in.Fd()), &mode) != nil {
		return errors.New("利用者本人がターミナルで実行してください。")
	}
	if args[0] == "approve" {
		return mcp.Console(ctx, *config, in, out)
	}
	if err := mcp.Enrol(ctx, *config, openBrowser); err != nil {
		return err
	}
	_, err := io.WriteString(out, "認証アプリを登録しました。\n")
	return err
}

// engines are everything an approved request can reach.
func engines() mcp.Engines {
	return mcp.Engines{Page: mcp.FetchPage, App: mcp.Desktop{Run: screenStep}.Ask, Models: mcp.Models{
		Path: autopilot.Executable,
		Token: func() string {
			c, err := userToken()
			if err != nil {
				return ""
			}
			s, _ := c.read()
			return s.Token
		},
		Run: func(ctx context.Context, dir string, argv, env []string, input string, out, problems io.Writer) error {
			return dev.RunTool(ctx, dir, argv, env, input, out, problems, modelLimit)
		},
	}}
}

// screenStep runs one step on a screen. It is outside the process tree that
// ends with a job, because the step may start the chat app for the user.
func screenStep(dir string, argv []string, input string) ([]byte, error) {
	const noWindow = 0x08000000
	ctx, cancel := context.WithTimeout(context.Background(), screenLimit)
	defer cancel()
	c := exec.CommandContext(ctx, argv[0], argv[1:]...)
	c.Dir, c.Stdin = dir, strings.NewReader(input)
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: noWindow}
	c.WaitDelay = time.Second // A started app may hold the output open.
	out, err := c.Output()
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil // The step itself ended well.
	}
	return out, err
}

func openBrowser(url string) error {
	return exec.Command(filepath.Join(os.Getenv("SYSTEMROOT"), "System32", "rundll32.exe"), "url.dll,FileProtocolHandler", url).Run()
}
