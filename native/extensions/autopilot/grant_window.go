// Rationale: no explicit priorities were given, so grant is chosen as the first offered job and
// because a scope/time gate should fail closed before queue comparison keys matter.
// json.Valid enforces a single well-formed value with no trailing content; token walking then
// exposes duplicate decoded keys and exact key case, which json.Unmarshal would silently accept.
// Not compiled or tested here.
package autopilot

import (
	"bytes"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxWindowBytes = 4096
	windowLayout   = "2006-01-02T15:04:05Z"
)

// ValidateWindow reports whether raw is a strict, unrevoked window for the expected scope
// with starts <= now < expires. It checks scope and time only and never establishes
// authenticity: callers must verify the origin of raw separately.
//
// Strings containing U+FFFD are rejected, because encoding/json substitutes that rune for
// unpaired surrogate escapes and could otherwise make malformed input match.
func ValidateWindow(raw []byte, expected string, now time.Time) bool {
	if len(raw) == 0 || len(raw) > maxWindowBytes || expected == "" || now.IsZero() {
		return false
	}
	if !utf8.Valid(raw) || !utf8.ValidString(expected) || !json.Valid(raw) {
		return false
	}

	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return false
	}

	seen := make(map[string]bool, 4)
	var starts, expires time.Time
	for dec.More() {
		tok, err = dec.Token()
		if err != nil {
			return false
		}
		key, ok := tok.(string)
		if !ok || seen[key] {
			return false
		}
		seen[key] = true

		val, err := dec.Token()
		if err != nil {
			return false
		}
		switch key {
		case "scope":
			s, ok := val.(string)
			if !ok || strings.ContainsRune(s, utf8.RuneError) || s != expected {
				return false
			}
		case "starts":
			if starts, ok = parseWindowTime(val); !ok {
				return false
			}
		case "expires":
			if expires, ok = parseWindowTime(val); !ok {
				return false
			}
		case "revoked":
			b, ok := val.(bool)
			if !ok || b {
				return false
			}
		default:
			return false
		}
	}

	// Unknown and duplicate keys were rejected, so four keys means all required fields.
	if len(seen) != 4 {
		return false
	}
	return !now.Before(starts) && now.Before(expires)
}

// parseWindowTime accepts only canonical whole second UTC strings. The round trip rejects
// variants tolerated by time.Parse, such as fractional seconds.
func parseWindowTime(v json.Token) (time.Time, bool) {
	s, ok := v.(string)
	if !ok || len(s) != len(windowLayout) {
		return time.Time{}, false
	}
	t, err := time.Parse(windowLayout, s)
	if err != nil || t.Format(windowLayout) != s {
		return time.Time{}, false
	}
	return t, true
}
