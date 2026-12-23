//go:build !windows

package autopilot

import "os"

// Native scheduler writes require Windows file identity checks.
func singleLink(f *os.File) bool { return false }
