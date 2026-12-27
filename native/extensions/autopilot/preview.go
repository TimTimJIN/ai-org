package autopilot

import (
	"bytes"
	"encoding/json"
	"strconv"
	"time"
	"unicode/utf8"
)

const MaxPreviewBytes = 65536

// ValidPreview reports whether raw is a well-formed preview object.
// It is a pure check and never grants permission to run anything.
func ValidPreview(raw []byte) bool {
	if len(raw) > MaxPreviewBytes || !utf8.Valid(raw) || !json.Valid(raw) {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if !nextDelim(dec, '{') {
		return false
	}
	seen := make(map[string]bool, 6)
	text := make(map[string]string, 4)
	for dec.More() {
		name, ok := nextString(dec)
		if !ok || seen[name] {
			return false
		}
		seen[name] = true
		switch name {
		case "action", "why", "case", "mode", "until":
			value, ok := nextString(dec)
			if !ok {
				return false
			}
			text[name] = value
		case "minutes":
			if !nextMinutes(dec) {
				return false
			}
		case "skipped":
			if !nextCaseIDs(dec) {
				return false
			}
		default:
			return false
		}
	}
	if !nextDelim(dec, '}') {
		return false
	}
	return validAction(seen, text)
}

func validAction(seen map[string]bool, text map[string]string) bool {
	if seen["case"] && !validCaseID(text["case"]) {
		return false
	}
	switch text["action"] {
	case "would_run":
		mode := text["mode"]
		return seen["case"] && seen["minutes"] && !seen["why"] && !seen["until"] &&
			(mode == "watch" || mode == "unattended")
	case "none":
		if seen["mode"] || seen["minutes"] {
			return false
		}
		if _, err := time.Parse(time.RFC3339, text["until"]); (text["why"] == "usage") != (err == nil) || seen["until"] && err != nil {
			return false
		}
		switch text["why"] {
		case "blocked", "git_changed":
			return seen["case"]
		case "stop", "lock", "outside", "limit", "no_candidate", "usage":
			return !seen["case"]
		}
	}
	return false
}

func nextDelim(dec *json.Decoder, want json.Delim) bool {
	tok, err := dec.Token()
	if err != nil {
		return false
	}
	got, ok := tok.(json.Delim)
	return ok && got == want
}

func nextString(dec *json.Decoder) (string, bool) {
	tok, err := dec.Token()
	if err != nil {
		return "", false
	}
	s, ok := tok.(string)
	return s, ok
}

func nextMinutes(dec *json.Decoder) bool {
	tok, err := dec.Token()
	if err != nil {
		return false
	}
	num, ok := tok.(json.Number)
	if !ok {
		return false
	}
	n, err := strconv.Atoi(num.String())
	return err == nil && n >= 1 && n <= 240
}

func nextCaseIDs(dec *json.Decoder) bool {
	if !nextDelim(dec, '[') {
		return false
	}
	for dec.More() {
		id, ok := nextString(dec)
		if !ok || !validCaseID(id) {
			return false
		}
	}
	return nextDelim(dec, ']')
}

func validCaseID(id string) bool {
	const prefix = "case-"
	if len(id) != len(prefix)+32 || id[:len(prefix)] != prefix {
		return false
	}
	for i := len(prefix); i < len(id); i++ {
		c := id[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
