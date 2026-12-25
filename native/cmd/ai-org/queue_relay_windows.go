package main

import (
	"ai-org/native/extensions/autopilot"
	"ai-org/native/extensions/relay"
	"context"
	"os"
	"time"
)

// RelayStep has no default transports. The caller must own the case relay
// and check its permissions even while its own PENDING receipt is present.
type RelayStep struct {
	Implementer   string
	MaxInputChars int
	Permit        func(autopilot.Invocation) bool
	Codex, Claude relay.Send
}

func executeRelay(ctx context.Context, h autopilot.QueueHost, s RelayStep) (autopilot.Position, error) {
	if s.Codex == nil || s.Claude == nil || s.MaxInputChars < 1 || (s.Implementer != "codex" && s.Implementer != "claude-code") {
		return autopilot.Position{}, autopilot.ErrBlocked
	}
	return h.ExecuteRelay(ctx, s.Permit, func(ctx context.Context, dir *os.Root, job autopilot.Invocation, allowed func() bool) error {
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
