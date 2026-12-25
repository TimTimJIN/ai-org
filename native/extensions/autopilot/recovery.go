package autopilot

import (
	"encoding/json"
	"time"
	"unicode/utf8"
)

// RecoverPlan decides what a scheduler tick may do about a leftover reservation.
// It performs nothing and fails closed: uncertainty means wait or review.
// Keys are read through a map because struct decoding ignores case. id, run and day are empty unless action is "recover".
func RecoverPlan(lock []byte, age time.Duration, lockAlive, relayAlive bool) (action, id, run, day string) {
	const maxLock = 65536
	if len(lock) == 0 {
		return "none", "", "", ""
	}

	var fields map[string]json.RawMessage
	readable := len(lock) <= maxLock && utf8.Valid(lock) && uniqueObject(lock) &&
		json.Unmarshal(lock, &fields) == nil && fields != nil
	if !readable {
		// A young lock, or one with a clock skewed age, may be half written.
		if age < time.Minute {
			return "wait", "", "", ""
		}
		return "review", "", "", ""
	}
	if lockAlive || relayAlive {
		return "wait", "", "", ""
	}

	// Missing, null and non string values all yield "", which never validates.
	text := func(key string) string {
		var s string
		if json.Unmarshal(fields[key], &s) != nil {
			return ""
		}
		return s
	}
	c, r, d := text("case"), text("run_id"), text("day")

	const prefix = "case-"
	if len(c) != len(prefix)+32 || c[:len(prefix)] != prefix {
		return "review", "", "", ""
	}
	for i := len(prefix); i < len(c); i++ {
		b := c[i]
		if !(b >= '0' && b <= '9' || b >= 'a' && b <= 'f') {
			return "review", "", "", ""
		}
	}

	if len(r) < 1 || len(r) > 64 {
		return "review", "", "", ""
	}
	for i := 0; i < len(r); i++ {
		b := r[i]
		alnum := b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
		if !alnum && (i == 0 || b != '_' && b != '-') {
			return "review", "", "", ""
		}
	}

	// The round trip rejects any spelling other than the exact YYYY-MM-DD form.
	const layout = "2006-01-02"
	t, err := time.Parse(layout, d)
	if err != nil || t.Format(layout) != d {
		return "review", "", "", ""
	}

	return "recover", c, r, d
}
