package autopilot

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// Signed approval frames: the fixed 12-byte header is read and both lengths are validated
// (1..4096) before any body allocation, so hostile input can cost at most
// 8256 body bytes. Fields are returned as raw, unparsed and UNVERIFIED bytes;
// the caller must verify the signature before trusting them. Each result has
// its own capacity-limited region, so appending to one cannot alter another.
// A typed-nil reader inside the interface is not detected, only a nil interface.
const (
	grantMagic        = "QGB1"
	grantHeaderSize   = len(grantMagic) + 8
	grantSignatureLen = 64
)

var (
	ErrGrantNilReader = errors.New("autopilot: nil grant reader")
	ErrGrantMagic     = errors.New("autopilot: bad grant header")
	ErrGrantLength    = errors.New("autopilot: grant field length out of range")
	ErrGrantTrailing  = errors.New("autopilot: trailing data after grant")
)

// ReadGrantBundle reads exactly one frame followed by EOF:
// "QGB1" | uint32be ticketLen | uint32be windowLen | ticket | window | 64-byte signature.
// It blocks until the reader reports EOF or an error. All slices are nil on failure.
func ReadGrantBundle(r io.Reader) (ticket, window, signature []byte, err error) {
	if r == nil {
		return nil, nil, nil, ErrGrantNilReader
	}

	var header [grantHeaderSize]byte
	if err := readGrantFull(r, header[:]); err != nil {
		return nil, nil, nil, fmt.Errorf("autopilot: read grant header: %w", err)
	}
	if string(header[:4]) != grantMagic {
		return nil, nil, nil, ErrGrantMagic
	}

	// Compare as uint32 before converting to int, so 32-bit platforms are safe.
	rawTicket := binary.BigEndian.Uint32(header[4:8])
	rawWindow := binary.BigEndian.Uint32(header[8:12])
	if rawTicket < 1 || rawTicket > maxGrantField || rawWindow < 1 || rawWindow > maxGrantField {
		return nil, nil, nil, ErrGrantLength
	}

	ticketEnd := int(rawTicket)
	windowEnd := ticketEnd + int(rawWindow)
	total := windowEnd + grantSignatureLen
	body := make([]byte, total)
	if err := readGrantFull(r, body); err != nil {
		return nil, nil, nil, fmt.Errorf("autopilot: read grant body: %w", err)
	}

	// io.ReadFull tolerates (0, nil) reads and reports io.EOF only when no byte
	// was read, so this distinguishes clean EOF, trailing data and read errors.
	var extra [1]byte
	n, err := io.ReadFull(r, extra[:])
	if n != 0 {
		return nil, nil, nil, ErrGrantTrailing
	}
	if err != io.EOF {
		return nil, nil, nil, fmt.Errorf("autopilot: read grant end: %w", err)
	}

	return body[:ticketEnd:ticketEnd], body[ticketEnd:windowEnd:windowEnd], body[windowEnd:total:total], nil
}

// readGrantFull fills buf, reporting any early EOF as io.ErrUnexpectedEOF.
func readGrantFull(r io.Reader, buf []byte) error {
	_, err := io.ReadFull(r, buf)
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}
