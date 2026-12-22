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
	data := filepath.Dir(cases)
	root, err := os.OpenRoot(filepath.Join(data, "autopilot"))
	if err != nil {
		return err
	}
	defer root.Close()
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
		return e == nil && status.State == "active" && !status.Needs && status.Owner == nil && dev.MatchesCase(dir, id, data)
	})
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(decision)
}
