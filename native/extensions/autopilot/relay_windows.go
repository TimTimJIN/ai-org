package autopilot

import (
	"ai-org/native/extensions/relay"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"time"
)

// RelayStep has no default transports. The caller must own the case relay
// and check its permissions even while its own PENDING receipt is present.
type RelayStep struct {
	Implementer   string
	MaxInputChars int
	Permit        func(Invocation) bool
	Codex, Claude relay.Send
}

// ExecuteRelay runs one explicitly selected queue step. It never starts a
// scheduler or retries a delivery. A failed call leaves recovery to the owner.
func (h QueueHost) ExecuteRelay(ctx context.Context, s RelayStep) (Position, error) {
	if h.Run != nil || h.Cases == nil || !caseID.MatchString(h.Case) || s.Permit == nil || s.Codex == nil || s.Claude == nil || s.MaxInputChars < 1 || (s.Implementer != "codex" && s.Implementer != "claude-code") {
		return Position{}, ErrBlocked
	}
	dir, err := h.Cases.OpenRoot(h.Case + "/relay")
	if err != nil {
		return Position{}, ErrBlocked
	}
	defer dir.Close()
	if present(dir, "STOP") || present(dir, "PENDING") {
		return Position{}, ErrBlocked
	}
	h.Run = func(ctx context.Context, job Invocation) (string, error) {
		allowed := func() bool {
			return ctx.Err() == nil && s.Permit(job) && job.permit() && !present(dir, "STOP") && ctx.Err() == nil
		}
		if !allowed() {
			return "", ErrBlocked
		}
		send := func(endpoint relay.Send) relay.Send {
			return func(parent context.Context, target relay.Target, prompt string) (string, error) {
				if !allowed() {
					return "", ErrBlocked
				}
				turn, cancel := context.WithTimeout(parent, time.Duration(job.TurnMinutes)*time.Minute)
				defer cancel()
				reply, err := endpoint(turn, target, prompt)
				if err != nil || turn.Err() != nil || !allowed() {
					return "", ErrBlocked
				}
				return reply, nil
			}
		}
		options := relay.Options{Implementer: s.Implementer, MaxInputChars: s.MaxInputChars, MaxReviews: job.MaxReviews}
		result, err := relay.Run(ctx, dir, options, job.Task, map[string]relay.Send{"codex": send(s.Codex), "claude-code": send(s.Claude)})
		if err != nil || !result.Approved || !allowed() || present(dir, "PENDING") {
			return "", ErrBlocked
		}
		var nonce [16]byte
		if _, err = rand.Read(nonce[:]); err != nil {
			return "", ErrBlocked
		}
		receipt := hex.EncodeToString(nonce[:])
		row, err := json.Marshal(map[string]string{"kind": "done", "outcome": "done", "run_id": receipt})
		if err != nil {
			return "", ErrBlocked
		}
		if _, err = exclusiveRecord(h.Root, "results/"+job.Run+".json", row); err != nil {
			return "", ErrBlocked
		}
		return receipt, nil
	}
	return h.Execute(ctx)
}
