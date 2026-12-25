// Rationale: the signature covers a domain tag plus length-prefixed fields, so the
// ticket/window boundary is unambiguous and signatures cannot be reused across
// protocols. All sizes are checked before Verify, which panics on a bad key length.
// Inputs are copied into a private message first and the results are taken from that
// verified buffer, so returned bytes never alias caller memory.
// This proves origin only; it does not validate content or grant authorization.
package autopilot

import (
	"crypto/ed25519"
	"encoding/binary"
)

const (
	grantDomain   = "queue-grant-v1:"
	maxGrantField = 4096
)

// VerifiedGrant checks a detached Ed25519 signature over
// "queue-grant-v1:" || u32be(len(ticket)) || ticket || u32be(len(window)) || window
// using the caller's trusted pinned key. On success it returns independent copies
// of ticket and window; on any failure it returns nil, nil, false.
func VerifiedGrant(key ed25519.PublicKey, ticket, window, signature []byte) ([]byte, []byte, bool) {
	if len(key) != ed25519.PublicKeySize || len(signature) != ed25519.SignatureSize {
		return nil, nil, false
	}
	if len(ticket) < 1 || len(ticket) > maxGrantField || len(window) < 1 || len(window) > maxGrantField {
		return nil, nil, false
	}

	msg := make([]byte, 0, len(grantDomain)+4+len(ticket)+4+len(window))
	msg = append(msg, grantDomain...)
	msg = binary.BigEndian.AppendUint32(msg, uint32(len(ticket)))
	ticketStart := len(msg)
	msg = append(msg, ticket...)
	ticketEnd := len(msg)
	msg = binary.BigEndian.AppendUint32(msg, uint32(len(window)))
	windowStart := len(msg)
	msg = append(msg, window...)

	if !ed25519.Verify(key, msg, signature) {
		return nil, nil, false
	}

	ticketCopy := append([]byte(nil), msg[ticketStart:ticketEnd]...)
	windowCopy := append([]byte(nil), msg[windowStart:]...)
	return ticketCopy, windowCopy, true
}
