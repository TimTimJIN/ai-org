// Package autopilot derives stable scope keys for manual queue approval.
//
// Rationale: every field is encoded as <decimal byte length>:<bytes>, so field
// boundaries are unambiguous and distinct inputs cannot share an encoding by
// shifting bytes between fields. The fixed queue-v1: prefix gives domain
// separation and versioning. Inputs are validated, never normalized.
package autopilot

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	queueIntentPrefix   = "queue-v1:"
	queueIntentMaxField = 4096
)

// QueueIntent returns the lowercase hex SHA-256 of the canonical encoding of
// job, project, revision, digest and index, in that order. The result is only a
// comparison key; it is not proof of approval and carries no authority.
func QueueIntent(job, project, revision, digest string, index int) (string, error) {
	fields := [...]struct{ name, value string }{
		{"job", job},
		{"project", project},
		{"revision", revision},
		{"digest", digest},
	}
	for _, f := range fields {
		if err := checkIntentField(f.name, f.value); err != nil {
			return "", err
		}
	}
	if !isLowerHex64(digest) {
		return "", errors.New("autopilot: digest must be exactly 64 lowercase hex characters")
	}
	if index < 0 {
		return "", errors.New("autopilot: index must not be negative")
	}

	var b strings.Builder
	b.WriteString(queueIntentPrefix)
	for _, f := range fields {
		writeIntentField(&b, f.value)
	}
	writeIntentField(&b, strconv.Itoa(index))

	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:]), nil
}

func writeIntentField(b *strings.Builder, v string) {
	b.WriteString(strconv.Itoa(len(v)))
	b.WriteByte(':')
	b.WriteString(v)
}

// checkIntentField reports errors by field name only, never echoing the value.
func checkIntentField(name, v string) error {
	switch {
	case v == "":
		return fmt.Errorf("autopilot: %s is empty", name)
	case len(v) > queueIntentMaxField:
		return fmt.Errorf("autopilot: %s exceeds %d bytes", name, queueIntentMaxField)
	case strings.IndexByte(v, 0) >= 0:
		return fmt.Errorf("autopilot: %s contains NUL", name)
	case !utf8.ValidString(v):
		return fmt.Errorf("autopilot: %s is not valid UTF-8", name)
	}
	return nil
}

func isLowerHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
