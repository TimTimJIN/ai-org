package autopilot

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"unicode/utf8"
)

// json.Valid first guarantees exactly one value with no trailing content.
// Walking tokens then exposes decoded names, so duplicates, unknown names and
// case variants are refused where json.Unmarshal would silently accept them.
const maxIssuerBytes = 1024

// ParseIssuer returns an independent copy of the public key in raw, or nil and
// false if the record is not exactly in the required form. The version must be
// the literal 1; spellings such as 1.0 or 1e0 are rejected. A 32 byte private
// seed cannot be distinguished from a public key by its encoding, so callers
// must pin public values only; 64 byte private keys are rejected by length.
func ParseIssuer(raw []byte) (ed25519.PublicKey, bool) {
	if len(raw) > maxIssuerBytes || !utf8.Valid(raw) || !json.Valid(raw) {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return nil, false
	}

	seen := make(map[string]bool, 3)
	var key ed25519.PublicKey
	for dec.More() {
		tok, err = dec.Token()
		if err != nil {
			return nil, false
		}
		name, ok := tok.(string)
		if !ok || seen[name] {
			return nil, false
		}
		seen[name] = true

		tok, err = dec.Token()
		if err != nil {
			return nil, false
		}
		switch name {
		case "version":
			n, ok := tok.(json.Number)
			if !ok || n.String() != "1" {
				return nil, false
			}
		case "algorithm":
			s, ok := tok.(string)
			if !ok || s != "ed25519" {
				return nil, false
			}
		case "key":
			s, ok := tok.(string)
			if !ok {
				return nil, false
			}
			key, ok = decodeIssuerKey(s)
			if !ok {
				return nil, false
			}
		default:
			return nil, false
		}
	}
	tok, err = dec.Token()
	if err != nil || tok != json.Delim('}') || len(seen) != 3 {
		return nil, false
	}
	return key, true
}

// decodeIssuerKey decodes canonical padded standard base64 of exactly 32 bytes
// that are not all zero. The result is freshly allocated.
func decodeIssuerKey(s string) (ed25519.PublicKey, bool) {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil, false
	}
	if base64.StdEncoding.EncodeToString(b) != s {
		return nil, false
	}
	if bytes.Equal(b, make([]byte, ed25519.PublicKeySize)) {
		return nil, false
	}
	return ed25519.PublicKey(b), true
}
