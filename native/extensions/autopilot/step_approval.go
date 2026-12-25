// Rationale: receipt is chosen first because approval verification is the security gate for
// executing a queue step, while dispatch only parses and never authorizes execution.
// The verifier fails closed: size, UTF-8 and full JSON syntax (including trailing content) are
// checked first, then tokens are walked so duplicate keys are seen after escape decoding.
// Key names are case-sensitive, and index must be the canonical decimal form (1.0, 1e0 and -0 fail).
// This checks content only; the caller must establish that raw came from an independent approver.
package autopilot

import (
	"bytes"
	"encoding/json"
	"strconv"
	"unicode/utf8"
)

const maxApprovalBytes = 4096

// VerifyStepApproval reports whether raw is a strict approval object bound to
// the expected digest and queue step index.
func VerifyStepApproval(raw []byte, digest string, index int) bool {
	if index < 0 || !isApprovalDigest(digest) {
		return false
	}
	if len(raw) == 0 || len(raw) > maxApprovalBytes || !utf8.Valid(raw) || !json.Valid(raw) {
		return false
	}

	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()

	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return false
	}

	seen := make(map[string]bool, 3)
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
		case "digest":
			s, ok := val.(string)
			if !ok || s != digest {
				return false
			}
		case "index":
			n, ok := val.(json.Number)
			if !ok || n.String() != strconv.Itoa(index) {
				return false
			}
		case "approved":
			b, ok := val.(bool)
			if !ok || !b {
				return false
			}
		default:
			return false
		}
	}

	tok, err = dec.Token()
	if err != nil || tok != json.Delim('}') {
		return false
	}
	// Only the three known keys can be recorded, so three means all are present.
	return len(seen) == 3
}

func isApprovalDigest(s string) bool {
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
