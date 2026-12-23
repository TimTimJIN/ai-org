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
	"strconv"
	"time"
)

func autopilotCommand(args []string, out io.Writer) error {
	if len(args) == 4 && (args[0] == "queue-pending" || args[0] == "queue-verify" || args[0] == "queue-begin") {
		cases, err := dataRoot()
		if err != nil {
			return err
		}
		root, err := os.OpenRoot(filepath.Join(filepath.Dir(cases), "autopilot"))
		if err != nil {
			return err
		}
		defer root.Close()
		var preview struct {
			autopilot.Plan
			Git string
		}
		if json.Unmarshal([]byte(args[3]), &preview) != nil || preview.Git == "" {
			return autopilot.ErrBlocked
		}
		operation := autopilot.SavePending
		if args[0] == "queue-verify" {
			operation = autopilot.VerifyPending
		} else if args[0] == "queue-begin" {
			operation = autopilot.BeginPending
		}
		pos, err := operation(root, args[1], args[2], os.Getppid(), preview.Plan, time.Now, func(dir string) bool {
			if !dev.MatchesCase(dir, args[1], filepath.Dir(cases)) {
				return false
			}
			git, e := dev.ReadLaunchState(dir)
			return e == nil && git.Fingerprint() == preview.Git && caseAvailable(cases, args[1])
		})
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(pos)
	}
	if len(args) == 8 && (args[0] == "queue-confirm" || args[0] == "queue-save") {
		cases, err := dataRoot()
		if err != nil {
			return err
		}
		root, err := os.OpenRoot(filepath.Join(filepath.Dir(cases), "autopilot"))
		if err != nil {
			return err
		}
		defer root.Close()
		index, err := strconv.Atoi(args[6])
		if err != nil {
			return autopilot.ErrBlocked
		}
		exit, err := strconv.Atoi(args[7])
		if err != nil {
			return autopilot.ErrBlocked
		}
		c := autopilot.Completion{Case: args[1], Run: args[2], Relay: args[3], Step: args[4], Digest: args[5], Index: index, Exit: &exit}
		available := func() bool { return caseAvailable(cases, c.Case) }
		var position autopilot.Position
		if args[0] == "queue-save" {
			position, err = autopilot.SaveCompletion(root, c, os.Getppid(), available)
		} else {
			position, err = autopilot.CompletedCursor(root, c)
			if err == nil && !available() {
				return autopilot.ErrBlocked
			}
		}
		if err != nil {
			return autopilot.ErrBlocked
		}
		return json.NewEncoder(out).Encode(position)
	}
	if len(args) == 2 && args[0] == "status" {
		cases, err := dataRoot()
		if err != nil {
			return err
		}
		root, err := os.OpenRoot(filepath.Join(filepath.Dir(cases), "autopilot"))
		if err != nil {
			return err
		}
		defer root.Close()
		c, err := autopilot.ObserveControls(root, args[1])
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(struct {
			autopilot.Controls
			Unavailable bool `json:"case_unavailable"`
		}{c, !caseAvailable(cases, args[1])})
	}
	if (len(args) == 2 || len(args) == 3) && args[0] == "queue-plan" || len(args) == 2 && args[0] == "queue-health" {
		cases, err := dataRoot()
		if err != nil {
			return err
		}
		root, err := os.OpenRoot(filepath.Join(filepath.Dir(cases), "autopilot"))
		if err != nil {
			return err
		}
		defer root.Close()
		if args[0] == "queue-health" {
			return json.NewEncoder(out).Encode(autopilot.Health(root, args[1], time.Now()))
		}
		id, owner := args[1], ""
		if len(args) == 3 {
			owner = args[2]
		}
		plan, err := autopilot.Inspect(root, id, time.Now())
		if err != nil {
			return err
		}
		var fingerprint string
		if plan.State == "ready" {
			if !autopilot.LockedBy(root, id, owner) {
				plan.State = "locked"
			} else if !caseAvailable(cases, id) || !dev.MatchesCase(plan.Project, id, filepath.Dir(cases)) {
				plan.State = "blocked"
			} else if git, e := dev.ReadLaunchState(plan.Project); e != nil {
				plan.State = "git_changed"
			} else {
				fingerprint = git.Fingerprint()
			}
		}
		return json.NewEncoder(out).Encode(struct {
			autopilot.Plan
			Git string `json:"git"`
		}{plan, fingerprint})
	}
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

func caseAvailable(cases, id string) bool {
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
	return e == nil && status.State == "active" && !status.Needs && status.Owner == nil
}

// The caller keeps root open through Confirm. Observe never acquires editing rights.
func selectCandidate(root *os.Root, cases string) (autopilot.Decision, func() error, error) {
	var state dev.LaunchState
	decision, err := autopilot.Preview(root, time.Now(), func(id, dir string) bool {
		if !caseAvailable(cases, id) || !dev.MatchesCase(dir, id, filepath.Dir(cases)) {
			return false
		}
		var e error
		state, e = dev.ReadLaunchState(dir)
		return e == nil
	})
	return decision, func() error {
		if e := state.Recheck(); e != nil {
			return e
		}
		if !caseAvailable(cases, decision.Case) || autopilot.Blocked(root, decision.Case) {
			return autopilot.ErrBlocked
		}
		return nil
	}, err
}
