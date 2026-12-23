package autopilot

import (
	"context"
	"errors"
	"os"
	"time"
)

// Continuous runs approved work in the current host. The host retains the
// ai-org claim and is responsible for checking it again before each mutation.
type Continuous struct {
	Root *os.Root
	Case string
	// Next refreshes the human decision, current claim, and durable cursor.
	// An empty ID means no eligible work remains.
	Next func(context.Context) (string, error)
	// Run must persist the checkpoint before reporting success.
	Run func(context.Context, string) error
}

func (c Continuous) Drain(ctx context.Context) (err error) {
	if !caseID.MatchString(c.Case) || c.Root == nil || c.Next == nil || c.Run == nil {
		return invalid
	}
	blocked := func() bool {
		return ctx.Err() != nil || present(c.Root, "STOP") || held(c.Root, c.Case) || present(c.Root, "LOCK")
	}
	if blocked() {
		return ErrBlocked
	}
	lock := "continuous-" + c.Case + ".lock"
	f, e := c.Root.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return ErrBlocked
	}
	defer func() { err = errors.Join(err, f.Close(), c.Root.Remove(lock)) }()
	seen := map[string]bool{}
	for {
		if blocked() {
			return ErrBlocked
		}
		step, e := c.Next(ctx)
		if e != nil {
			return e
		}
		if blocked() {
			return ErrBlocked
		}
		if step == "" {
			return nil
		}
		if !stepID.MatchString(step) || seen[step] {
			return ErrBlocked
		}
		seen[step] = true
		if e = c.Run(ctx, step); e != nil {
			return e
		}
	}
}

const (
	PulseEvery = 30 * time.Second
	CheckEvery = time.Minute
)

// Observe never grants permission to restart an interrupted job.
func Observe(now, worker, watch time.Time, paused, testing bool) string {
	if paused {
		return "paused"
	}
	status := "healthy"
	if testing {
		status = "testing"
	}
	for _, p := range []struct {
		at   time.Time
		name string
	}{{watch, "watch"}, {worker, "worker"}} {
		if p.at.IsZero() || p.at.After(now) {
			return "invalid_clock_or_missing"
		}
		age := now.Sub(p.at)
		switch {
		case age >= 9*time.Minute:
			return p.name + "_notify"
		case age >= 5*time.Minute:
			if status == "healthy" || status == "testing" || status == "worker_suspect" || status == "watch_suspect" {
				status = p.name + "_recovery_review"
			}
		case age >= 3*time.Minute:
			if status == "healthy" || status == "testing" {
				status = p.name + "_suspect"
			}
		}
	}
	return status
}
