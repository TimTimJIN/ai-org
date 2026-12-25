package autopilot

import (
	"context"
	"errors"

	"time"
)

// SimulateWhileEligible runs simulate while check keeps succeeding. The caller
// must already hold the exclusive reservation.
//
// Rationale: simulate runs on the caller's goroutine, so this function cannot
// return while it is running. One monitor goroutine owns the ticker and all
// checks made during the simulation. A deferred cancel and join runs on return
// or panic, so checks never overlap and checkErr is read only after the monitor
// has exited. Parent cancellation is read from ctx, never from the child, so
// cleanup cancellation is not reported as a failure. Cancellation is
// cooperative: simulate must honor its context to stop early.
func SimulateWhileEligible(ctx context.Context, interval time.Duration, check func() error, simulate func(context.Context) error) error {
	if ctx == nil || check == nil || simulate == nil || interval < time.Millisecond || interval > time.Second {
		return ErrBlocked
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	initialErr := check()
	if err := errors.Join(initialErr, ctx.Err()); err != nil {
		return err
	}

	child, cancel := context.WithCancel(ctx)
	defer cancel()

	var simErr, checkErr error
	done := make(chan struct{})
	stopped := func() bool { return ctx.Err() != nil || child.Err() != nil }

	func() {
		// Runs on normal return and during panic unwinding.
		defer func() {
			cancel()
			<-done
		}()

		go func() {
			defer close(done)
			finished := false
			defer func() {
				// Fail closed if check panics or exits the goroutine.
				if !finished {
					_ = recover()
					checkErr = ErrBlocked
					cancel()
				}
			}()
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				select {
				case <-child.Done():
					finished = true
					return
				case <-ticker.C:
					// A tick and a stop may be ready together; stop wins.
					if stopped() {
						finished = true
						return
					}
					if err := check(); err != nil {
						checkErr = err
						cancel()
						finished = true
						return
					}
				}
			}
		}()

		// Last gate immediately before starting the simulation.
		if !stopped() {
			simErr = simulate(child)
		}
	}()

	// The monitor has been joined, so this check cannot overlap another.
	if checkErr == nil && ctx.Err() == nil {
		checkErr = check()
	}
	return errors.Join(simErr, ctx.Err(), checkErr)
}
