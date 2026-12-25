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

// tickLog runs one turn of the scheduler and records it. What may run is up to
// the schedule, the limits, the stops and the holds, which people manage.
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
	d, err := liveTurn(ctx, root, cases)
	row := map[string]any{"at": time.Now().Format("2006-01-02T15:04:05"), "action": d.Action}
	if d.Why != "" {
		row["why"] = d.Why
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
	return errors.Join(err, appendLog(root, row))
}

func liveTurn(ctx context.Context, root *os.Root, cases string) (autopilot.Decision, error) {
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
	return turn(ctx, root, cases, permit, relaySink(root, cases, []string{self, "relay"}))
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
	b, err := os.ReadFile(filepath.Join(folder, "LOCK"))
	var lock struct {
		Run  string `json:"run_id"`
		PID  int
		Case string
	}
	if err != nil || json.Unmarshal(b, &lock) != nil || run == "" || lock.Run != run || lock.PID != os.Getppid() || lock.Case == "" {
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
	if value("--case") != lock.Case || !strings.EqualFold(value("--result-file"), filepath.Join(folder, "results", run+".json")) {
		return errors.New("中継の案件または結果の場所が予約と違います。")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return relayProgram(ctx, args, out)
}
