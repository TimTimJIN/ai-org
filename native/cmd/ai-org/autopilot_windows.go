package main

import (
	"ai-org/native/extensions/autopilot"
	"ai-org/native/extensions/dev"
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"time"
)

func autopilotCommand(args []string, out io.Writer) error {
	if (len(args) == 1 || len(args) == 2 && args[1] == "--live") && args[0] == "doctor" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		report, err := autopilot.Doctor(ctx, len(args) == 2)
		if err != nil {
			return err
		}
		if err = json.NewEncoder(out).Encode(report); err != nil {
			return err
		}
		for _, d := range report {
			if !d.Installed || d.Read != nil && !*d.Read {
				return errors.New("diagnostic failed")
			}
		}
		return nil
	}
	if len(args) != 2 || args[0] != "tick" || args[1] != "--dry-run" {
		return errors.New("autopilot tick --dry-run only")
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
	decision, recheck, err := selectCandidate(root, cases)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(autopilot.Confirm(decision, recheck))
}

// selectCandidate also returns the Git check to repeat immediately before launch.
func selectCandidate(root *os.Root, cases string) (autopilot.Decision, func() error, error) {
	data := filepath.Dir(cases)
	var state dev.LaunchState
	decision, err := autopilot.Preview(root, time.Now(), func(id, dir string) bool {
		store, e := casestore.Open(cases, id)
		if e != nil {
			return false
		}
		defer store.Close()
		for _, name := range []string{"relay/STOP", "relay/RUNNING", "relay/PENDING"} {
			if _, e := store.Read(name); !errors.Is(e, os.ErrNotExist) {
				return false
			}
		}
		status, e := editing.New(store).Observe()
		if e != nil || status.State != "active" || status.Needs || status.Owner != nil || !dev.MatchesCase(dir, id, data) {
			return false
		}
		state, e = dev.ReadLaunchState(dir)
		return e == nil
	})
	return decision, func() error { return state.Recheck() }, err
}
