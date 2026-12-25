package autopilot

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"
	"testing/iotest"
)

func bundleFrame(magic string, a, b uint32, body []byte) []byte {
	f := []byte(magic)
	f = binary.BigEndian.AppendUint32(f, a)
	f = binary.BigEndian.AppendUint32(f, b)
	return append(f, body...)
}

// countingReader records how much of a hostile stream was consumed.
type countingReader struct {
	r io.Reader
	n int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, e := c.r.Read(p)
	c.n += n
	return n, e
}

func TestReadGrantBundle(t *testing.T) {
	sig := bytes.Repeat([]byte{7}, 64)
	for _, n := range []int{1, 2, 4096} {
		a, b := bytes.Repeat([]byte("a"), n), bytes.Repeat([]byte("b"), 4097-n)
		raw := bundleFrame("QGB1", uint32(len(a)), uint32(len(b)), append(append(append([]byte{}, a...), b...), sig...))
		for _, wrap := range []func(io.Reader) io.Reader{func(r io.Reader) io.Reader { return r }, iotest.OneByteReader, iotest.HalfReader, iotest.DataErrReader} {
			x, y, s, e := ReadGrantBundle(wrap(bytes.NewReader(raw)))
			if e != nil || !bytes.Equal(x, a) || !bytes.Equal(y, b) || !bytes.Equal(s, sig) {
				t.Fatal("valid frame rejected", n, e)
			}
			_ = append(x, 'z')
			_ = append(y, 'z')
			if y[0] != 'b' || s[0] != 7 {
				t.Fatal("overlap")
			}
		}
	}
	body := append([]byte("ab"), sig...)
	good := bundleFrame("QGB1", 1, 1, body)
	reject := func(name string, r io.Reader) {
		t.Helper()
		if x, y, s, e := ReadGrantBundle(r); e == nil || x != nil || y != nil || s != nil {
			t.Fatal("accepted", name)
		}
	}
	reject("nil", nil)
	for i := range good {
		reject("truncated", bytes.NewReader(good[:i]))
	}
	reject("trailing", bytes.NewReader(append(append([]byte{}, good...), 0)))
	reject("second frame", bytes.NewReader(append(append([]byte{}, good...), good...)))
	reject("magic", bytes.NewReader(bundleFrame("QGB2", 1, 1, body)))
	reject("late error", io.MultiReader(bytes.NewReader(good), iotest.ErrReader(errors.New("late"))))
	reject("early error", iotest.ErrReader(errors.New("early")))
	for _, v := range [][2]uint32{{0, 1}, {1, 0}, {4097, 1}, {1, 4097}, {1 << 31, 1}, {1, 1<<32 - 1}} {
		r := &countingReader{r: bytes.NewReader(bundleFrame("QGB1", v[0], v[1], make([]byte, 9000)))}
		reject("length", r)
		if r.n != 12 {
			t.Fatal("body read before length check", r.n)
		}
	}
}
