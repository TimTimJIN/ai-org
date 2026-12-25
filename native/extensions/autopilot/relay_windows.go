package autopilot

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
)

// ExecuteRelay owns the queue reservation and writes the immutable receipt.
// The caller owns the case relay lock and must check allowed on each delivery.
func (h QueueHost) ExecuteRelay(ctx context.Context, permit func(Invocation) bool, deliver func(context.Context, *os.Root, Invocation, func() bool) error) (Position, error) {
	if h.Run != nil || h.Cases == nil || !caseID.MatchString(h.Case) || permit == nil || deliver == nil {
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
			return ctx.Err() == nil && permit(job) && job.permit() && !present(dir, "STOP") && ctx.Err() == nil
		}
		if !allowed() {
			return "", ErrBlocked
		}

		if err := deliver(ctx, dir, job, allowed); err != nil || !allowed() || present(dir, "PENDING") {
			return "", ErrBlocked
		}
		var nonce [16]byte
		if _, err := rand.Read(nonce[:]); err != nil {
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
