// Package policy contains decisions without persistence or clock access.
// Callers validate identifiers and hold the case gate across each transition.
package policy

func CanAcquire(active, occupied bool) bool    { return active && !occupied }
func CanWrite(active, pending bool) bool       { return active && !pending }
func CanRecover(current, expected string) bool { return current != "" && current == expected }
func CanRotate(claim, last, actor, implementer string) bool {
	return claim != "" && claim != last && actor != "" && actor == implementer
}

// Automatic work must also have explicit authorization for the scheduled run.
func CanRun(enabled, due, active, occupied bool) bool {
	return enabled && due && CanAcquire(active, occupied)
}
