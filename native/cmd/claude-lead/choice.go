package main

import (
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"
)

const maxRaw = 128 << 10

func parseChoice(raw string, offers []string) (string, string, error) {
	fail := func(msg string) (string, string, error) {
		return "", "", errors.New("parseChoice: " + msg)
	}
	if len(raw) > maxRaw {
		return fail("input too large")
	}
	if !utf8.ValidString(raw) {
		return fail("invalid UTF-8")
	}
	// Valid also rejects trailing content after the first value.
	if !json.Valid([]byte(raw)) {
		return fail("invalid JSON")
	}

	dec := json.NewDecoder(strings.NewReader(raw))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return fail("expected object")
	}
	vals := make(map[string]string, 2)
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return fail("invalid key")
		}
		key, ok := t.(string)
		if !ok || (key != "choice" && key != "proposal") {
			return fail("unknown key")
		}
		if _, dup := vals[key]; dup {
			return fail("duplicate key")
		}
		if t, err = dec.Token(); err != nil {
			return fail("invalid value")
		}
		val, ok := t.(string)
		if !ok {
			return fail("value must be a string")
		}
		// Catches escaped \u0000, which is legal JSON.
		if strings.ContainsRune(val, 0) {
			return fail("NUL in value")
		}
		vals[key] = val
	}
	if len(vals) != 2 {
		return fail("missing key")
	}

	choice, proposal := vals["choice"], vals["proposal"]
	if strings.TrimSpace(proposal) == "" {
		return fail("empty proposal")
	}
	if choice == "" {
		return fail("empty choice")
	}
	for _, id := range offers {
		if id == choice {
			return choice, proposal, nil
		}
	}
	return fail("choice not offered")
}
