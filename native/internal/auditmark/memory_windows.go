package auditmark

import (
	"maps"
	"sync"
	"time"
)

type Tail struct {
	Events   int64
	Head     string
	Segments int
	Current  int64
}

func (t Tail) valid(count int) bool {
	if t.Events <= 0 || t.Current < 1 || t.Current > t.Events || t.Segments != count || len(t.Head) != 64 {
		return false
	}
	for _, c := range t.Head {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

type Memory struct {
	mu   sync.Mutex
	last snapshot
}

type snapshot struct {
	db       Stamp
	segments map[string]Stamp
	tail     Tail
	verified time.Time
}

func (m *Memory) Remember(before, after Stamp, segments map[string]Stamp, tail Tail, verifiedAt time.Time) bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if after.Counter != before.Counter+1 || after.Volume != before.Volume || after.FileID != before.FileID || !tail.valid(len(segments)) || verifiedAt.IsZero() {
		m.last = snapshot{}
		return false
	}
	m.last = snapshot{after, maps.Clone(segments), tail, verifiedAt}
	return true
}

// A wall clock adjustment must never extend the verification window.
func withinWindow(wall, elapsed time.Duration) bool {
	const limit = 10 * time.Minute
	return wall >= 0 && wall < limit && elapsed >= 0 && elapsed < limit
}

func (m *Memory) Recall(now time.Time, db Stamp, segments map[string]Stamp) (Tail, bool) {
	if m == nil {
		return Tail{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.last
	wall := now.Round(0).Sub(s.verified.Round(0))
	elapsed := now.Sub(s.verified) // Uses monotonic time when available.
	if s.verified.IsZero() || !withinWindow(wall, elapsed) || db != s.db || !maps.Equal(segments, s.segments) {
		return Tail{}, false
	}
	return s.tail, true
}

func (m *Memory) VerifiedAt() (time.Time, bool) {
	if m == nil {
		return time.Time{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.last.verified, !m.last.verified.IsZero()
}

func (m *Memory) Forget() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.last = snapshot{}
	m.mu.Unlock()
}
