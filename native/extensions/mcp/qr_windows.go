package mcp

// A QR code of version 8 with error correction M: 49 by 49 squares, for up to
// 152 bytes. The enrolment link always fits and needs no other size.
const (
	qrSize  = 49
	qrBytes = 152
)

type qrCode struct{ dark, fixed [qrSize][qrSize]bool }

func (q *qrCode) set(row, col int, dark bool) {
	q.dark[row][col], q.fixed[row][col] = dark, true
}

func newQR(text string) (*qrCode, error) {
	if len(text) == 0 || len(text) > qrBytes {
		return nil, ErrArguments
	}
	q := &qrCode{}
	q.frame()
	bits := qrData(text)
	n := 0
	for col := qrSize - 1; col > 0; col -= 2 {
		if col == 6 {
			col-- // The timing column.
		}
		for i := range qrSize {
			row := i
			if (col+1)&2 == 0 {
				row = qrSize - 1 - i
			}
			for _, c := range []int{col, col - 1} {
				if !q.fixed[row][c] {
					bit := bits[n/8]>>(7-n%8)&1 == 1
					q.dark[row][c] = bit != ((row+c)%2 == 0) // Mask 0.
					n++
				}
			}
		}
	}
	return q, nil
}

func (q *qrCode) frame() {
	for i := range qrSize {
		q.set(6, i, i%2 == 0)
		q.set(i, 6, i%2 == 0)
	}
	for _, corner := range [][2]int{{0, 0}, {0, qrSize - 7}, {qrSize - 7, 0}} {
		for r := -1; r <= 7; r++ {
			for c := -1; c <= 7; c++ {
				if row, col := corner[0]+r, corner[1]+c; row >= 0 && row < qrSize && col >= 0 && col < qrSize {
					ring := max(abs(r-3), abs(c-3))
					q.set(row, col, ring != 2 && ring != 4)
				}
			}
		}
	}
	centres := []int{6, 24, 42}
	for _, row := range centres {
		for _, col := range centres {
			if row == 6 && col != 24 || col == 6 && row != 24 {
				continue // A corner is there.
			}
			for r := -2; r <= 2; r++ {
				for c := -2; c <= 2; c++ {
					q.set(row+r, col+c, max(abs(r), abs(c)) != 1)
				}
			}
		}
	}
	const format, version = 0x5412, 0x085BC // Correction M with mask 0; version 8.
	for i := range 15 {
		dark := format>>i&1 == 1
		// Around the corner at the top left, past the timing lines.
		row, col := i, 8
		if i > 5 {
			row++
		}
		if i > 7 {
			row, col = 8, 14-i
			if i == 8 {
				col = 7
			}
		}
		q.set(row, col, dark)
		if i < 8 {
			q.set(8, qrSize-1-i, dark)
		} else {
			q.set(qrSize-15+i, 8, dark)
		}
	}
	q.set(qrSize-8, 8, true)
	for i := range 18 {
		dark := version>>i&1 == 1
		q.set(i/3, qrSize-11+i%3, dark)
		q.set(qrSize-11+i%3, i/3, dark)
	}
}

func abs(n int) int { return max(n, -n) }

// qrData lays the text out in blocks, each with its own correction.
func qrData(text string) []byte {
	data := make([]byte, 0, 154)
	carry := byte(4) // The kind of the text: bytes.
	for _, b := range append([]byte{byte(len(text))}, text...) {
		data = append(data, carry<<4|b>>4)
		carry = b & 15
	}
	data = append(data, carry<<4)
	for pad := byte(0xEC); len(data) < 154; pad ^= 0xEC ^ 0x11 {
		data = append(data, pad)
	}
	blocks := [][]byte{data[:38], data[38:76], data[76:115], data[115:]}
	var out []byte
	for i := range 39 {
		for _, b := range blocks {
			if i < len(b) {
				out = append(out, b[i])
			}
		}
	}
	var checks [][]byte
	for _, b := range blocks {
		checks = append(checks, qrCorrection(b, 22))
	}
	for i := range 22 {
		for _, c := range checks {
			out = append(out, c[i])
		}
	}
	return out
}

// qrCorrection is the Reed-Solomon remainder over GF(256).
func qrCorrection(data []byte, n int) []byte {
	generator := make([]byte, n)
	generator[n-1] = 1
	root := byte(1)
	for range n {
		for i := range n {
			generator[i] = qrTimes(generator[i], root)
			if i+1 < n {
				generator[i] ^= generator[i+1]
			}
		}
		root = qrTimes(root, 2)
	}
	rest := make([]byte, n)
	for _, b := range data {
		factor := b ^ rest[0]
		copy(rest, rest[1:])
		rest[n-1] = 0
		for i := range rest {
			rest[i] ^= qrTimes(generator[i], factor)
		}
	}
	return rest
}

func qrTimes(a, b byte) byte {
	var p byte
	for ; b != 0; b >>= 1 {
		if b&1 == 1 {
			p ^= a
		}
		high := a & 0x80
		if a <<= 1; high != 0 {
			a ^= 0x1D
		}
	}
	return p
}
