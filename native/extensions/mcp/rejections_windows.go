package mcp

import (
	"context"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"
)

// Per-handler sampling mirrors the installed service's process lifetime.
// Never use a URL, origin, client input or request body as an audit key.
type rejectionSampler struct {
	mu   sync.Mutex
	last map[int]time.Time
}

func (h *offlineHTTP) reject(w http.ResponseWriter, r *http.Request, status int) {
	if err := h.sampleRejection(r.Context(), status); err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if status == 401 {
		w.Header().Set("WWW-Authenticate", "Bearer")
		if r.ProtoMajor == 1 {
			w.Header().Set("Connection", "close")
		}
	}
	w.WriteHeader(status)
}

func (h *offlineHTTP) sampleRejection(ctx context.Context, status int) error {
	kind := "http.reject"
	switch status {
	case 401:
		kind = "http.auth"
	case 400, 403, 404, 405, 406, 408, 413, 415, 429:
	default:
		return ErrArguments
	}
	sampler := &h.rejections
	sampler.mu.Lock()
	defer sampler.mu.Unlock()
	now := h.now()
	if last, ok := sampler.last[status]; ok && !now.Before(last) && now.Sub(last) < time.Minute {
		return nil
	}
	event := auditEvent{
		Actor: "http", Action: kind, Outcome: strconv.Itoa(status),
		At: float64(now.Unix()) + float64(now.Nanosecond())/1e9,
	}
	err := h.queue.Service.DB.changeJournal(ctx, func(db connection, root *os.Root) error {
		return appendEvent(ctx, db, root, event)
	})
	if err != nil {
		return err
	}
	if sampler.last == nil {
		sampler.last = map[int]time.Time{}
	}
	sampler.last[status] = now
	return nil
}
