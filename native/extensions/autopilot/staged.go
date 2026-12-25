package autopilot

import (
	"context"
	"errors"
)

// StageScheduled simulates one scheduled case behind two identical gates.
//
// Rationale: eligibility and permission may change while the reservation is
// being acquired, so both are checked before and after it. Cancellation is
// checked before every callback except release, which must always run once
// after a successful reservation. The deferred release joins its error with any
// earlier error, so neither is lost. The function is synchronous, never retries
// and grants no execution authority; all effects belong to the injected callbacks.
func StageScheduled(
	ctx context.Context,
	id, mode string,
	minutes int,
	recheck func() error,
	reserve func() (func() error, error),
	permit func(string, string, int) bool,
	simulate func(context.Context, string, string, int) error,
) (err error) {
	if ctx == nil || recheck == nil || reserve == nil || permit == nil || simulate == nil {
		return ErrBlocked
	}
	if !validCaseID(id) || (mode != "watch" && mode != "unattended") || minutes < 1 || minutes > 240 {
		return ErrBlocked
	}

	gate := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := recheck(); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !permit(id, mode, minutes) {
			return ErrBlocked
		}
		return ctx.Err()
	}

	// First gate: do not reserve unless eligible and permitted.
	if err := gate(); err != nil {
		return err
	}

	release, err := reserve()
	if err != nil {
		return err
	}
	if release == nil {
		return ErrBlocked
	}
	defer func() {
		err = errors.Join(err, release())
	}()

	// Second gate: state may have changed during reservation. Its final step
	// is a cancellation check, before the final eligibility check.
	if err := gate(); err != nil {
		return err
	}
	// Permission lookup may itself take time. Observe stop again.
	if err := recheck(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return simulate(ctx, id, mode, minutes)
}
