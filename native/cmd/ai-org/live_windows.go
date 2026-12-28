package main

import (
	"ai-org/native/extensions/autopilot"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"
)

// The scheduler starts windowProgram, which has no console window. Agents call
// consoleProgram: their shells neither wait for the other nor show its output.
const (
	windowProgram  = "ai-orgw.exe"
	consoleProgram = "ai-org.exe"
)

func sibling(self, name string) (string, error) {
	path := filepath.Join(filepath.Dir(self), name)
	if st, err := os.Lstat(path); err != nil || !st.Mode().IsRegular() {
		return "", errors.New(name + " が " + filepath.Dir(self) + " にありません。")
	}
	return path, nil
}

var errRelayHeld = errors.New("自動運転の中継が止まりました：blocked")

// The journal, monitor and reservation each join their own errors. Only a
// single path to the relay's hold is safe. errors.Is also matches mixed errors.
func onlyRelayHeld(err error) bool {
	for err != errRelayHeld {
		group, ok := err.(interface{ Unwrap() []error })
		if !ok {
			return false
		}
		children := group.Unwrap()
		if len(children) != 1 {
			return false
		}
		err = children[0]
	}
	return true
}

// tickLog runs turns of the scheduler and records each. The next case follows at
// once instead of waiting for the next start by the scheduler. A case runs only
// once per start, so that people can look at its result before it runs again.
// What may run is up to the schedule, the limits, the stops and the holds, which
// people manage and which every turn reads again.
func tickLog() error {
	if os.Getenv("AI_ORG_AUTOPILOT_RUN") != "" {
		return errors.New("自動運転の中から次の自動運転は始められません。")
	}
	cases, err := dataRoot()
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(filepath.Join(filepath.Dir(cases), "autopilot"))
	if err != nil {
		return err
	}
	defer root.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return runTurns(ctx, func(done ...string) (autopilot.Decision, error) {
		return liveTurn(ctx, root, cases, done...)
	}, func(d autopilot.Decision, err error) error { return logTurn(root, d, err) })
}

func runTurns(ctx context.Context, next func(...string) (autopilot.Decision, error), log func(autopilot.Decision, error) error) error {
	var failed error
	var done []string
	for {
		d, err := next(done...)
		if len(done) != 0 && err == nil && d.Action == "none" {
			return failed // The next start records why nothing is left.
		}
		if d.Action == "ran" && d.Why == "blocked" && !onlyRelayHeld(err) {
			d.Why = "hold_failed"
			if err == nil {
				err = errors.New("保留の完了を確認できません：" + d.Case)
			}
		}
		failed = errors.Join(failed, err)
		if e := log(d, err); e != nil {
			return errors.Join(failed, e)
		}
		// A blocked case is on hold now, which does not concern the others. After
		// any other failure the scheduler waits as before.
		if ctx.Err() != nil || d.Action != "ran" || err != nil && !onlyRelayHeld(err) {
			return failed
		}
		done = append(done, d.Case)
	}
}

func logTurn(root *os.Root, d autopilot.Decision, err error) error {
	row := map[string]any{"at": time.Now().Format("2006-01-02T15:04:05"), "action": d.Action}
	if d.Why != "" {
		row["why"] = d.Why
	}
	if d.Until != "" {
		row["until"] = d.Until
	}
	if d.Case != "" {
		row["case"], row["mode"], row["minutes"] = d.Case, d.Mode, d.Minutes
	}
	if len(d.Skipped) != 0 {
		row["skipped"] = d.Skipped
	}
	if err != nil {
		row["error"] = err.Error()
		if d.Action == "" {
			row["action"] = "error"
		}
	}
	return appendLog(root, row)
}

func liveTurn(ctx context.Context, root *os.Root, cases string, done ...string) (autopilot.Decision, error) {
	self, err := os.Executable()
	if err != nil {
		return autopilot.Decision{}, err
	}
	if strings.EqualFold(filepath.Base(self), windowProgram) {
		if self, err = sibling(self, consoleProgram); err != nil {
			return autopilot.Decision{}, err
		}
	}
	permit := func(string, string, int) bool { return ctx.Err() == nil }
	return turn(ctx, root, cases, permit, relaySink(root, cases, []string{self, "relay"}), done...)
}

func appendLog(root *os.Root, row map[string]any) error {
	b, err := json.Marshal(row)
	if err != nil {
		return err
	}
	f, err := root.OpenFile("tick.log", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	return errors.Join(err, f.Close())
}

// relayRun starts models, so only the process that holds the reservation of the
// scheduler may call it. An agent inherits the environment but is not started
// by that process.
func relayRun(args []string, out io.Writer) error {
	cases, err := dataRoot()
	if err != nil {
		return err
	}
	run := os.Getenv("AI_ORG_AUTOPILOT_RUN")
	folder := filepath.Join(filepath.Dir(cases), "autopilot")
	id, err := autopilot.Reserved(folder, run, os.Getppid())
	if err != nil {
		return errors.New("中継は自動運転の予約からだけ始められます。")
	}
	value := func(name string) string {
		for i := range len(args) - 1 {
			if args[i] == name {
				return args[i+1]
			}
		}
		return ""
	}
	if value("--case") != id || !strings.EqualFold(value("--result-file"), filepath.Join(folder, "results", run+".json")) {
		return errors.New("中継の案件または結果の場所が予約と違います。")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return relayProgram(ctx, args, out)
}
