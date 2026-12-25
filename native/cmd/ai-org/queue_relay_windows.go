package main

import (
	"ai-org/native/extensions/autopilot"
	"ai-org/native/extensions/dev"
	"ai-org/native/extensions/relay"
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
	"context"
	"crypto/ed25519"
	"errors"
	"io"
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

// Only observe stop conditions here. The caller retains all authorization
// checks on its own goroutine, including those that probe the checkout.
func relayInterrupted(h autopilot.QueueHost, dir *os.Root) bool {
	controls, err := autopilot.ObserveControls(h.Root, h.Case)
	if err != nil || controls.Stopped || controls.Held || controls.Continuous || !controls.Locked {
		return true
	}
	if _, err = dir.Lstat("STOP"); !errors.Is(err, os.ErrNotExist) {
		return true
	}
	store, err := casestore.Open(h.Cases.Name(), h.Case)
	if err != nil {
		return true
	}
	defer store.Close()
	status, err := editing.New(store).Observe()
	return err != nil || status.State != "active" || status.Needs
}

// Cancellation is cooperative. Do not release the reservation while the
// transport is still running, even when it ignores cancellation.
func watchDelivery(ctx context.Context, cancel context.CancelFunc, h autopilot.QueueHost, dir *os.Root) func() {
	watch, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-watch.Done():
				return
			case <-ticker.C:
				if relayInterrupted(h, dir) {
					cancel()
					return
				}
			}
		}
	}()
	return func() { stop(); <-done }
}

func executeRelay(ctx context.Context, h autopilot.QueueHost, s RelayStep) (autopilot.Position, error) {
	if s.Codex == nil || s.Claude == nil || s.MaxInputChars < 1 || (s.Implementer != "codex" && s.Implementer != "claude-code") {
		return autopilot.Position{}, autopilot.ErrBlocked
	}
	return h.ExecuteRelay(ctx, s.Selected, s.Permit, func(ctx context.Context, dir *os.Root, job autopilot.Invocation, allowed func() bool) error {
		send := func(endpoint relay.Send) relay.Send {
			return func(parent context.Context, target relay.Target, prompt string) (string, error) {
				if !allowed() || relayInterrupted(h, dir) {
					return "", autopilot.ErrBlocked
				}
				turn, cancel := context.WithTimeout(parent, time.Duration(job.TurnMinutes)*time.Minute)
				defer cancel()
				join := watchDelivery(turn, cancel, h, dir)
				defer join()
				reply, err := endpoint(turn, target, prompt)
				if err != nil || turn.Err() != nil || !allowed() || relayInterrupted(h, dir) {
					return "", autopilot.ErrBlocked
				}
				join()
				if turn.Err() != nil {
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

// The host pins the independent issuer before reading any untrusted record.
// A decision must be obtained again at each delivery boundary.
type readGrant struct {
	key   [ed25519.PublicKeySize]byte
	fetch func() (ticket, window, signature []byte, err error)
}

func pinGrant(key ed25519.PublicKey, fetch func() ([]byte, []byte, []byte, error)) *readGrant {
	if len(key) != ed25519.PublicKeySize || fetch == nil {
		return nil
	}
	return &readGrant{key: [ed25519.PublicKeySize]byte(key), fetch: fetch}
}

// bundleSource reads one frame from a newly opened issuer on every call, so
// nothing is cached between delivery boundaries. Close must report how the
// issuer ended: a complete frame from a failed issuer is still refused.
// The opener must bound the issuer's lifetime, since a read waits for EOF.
func bundleSource(open func() (io.ReadCloser, error)) func() ([]byte, []byte, []byte, error) {
	if open == nil {
		return nil
	}
	return func() ([]byte, []byte, []byte, error) {
		r, err := open()
		if err != nil || r == nil {
			return nil, nil, nil, autopilot.ErrBlocked
		}
		ticket, window, sig, err := autopilot.ReadGrantBundle(r)
		if closed := r.Close(); err != nil || closed != nil {
			return nil, nil, nil, autopilot.ErrBlocked
		}
		return ticket, window, sig, nil
	}
}

// pinIssuer pins the key in a locally managed record. Parsing it establishes no
// trust, so the record must never come from the source that delivers grants.
func pinIssuer(record []byte, fetch func() ([]byte, []byte, []byte, error)) *readGrant {
	key, ok := autopilot.ParseIssuer(record)
	if !ok {
		return nil
	}
	return pinGrant(key, fetch)
}

func (read *readGrant) allows(scope string, selected autopilot.Position, now func() time.Time) bool {
	if read == nil || read.fetch == nil {
		return false
	}
	ticket, window, sig, e := read.fetch()
	if e != nil {
		return false
	}
	approval, interval, verified := autopilot.VerifiedGrant(read.key[:], ticket, window, sig)
	return verified && autopilot.VerifyStepApproval(approval, selected.Digest, selected.Next) && autopilot.ValidateWindow(interval, scope, now())
}

// runQueueTick executes at most the caller-approved position. A skipped tick
// returns the preview reason. A failed attempt is never retried here.
func runQueueTick(ctx context.Context, args []string, host autopilot.QueueHost, step RelayStep, project, fingerprint string, source *readGrant) (autopilot.Decision, autopilot.Position, error) {
	var d autopilot.Decision
	var pos autopilot.Position
	id, preview, ok := autopilot.ParseQueueTick(args)
	if !ok || preview || id != host.Case {
		return d, pos, autopilot.ErrBlocked
	}
	if ctx == nil || ctx.Err() != nil || host.Root == nil || host.Cases == nil || host.Now == nil || host.Ready != nil || host.Run != nil || step.Permit == nil || step.Codex == nil || step.Claude == nil {
		return d, pos, autopilot.ErrBlocked
	}
	// The caller establishes provenance. This binds content only and never replaces Permit.
	scope, err := autopilot.QueueIntent(id, project, fingerprint, step.Selected.Digest, step.Selected.Next)
	if err != nil {
		return d, pos, autopilot.ErrBlocked
	}
	started := host.Now()
	if !source.allows(scope, step.Selected, func() time.Time { return started }) {
		return d, pos, autopilot.ErrBlocked
	}
	day := started.Format(time.DateOnly)
	d, err = previewQueue(host.Root, host.Cases.Name(), host.Case, host.Now)
	if err != nil || d.Action == "none" {
		return d, pos, err
	}
	if d.Action != "would_run" || d.Mode != "unattended" || d.Minutes <= 0 || ctx.Err() != nil {
		return d, pos, autopilot.ErrBlocked
	}
	h, s, err := bindQueueRelay(host, step, project, fingerprint)
	if err != nil || ctx.Err() != nil || host.Now().Format(time.DateOnly) != day {
		return d, pos, autopilot.ErrBlocked
	}
	permit := s.Permit
	s.Permit = func(j autopilot.Invocation) bool {
		return j.Minutes == d.Minutes && permit(j) && source.allows(scope, step.Selected, host.Now) && host.Now().Format(time.DateOnly) == day
	}
	pos, err = executeRelay(ctx, h, s)
	return d, pos, err
}
