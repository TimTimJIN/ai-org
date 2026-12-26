package auditmark

import (
	"testing"
	"time"
)

func TestMisuse(t *testing.T) {
	var nilGate *Gate
	var nilMemory *Memory
	for _, tc := range []struct {
		name string
		ok   func() bool
	}{
		{"nil gate", func() bool { f, err := nilGate.Acquire(t.Context()); return f == nil && err != nil }},
		{"nil context", func() bool { f, err := new(Gate).Acquire(nil); return f == nil && err != nil }},
		{"nil remember", func() bool { return !nilMemory.Remember(Stamp{}, Stamp{Counter: 1}, nil, Tail{}, time.Unix(1, 0)) }},
		{"nil recall", func() bool { v, ok := nilMemory.Recall(time.Unix(1, 0), Stamp{}, nil); return !ok && v == (Tail{}) }},
		{"nil verified", func() bool { at, ok := nilMemory.VerifiedAt(); return !ok && at.IsZero() }},
		{"nil forget", func() bool { nilMemory.Forget(); return true }},
		{"zero recall", func() bool { _, ok := new(Memory).Recall(time.Time{}, Stamp{}, nil); return !ok }},
		{"empty path", func() bool { s, err := ReadStamp("", true); return err != nil && s == (Stamp{}) }},
		{"empty gate path", func() bool { return GateFor("") == GateFor(".") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !tc.ok() {
				t.Fatal("誤用が拒否されません")
			}
		})
	}
}
