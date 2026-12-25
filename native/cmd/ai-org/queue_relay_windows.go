package main

import (
	"ai-org/native/extensions/autopilot"
	"ai-org/native/extensions/dev"
	"ai-org/native/extensions/relay"
	"context"
	"os"
	"path/filepath"
	"time"
)

// RelayStep has no default transports. The host owns the case relay
// lock. Permit checks case permissions before and during the reservation.
type RelayStep struct {
	// Selected is the exact queue revision and cursor approved for this step.
	Selected      autopilot.Position
	Implementer   string
	MaxInputChars int
	Permit        func(autopilot.Invocation) bool
	Codex, Claude relay.Send
}

func executeRelay(ctx context.Context, h autopilot.QueueHost, s RelayStep) (autopilot.Position, error) {
	if s.Codex == nil || s.Claude == nil || s.MaxInputChars < 1 || (s.Implementer != "codex" && s.Implementer != "claude-code") {
		return autopilot.Position{}, autopilot.ErrBlocked
	}
	return h.ExecuteRelay(ctx, s.Selected, s.Permit, func(ctx context.Context, dir *os.Root, job autopilot.Invocation, allowed func() bool) error {
		send := func(endpoint relay.Send) relay.Send {
			return func(parent context.Context, target relay.Target, prompt string) (string, error) {
				if !allowed() {
					return "", autopilot.ErrBlocked
				}
				turn, cancel := context.WithTimeout(parent, time.Duration(job.TurnMinutes)*time.Minute)
				defer cancel()
				reply, err := endpoint(turn, target, prompt)
				if err != nil || turn.Err() != nil || !allowed() {
					return "", autopilot.ErrBlocked
				}
				return reply, nil
			}
		}
		options := relay.Options{Implementer: s.Implementer, MaxInputChars: s.MaxInputChars, MaxReviews: job.MaxReviews}
		result, err := relay.Run(ctx, dir, options, job.Task, map[string]relay.Send{"codex": send(s.Codex), "claude-code": send(s.Claude)})

		if err != nil || !result.Approved {
			return autopilot.ErrBlocked
		}
		return nil
	})
}

// Bind an explicitly selected, clean checkout. A changed checkout requires
// fresh selection. The caller still authorizes each turn; a queue entry alone
// is never permission to send. ExecuteRelay owns RUNNING during delivery.
func bindQueueRelay(h autopilot.QueueHost, step RelayStep, project, fingerprint string) (autopilot.QueueHost, RelayStep, error) {
	blocked := func() (autopilot.QueueHost, RelayStep, error) {
		return autopilot.QueueHost{}, RelayStep{}, autopilot.ErrBlocked
	}
	if h.Now == nil || h.Cases == nil || h.Root == nil || h.Ready != nil || h.Run != nil || step.Permit == nil || fingerprint == "" {
		return blocked()
	}
	cases := h.Cases.Name()
	data := filepath.Dir(cases)
	if cases != filepath.Join(data, "cases") || h.Root.Name() != filepath.Join(data, "autopilot") || !caseAvailable(cases, h.Case) || !dev.MatchesCase(project, h.Case, data) {
		return blocked()
	}
	plan, err := autopilot.Inspect(h.Root, h.Case, h.Now())
	if err != nil || plan.State != "ready" || plan.Project != project || step.Selected != (autopilot.Position{Digest: plan.Digest, Next: plan.Next}) {
		return blocked()
	}
	state, err := dev.ReadLaunchState(project)
	if err != nil || state.Fingerprint() != fingerprint {
		return blocked()
	}
	h.Ready = func(dir string) bool {
		return dir == project && dev.MatchesCase(dir, h.Case, data) && caseAvailable(cases, h.Case)
	}
	permit := step.Permit
	step.Permit = func(j autopilot.Invocation) bool {
		return j.Case == h.Case && j.Project == project && permit(j) && dev.MatchesCase(project, h.Case, data) && state.Recheck() == nil && caseIdle(cases, h.Case)
	}
	return h, step, nil
}
