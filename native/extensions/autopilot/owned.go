package autopilot

import "errors"

// ScheduledGuard returns a serial-use, single-attempt reservation guard.
//
// Rationale: the guard fails closed. The attempt is consumed before any callback
// runs, and any failed reservation or attempted release closes the guard for good.
// Before acquisition the lock must be absent; afterwards it must be present and
// owned both before and after the observation, so an ownership change during the
// observation is detected. An acquire error means nothing was acquired, so release
// is never called in that case. The caller supplies identity-pinned ownership and
// conditional release, so cleanup cannot remove a lock held by someone else.
func ScheduledGuard(observe func() (Controls, error), acquire func() (func() bool, func() bool, error)) (recheck func() error, reserve func() (func() error, error)) {
	var (
		attempted bool
		closed    bool
		owned     func() bool // non-nil only after successful acquisition
	)

	recheck = func() error {
		if closed || observe == nil || acquire == nil {
			return ErrBlocked
		}
		held := owned != nil
		if held && !owned() {
			return ErrBlocked
		}
		c, err := observe()
		if err != nil {
			return err
		}
		if c.Stopped || c.Held || c.Continuous || c.Locked != held {
			return ErrBlocked
		}
		if held && !owned() {
			return ErrBlocked
		}
		return nil
	}

	reserve = func() (func() error, error) {
		if attempted || closed {
			return nil, ErrBlocked
		}
		attempted = true

		if err := recheck(); err != nil {
			closed = true
			return nil, err
		}

		ownedFn, releaseFn, err := acquire()
		if err != nil {
			// Nothing was acquired: never release here.
			closed = true
			return nil, err
		}

		if ownedFn == nil || releaseFn == nil {
			err = ErrBlocked
		} else {
			owned = ownedFn
			err = recheck()
		}
		if err != nil {
			closed = true
			if releaseFn != nil && !releaseFn() {
				err = errors.Join(err, ErrBlocked)
			}
			return nil, err
		}

		return func() error {
			if closed {
				return ErrBlocked
			}
			// Close first so a failed release can never be retried.
			closed = true
			if !releaseFn() {
				return ErrBlocked
			}
			return nil
		}, nil
	}

	return recheck, reserve
}
