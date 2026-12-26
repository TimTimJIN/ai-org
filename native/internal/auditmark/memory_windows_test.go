package auditmark

import (
	"maps"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRemember(t *testing.T) {
	before := Stamp{Volume: 1, FileID: 2, Counter: 7}
	after := Stamp{Volume: 1, FileID: 2, Counter: 8, Size: 100}
	at := time.Unix(1234, 0)
	tail := Tail{2, strings.Repeat("af09", 16), 0, 1}
	for _, tc := range []struct {
		name   string
		change func(*Stamp, *Tail, *time.Time)
	}{
		{"unchanged", func(s *Stamp, _ *Tail, _ *time.Time) { s.Counter-- }},
		{"jump", func(s *Stamp, _ *Tail, _ *time.Time) { s.Counter++ }},
		{"volume", func(s *Stamp, _ *Tail, _ *time.Time) { s.Volume++ }},
		{"file", func(s *Stamp, _ *Tail, _ *time.Time) { s.FileID++ }},
		{"events", func(_ *Stamp, v *Tail, _ *time.Time) { v.Events = 0 }},
		{"zero", func(_ *Stamp, v *Tail, _ *time.Time) { v.Current = 0 }},
		{"negative", func(_ *Stamp, v *Tail, _ *time.Time) { v.Current = -1 }},
		{"excess", func(_ *Stamp, v *Tail, _ *time.Time) { v.Current = 3 }},
		{"count", func(_ *Stamp, v *Tail, _ *time.Time) { v.Segments = 1 }},
		{"uppercase", func(_ *Stamp, v *Tail, _ *time.Time) { v.Head = strings.ToUpper(v.Head) }},
		{"invalid", func(_ *Stamp, v *Tail, _ *time.Time) { v.Head = v.Head[:63] + "g" }},
		{"short", func(_ *Stamp, v *Tail, _ *time.Time) { v.Head = v.Head[:63] }},
		{"long", func(_ *Stamp, v *Tail, _ *time.Time) { v.Head += "0" }},
		{"time", func(_ *Stamp, _ *Tail, d *time.Time) { *d = time.Time{} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var m Memory
			if !m.Remember(before, after, nil, tail, at) {
				t.Fatal()
			}
			s, v, d := after, tail, at
			tc.change(&s, &v, &d)
			if m.Remember(before, s, nil, v, d) {
				t.Fatal()
			}
			if _, ok := m.VerifiedAt(); ok {
				t.Fatal()
			}
			if _, ok := m.Recall(at, after, nil); ok {
				t.Fatal()
			}
		})
	}
}

func TestWithinWindow(t *testing.T) {
	const limit = 10 * time.Minute
	for _, tc := range []struct {
		wall, elapsed time.Duration
		want          bool
	}{
		{0, 0, true},
		{limit - 1, limit - 1, true},
		{5 * time.Minute, 15 * time.Minute, false},
		{time.Minute, limit, false},
		{limit, time.Minute, false},
		{-1, time.Minute, false},
		{time.Minute, -1, false},
	} {
		if got := withinWindow(tc.wall, tc.elapsed); got != tc.want {
			t.Errorf("壁時計 %v、経過 %v の判定が %v です", tc.wall, tc.elapsed, got)
		}
	}
}

func TestRecall(t *testing.T) {
	var m Memory
	at := time.Unix(1234, 0)
	a, b := Stamp{FileID: 1}, Stamp{FileID: 2}
	db := Stamp{}
	tail := Tail{3, strings.Repeat("0", 64), 2, 3}
	original := map[string]Stamp{"a": a, "b": b}
	input := maps.Clone(original)
	if _, ok := m.Recall(at, db, input); ok {
		t.Fatal()
	}
	if !m.Remember(Stamp{Counter: ^uint32(0)}, db, input, tail, at) {
		t.Fatal()
	}
	delete(input, "a")
	for _, tc := range []struct {
		name    string
		elapsed time.Duration
		stamp   Stamp
		files   map[string]Stamp
		want    bool
	}{
		{"start", 0, db, original, true},
		{"before expiry", 10*time.Minute - 1, db, original, true},
		{"expired", 10 * time.Minute, db, original, false},
		{"rollback", -1, db, original, false},
		{"database", 0, Stamp{ChangeTime: 1}, original, false},
		{"missing", 0, db, input, false},
		{"added", 0, db, map[string]Stamp{"a": a, "b": b, "c": {}}, false},
		{"renamed", 0, db, map[string]Stamp{"a": a, "c": b}, false},
		{"swapped", 0, db, map[string]Stamp{"a": b, "b": a}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := m.Recall(at.Add(tc.elapsed), tc.stamp, tc.files)
			if ok != tc.want || ok && got != tail || !ok && got != (Tail{}) {
				t.Fatal(got, ok)
			}
		})
	}
	verified, ok := m.VerifiedAt()
	next := Stamp{Counter: 1}
	if !ok || verified != at || !m.Remember(db, next, original, tail, verified) {
		t.Fatal()
	}
	if _, ok := m.Recall(at.Add(10*time.Minute), next, original); ok {
		t.Fatal()
	}
	m.Forget()
	if _, ok := m.Recall(at, next, original); ok {
		t.Fatal()
	}
	if _, ok := m.VerifiedAt(); ok {
		t.Fatal()
	}
}

func TestConcurrentMemory(t *testing.T) {
	var m Memory
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			at := time.Unix(1, 0)
			s := Stamp{Counter: 1}
			tail := Tail{1, strings.Repeat("f", 64), 0, 1}
			m.Remember(Stamp{}, s, nil, tail, at)
			if got, ok := m.Recall(at, s, nil); ok && got != tail {
				t.Error(got)
			}
			m.VerifiedAt()
			m.Forget()
		})
	}
	wg.Wait()
}
