//go:build !windows

package autopilot

import "os"

// Native scheduler writes require Windows.
func lockGate(*os.File) (func(), error) { return nil, ErrBlocked }
