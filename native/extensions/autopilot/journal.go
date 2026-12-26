package autopilot

import (
	"context"
	"errors"
	"time"
)

// JournalScheduled runs one injected simulation between a start and an end
// record. It never authorizes real execution. The caller holds the exclusive
// reservation. Everything is synchronous: simulate must observe its context.
//
// A refusal before begin leaves no trace, so an ordinary stop does not need a
// manual release. Once begin was attempted, anything but a recorded success
// requests hold once. Hold is placed before the end record, so an interruption
// between the two cannot leave a failed run free to restart. Cleanup uses
// defers without recover, so a panic keeps its original value.
func JournalScheduled(ctx context.Context, budget time.Duration, begin func() error, eligible func() error, simulate func(context.Context) error, end func(bool, time.Duration) error, hold func() error) (err error) {
	start := time.Now()
	if ctx == nil || begin == nil || eligible == nil || simulate == nil || end == nil || hold == nil ||
		budget < time.Millisecond || budget > 4*time.Hour+RelaySlack {
		return ErrBlocked
	}
	child, cancel := context.WithDeadline(ctx, start.Add(budget))
	defer cancel()

	// Elapsed time is checked too, in case the context timer fires late.
	active := func() error {
		if e := child.Err(); e != nil {
			return e
		}
		if time.Since(start) >= budget {
			return context.DeadlineExceeded
		}
		return nil
	}
	check := func() error {
		if e := active(); e != nil {
			return e
		}
		return errors.Join(eligible(), active())
	}

	if e := check(); e != nil {
		return e
	}
	success, held := false, false
	defer func() {
		// Also reached when end fails or panics after a success.
		if !success && !held {
			held = true
			err = errors.Join(err, hold())
		}
	}()
	if e := begin(); e != nil {
		if errors.Is(e, errNoRoom) {
			held = true // Nothing was written or started, so there is nothing to hold.
		}
		return e // The write may be partial: hold, but do not simulate or end.
	}
	defer func() {
		ok := success
		success = false
		defer func() {
			e := end(ok, time.Since(start))
			err = errors.Join(err, e)
			success = ok && e == nil
		}()
		if !ok {
			held = true
			err = errors.Join(err, hold())
		}
	}()
	if e := check(); e != nil {
		return e
	}
	if e := simulate(child); e != nil {
		return errors.Join(e, active())
	}
	if e := check(); e != nil {
		return e
	}
	success = true
	return nil
}
