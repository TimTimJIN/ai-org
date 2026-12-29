package main

import (
	"ai-org/native/extensions/autopilot"
	"ai-org/native/extensions/dev"
	"ai-org/native/extensions/relay"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// relayProgram is the relay an unattended turn starts. relayRun decides who may
// call it.
func relayProgram(ctx context.Context, args []string, out io.Writer) error {
	f := flag.NewFlagSet("relay run", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	id, project, mode := f.String("case", "", ""), f.String("project", "", ""), f.String("mode", "cli", "")
	task, taskFile, next := f.String("task", "", ""), f.String("task-file", "", ""), f.Bool("next", false, "")
	from, reportFile, keep := f.String("review-from", "", ""), f.String("report-file", "", ""), f.Bool("keep-roles", false, "")
	rounds, reviews, chars := f.Int("rounds", 1, ""), f.Int("max-reviews", 4, ""), f.Int("max-input-chars", 50000, "")
	minutes, turn := f.Int("max-minutes", 180, ""), f.Int("turn-minutes", 60, "")
	unattended, result := f.Bool("unattended", false, ""), f.String("result-file", "", "")
	if len(args) == 0 || args[0] != "run" || f.Parse(args[1:]) != nil || f.NArg() != 0 {
		return errArguments
	}
	run, dir := "", ""
	report := func(outcome, kind, reason string) {
		if *result == "" {
			return
		}
		if r := []rune(reason); len(r) > 2000 {
			reason = string(r[:2000])
		}
		null := func(s string) any {
			if s == "" {
				return nil
			}
			return s
		}
		b, err := json.Marshal(map[string]any{"outcome": outcome, "kind": kind, "reason": reason, "at": time.Now().UTC().Format("2006-01-02T15:04:05.000000-07:00"), "run_id": null(run), "run_dir": null(dir)})
		if err == nil {
			err = os.WriteFile(*result, b, 0600)
		}
		if err != nil { // The scheduler then reads it as a crash and holds the case.
			fmt.Fprintln(out, "[ai-org relay] 結果ファイルを書けません："+err.Error())
		}
	}
	err := func() error {
		given := map[string]bool{}
		f.Visit(func(x *flag.Flag) { given[x.Name] = true })
		sources := 0
		for _, name := range []string{"task", "task-file", "next", "review-from"} {
			if given[name] {
				sources++
			}
		}
		if *mode != "cli" || sources != 1 || given["next"] && !*next || *minutes < 1 || *minutes > 1440 || *turn < 1 || *turn > 1440 {
			return errors.New("中継の引数が不正です。")
		}
		if given["review-from"] != given["report-file"] || given["review-from"] && *rounds != 1 {
			return errors.New("--review-from は --report-file と一緒に、1ラウンドのときだけ使えます。")
		}
		text := *task
		if *next {
			text = relay.NextTask
		} else if given["task-file"] {
			b, err := os.ReadFile(*taskFile)
			if err != nil {
				return err
			}
			text = string(bytes.TrimPrefix(b, []byte("\ufeff")))
		}
		done := ""
		if given["review-from"] {
			b, err := os.ReadFile(*reportFile)
			if err != nil {
				return err
			}
			if done = strings.TrimSpace(string(bytes.TrimPrefix(b, []byte("\ufeff")))); done == "" {
				return errors.New("実装の報告が空です。")
			}
		}
		cases, err := dataRoot()
		if err != nil {
			return err
		}
		folder, err := filepath.Abs(*project)
		if err != nil || *project == "" {
			return errors.New("作業フォルダーを指定してください。")
		}
		if st, err := os.Stat(folder); err != nil || !st.IsDir() {
			return errors.New("作業フォルダーがありません。")
		}
		base := ""
		if given["review-from"] {
			if base, err = dev.ReviewBase(folder, *from); err != nil {
				return err
			}
		}
		if err = os.MkdirAll(relay.TokenFolder(), 0700); err != nil {
			return err
		}
		self, err := os.Executable()
		if err != nil {
			return err
		}
		sides := map[string]*relay.CLI{}
		for side, name := range map[string]string{"claude-code": "claude", "codex": "codex"} {
			program := autopilot.Executable(name)
			if program == "" {
				return errors.New(name + " の実行ファイルが見つかりません。アプリを入れるか、環境変数で場所を指定してください。")
			}
			writable := []string{folder, filepath.Join(cases, *id)}
			if name != "codex" {
				writable = append(writable, relay.TokenFolder())
			}
			sides[side] = &relay.CLI{Side: side, Program: program, Project: folder, Unattended: *unattended,
				Writable: writable, Status: shellCommand("Claude Code", self) + " status",
				Run: func(ctx context.Context, dir string, argv, env []string, input string, out, problems io.Writer) error {
					// The relay's own limit comes first and names the reason.
					return dev.RunTool(ctx, dir, argv, env, input, out, problems, time.Duration(*turn)*time.Minute+time.Minute)
				},
				Exited: func(err error) bool { var code dev.ExitError; return errors.As(err, &code) }}
		}
		tool := func(agent string) string { return shellCommand(agent, self) }
		p := &relay.Program{Cases: cases, Case: *id, Project: folder, Sides: sides, Rounds: *rounds, MaxReviews: *reviews, MaxInputChars: *chars,
			Limit: time.Duration(*minutes) * time.Minute, Turn: time.Duration(*turn) * time.Minute, Tool: tool, Out: out,
			Base: base, Report: done, KeepRoles: *keep,
			Changed: func() error { _, err := dev.ReviewBase(folder, base); return err },
			Finish: func(agent string) string {
				if _, err := os.Stat(filepath.Join(folder, ".ai-org.json")); err == nil {
					return tool(agent) + ` dev finish --project "` + folder + `"`
				}
				return tool(agent) + " finish --case " + *id
			},
			Head: func() string {
				if head, err := dev.Head(folder); err == nil && head != "" {
					return head
				}
				return "HEAD"
			},
			Codex: &relay.Custody{
				Claim: func(agent, token string) error {
					return sessionCommand([]string{"start", "--case", *id, "--agent", agent, "--token-file", token}, io.Discard)
				},
				Commit: func(ctx context.Context, run, token string, stop func() error) error {
					return relayCommit(ctx, *id, folder, run, token, stop)
				},
				Release: func(token string) error {
					return sessionCommand([]string{"finish", "--case", *id, "--token-file", token, "--status-unchanged"}, io.Discard)
				},
			},
			Started: func(r, d string) {
				run, dir = r, d
				report("started", "", "")
				fmt.Fprintf(out, "[ai-org relay] 開始：%s　記録：%s\n", r, d)
			}}
		return p.Run(ctx, text)
	}()
	if err != nil {
		report("stopped", relay.Classify(err), err.Error())
		return err
	}
	report("done", "done", "")
	fmt.Fprintln(out, "[ai-org relay] 終了しました。記録："+dir)
	return nil
}

// shellCommand names a program so that the shell of the agent runs it. Claude
// Code uses Bash and Codex PowerShell, where a quoted path is only a string.
func shellCommand(agent, program string) string {
	path := filepath.ToSlash(program)
	if !strings.ContainsAny(path, " '\"$`&;(){}[]!,@#%^=~") {
		return path
	}
	if strings.HasPrefix(agent, "Codex") {
		return `& '` + strings.ReplaceAll(path, "'", "''") + `'`
	}
	return `'` + strings.ReplaceAll(path, "'", `'\''`) + `'`
}

// relayStopCommand is for people. A relay or a scheduled turn cannot lift a stop.
func relayStopCommand(args []string, out io.Writer) error {
	if len(args) != 3 || args[1] != "--case" {
		return errArguments
	}
	stop := args[0] == "stop"
	if !stop && os.Getenv("AI_ORG_AUTOPILOT_RUN") != "" {
		return errors.New("自動運転の中からは停止を解除できません。")
	}
	cases, err := dataRoot()
	if err != nil {
		return err
	}
	if err = relay.SetStop(cases, args[2], stop); err != nil {
		return err
	}
	text := "停止ファイルを消しました。"
	if stop {
		text = "停止ファイルを置きました。中継は次の確認（数秒以内）で止まります。"
	}
	_, err = fmt.Fprintln(out, "[ai-org relay] "+text)
	return err
}
