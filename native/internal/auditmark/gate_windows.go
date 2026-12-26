package auditmark

import (
	"container/list"
	"context"
	"path/filepath"
	"strings"
	"sync"
)

var gates sync.Map

func GateFor(path string) *Gate {
	key := strings.ToLower(filepath.Clean(path))
	g, _ := gates.LoadOrStore(key, new(Gate))
	return g.(*Gate)
}

// The front of the queue owns the gate.
type Gate struct {
	mu    sync.Mutex
	queue list.List
}

func (g *Gate) Acquire(ctx context.Context) (func(), error) {
	if ctx == nil || g == nil {
		return nil, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ready := make(chan struct{})
	g.mu.Lock()
	entry := g.queue.PushBack(ready)
	if entry == g.queue.Front() {
		close(ready)
	}
	g.mu.Unlock()

	release := sync.OnceFunc(func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		owner := entry == g.queue.Front()
		g.queue.Remove(entry)
		if owner && g.queue.Len() > 0 {
			close(g.queue.Front().Value.(chan struct{}))
		}
	})
	select {
	case <-ready:
	case <-ctx.Done():
	}
	// Cancellation can coincide with handoff.
	if err := ctx.Err(); err != nil {
		release()
		return nil, err
	}
	return release, nil
}
