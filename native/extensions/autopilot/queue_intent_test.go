package autopilot

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
)

func TestQueueIntent(t *testing.T) {
	d := strings.Repeat("a", 64)
	got, e := QueueIntent("ab", "文", "r", d, 12)
	want := fmt.Sprintf("%x", sha256.Sum256([]byte("queue-v1:2:ab3:文1:r64:"+d+"2:12")))
	if e != nil || got != want {
		t.Fatal("encoding")
	}
	for _, v := range []struct {
		a, b, c, d string
		i          int
	}{
		{"a", "b文", "r", d, 12}, {"ab", "文", "s", d, 12}, {"ab", "文", "r", d, 13}, {"ab", "文", "r", strings.Repeat("b", 64), 12}, {strings.Repeat("x", 4096), "文", "r", d, 12}} {
		s, e := QueueIntent(v.a, v.b, v.c, v.d, v.i)
		if e != nil || s == got {
			t.Fatal("scope")
		}
	}
	for _, bad := range []string{"", string([]byte{255}), "a\x00", strings.Repeat("x", 4097)} {
		for i := 0; i < 4; i++ {
			v := []string{"ab", "文", "r", d}
			v[i] = bad
			if s, e := QueueIntent(v[0], v[1], v[2], v[3], 12); s != "" || e == nil {
				t.Fatal("field", i)
			}
		}
	}
	for _, bad := range []string{d[:63], strings.ToUpper(d), strings.Repeat("g", 64)} {
		if _, e := QueueIntent("ab", "文", "r", bad, 12); e == nil {
			t.Fatal("digest")
		}
	}
	if _, e := QueueIntent("ab", "文", "r", d, -1); e == nil {
		t.Fatal("index")
	}
}
