//go:build !windows

package relay

import (
	"io"
	"os"
)

// Portable callers must serialize reservation changes through the relay lock.
func (t *pendingTicket) owns() bool {
	dir, initial, want := t.dir, t.original, t.want
	st, e := dir.Lstat(pending)
	if e != nil || !st.Mode().IsRegular() || !os.SameFile(initial, st) {
		return false
	}
	r, e := dir.Open(pending)
	if e != nil {
		return false
	}
	defer r.Close()
	current, e := r.Stat()
	if e != nil || !os.SameFile(initial, current) {
		return false
	}
	b, e := io.ReadAll(io.LimitReader(r, int64(len(want)+1)))
	return e == nil && string(b) == want
}
func (t *pendingTicket) release() bool {
	return t.owns() && t.dir.Remove(pending) == nil
}
