package autopilot

import (
	"bytes"
	"crypto/ed25519"
	"encoding/binary"
	"testing"
)

func TestVerifiedGrant(t *testing.T) {
	key, sk, e := ed25519.GenerateKey(nil)
	if e != nil {
		t.Fatal(e)
	}
	other, _, e := ed25519.GenerateKey(nil)
	if e != nil {
		t.Fatal(e)
	}
	sign := func(a, b []byte) []byte {
		buf := bytes.NewBufferString("queue-grant-v1:")
		for _, v := range [][]byte{a, b} {
			if e := binary.Write(buf, binary.BigEndian, uint32(len(v))); e != nil {
				t.Fatal(e)
			}
			buf.Write(v)
		}
		return ed25519.Sign(sk, buf.Bytes())
	}
	for _, n := range []int{1, 4096} {
		a, b := bytes.Repeat([]byte("x"), n), bytes.Repeat([]byte("y"), n)
		x, y, ok := VerifiedGrant(key, a, b, sign(a, b))
		if !ok || !bytes.Equal(x, a) || !bytes.Equal(y, b) {
			t.Fatal("valid")
		}
		a[0] = 0
		b[0] = 0
		if x[0] != 'x' || y[0] != 'y' {
			t.Fatal("alias")
		}
	}
	a, b := []byte("a"), []byte("bc")
	s := sign(a, b)
	large := make([]byte, 4097)
	for _, v := range []struct {
		k       ed25519.PublicKey
		x, y, s []byte
	}{
		{nil, a, b, s}, {other, a, b, s}, {key, a, b, nil}, {key, a, b, s[:63]}, {key, nil, b, sign(nil, b)}, {key, a, nil, sign(a, nil)}, {key, large, b, sign(large, b)}, {key, a, large, sign(a, large)}, {key, []byte("ab"), []byte("c"), s}, {key, b, a, s}} {
		if x, y, ok := VerifiedGrant(v.k, v.x, v.y, v.s); ok || x != nil || y != nil {
			t.Fatal("unexpected acceptance")
		}
	}
}
