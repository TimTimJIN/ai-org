package autopilot

import (
	records "ai-org/native/internal/receipt"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
)

// ExecuteRelay owns the queue reservation and writes the immutable receipt.
// The host reserves the case relay. The transport checks allowed on every delivery.
func (h QueueHost) ExecuteRelay(ctx context.Context, selected Position, permit func(Invocation) bool, deliver func(context.Context, *os.Root, Invocation, func() bool) error) (Position, error) {
	if selected.Pending != "" || selected.Digest == "" || selected.Next < 0 || h.Run != nil || h.Cases == nil || !caseID.MatchString(h.Case) || permit == nil || deliver == nil {
		return Position{}, ErrBlocked
	}
	dir, err := h.Cases.OpenRoot(h.Case + "/relay")
	if err != nil {
		return Position{}, ErrBlocked
	}
	defer dir.Close()
	if present(dir, "RUNNING") || present(dir, "STOP") || present(dir, "PENDING") {
		return Position{}, ErrBlocked
	}
	h.Run = func(ctx context.Context, job Invocation) (receipt string, failure error) {
		if ctx.Err() != nil || !permit(job) || !job.permit() || present(dir, "STOP") || present(dir, "PENDING") {
			return "", ErrBlocked
		}
		lock, err := json.Marshal(map[string]any{"run": job.Run, "pid": os.Getpid(), "at": h.Now().Format("2006-01-02T15:04:05")})
		if err != nil {
			return "", ErrBlocked
		}
		orig, err := exclusiveRecord(dir, "RUNNING", lock)
		if err != nil {
			return "", ErrBlocked
		}
		owned := func() bool {
			st, e := dir.Lstat("RUNNING")
			if e != nil || !st.Mode().IsRegular() || !os.SameFile(orig, st) || st.Size() != int64(len(lock)) {
				return false
			}
			raw, e := read(dir, "RUNNING", "")
			return e == nil && bytes.Equal(raw, lock)
		}
		defer func() {
			if !releaseRelay(dir, orig, lock) {
				receipt, failure = "", ErrBlocked
			}
		}()
		// Keep observers read-only across both turns and receipt persistence.
		pin := records.Pin(dir, "RUNNING", orig, lock)
		if pin == nil {
			return "", ErrBlocked
		}
		defer func() {
			if pin.Close() != nil {
				receipt, failure = "", ErrBlocked
			}
		}()
		allowed := func() bool {
			return ctx.Err() == nil && permit(job) && job.permit() && owned() && !present(dir, "STOP") && ctx.Err() == nil
		}
		if !allowed() || present(dir, "PENDING") {
			return "", ErrBlocked
		}

		if err := deliver(ctx, dir, job, allowed); err != nil || !allowed() || present(dir, "PENDING") {
			return "", ErrBlocked
		}
		var nonce [16]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			return "", ErrBlocked
		}
		receipt = hex.EncodeToString(nonce[:])
		row, err := json.Marshal(map[string]string{"kind": "done", "outcome": "done", "run_id": receipt})
		if err != nil {
			return "", ErrBlocked
		}
		if _, err = exclusiveRecord(h.Root, "results/"+job.Run+".json", row); err != nil {
			return "", ErrBlocked
		}
		return receipt, nil
	}
	return h.execute(ctx, &selected)
}

func releaseRelay(dir *os.Root, original os.FileInfo, lock []byte) (ok bool) {
	return records.Release(dir, "RUNNING", original, lock)
}
