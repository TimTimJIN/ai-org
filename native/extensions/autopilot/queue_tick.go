// Rationale: the grammar has only two valid shapes, both exactly four
// arguments long, so matching fixed positions rejects duplicates, aliases,
// combined flags, whitespace and trailing arguments without a general flag
// parser. The function is pure, and every rejection returns ("", false, false).

// Package autopilot provides a strict parser for queue tick commands.
package autopilot

import "strings"

const (
	queueIDPrefix = "case-"
	queueIDHexLen = 32
)

// ParseQueueTick parses one of:
//
//	tick --queue ID (--dry-run|--log)
//	tick (--dry-run|--log) --queue ID
//
// preview is true for --dry-run and false for --log. Callers must check ok
// before using preview, because rejected input also returns preview=false.
//
// Parsing never authorizes execution: a successful --log parse is only a
// request, and the caller must authorize it separately.
func ParseQueueTick(args []string) (id string, preview bool, ok bool) {
	if len(args) != 4 || args[0] != "tick" {
		return "", false, false
	}

	var candidate, mode string
	switch {
	case args[1] == "--queue":
		candidate, mode = args[2], args[3]
	case args[2] == "--queue":
		mode, candidate = args[1], args[3]
	default:
		return "", false, false
	}

	if mode != "--dry-run" && mode != "--log" {
		return "", false, false
	}
	if !validQueueID(candidate) {
		return "", false, false
	}
	return candidate, mode == "--dry-run", true
}

// validQueueID reports whether s is "case-" plus exactly 32 lowercase hex digits.
func validQueueID(s string) bool {
	if len(s) != len(queueIDPrefix)+queueIDHexLen || !strings.HasPrefix(s, queueIDPrefix) {
		return false
	}
	for i := len(queueIDPrefix); i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
