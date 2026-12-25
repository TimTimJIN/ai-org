package mcp

import (
	"context"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// OfflineVerifier is supplied by the isolated host. No live token source is
// loaded by the HTTP probe. Each request must independently resolve a caller.
type OfflineVerifier func(context.Context, string) (Principal, bool)

type offlineHTTP struct {
	rejections rejectionSampler
	queue      ResearchQueue
	origin     string
	host       string
	verify     OfflineVerifier
	mu         sync.Mutex
	lanes      map[string]*httpLane
	now        func() time.Time
	longest    int // Of the authorization header.
}
type httpLane struct {
	recent []time.Time
	bodies int
}

// OfflineHTTP implements only stateless JSON POST. It never binds a port.
func (q ResearchQueue) OfflineHTTP(origin string, verify OfflineVerifier) (http.Handler, error) {
	u, e := url.Parse(origin)
	if e != nil || u.Host == "" || u.Scheme != "https" || origin != "https://"+u.Host || verify == nil {
		return nil, ErrArguments
	}
	return &offlineHTTP{queue: q, origin: origin, host: u.Host, verify: verify, lanes: make(map[string]*httpLane), now: time.Now, longest: 1024}, nil
}

func (h *offlineHTTP) acquire(client string) (func(), bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.now()
	for id, l := range h.lanes {
		for len(l.recent) > 0 && !l.recent[0].After(now.Add(-time.Minute)) {
			l.recent = l.recent[1:]
		}
		if len(l.recent) == 0 && l.bodies == 0 {
			delete(h.lanes, id)
		}
	}
	l := h.lanes[client]
	if l == nil {
		if len(h.lanes) >= 2048 {
			return nil, false
		}
		l = &httpLane{}
		h.lanes[client] = l
	}
	limit := 120
	if client == "" || client == openLane {
		limit = 60
	}
	if len(l.recent) >= limit || l.bodies >= 4 {
		return nil, false
	}
	l.recent = append(l.recent, now)
	l.bodies++
	return func() { h.mu.Lock(); l.bodies--; h.mu.Unlock() }, true
}
func (h *offlineHTTP) caller(r *http.Request) (Principal, bool) {
	auth := r.Header.Values("Authorization")
	if len(auth) != 1 || len(auth[0]) > h.longest {
		return Principal{}, false
	}
	scheme, token, ok := strings.Cut(auth[0], " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" || strings.ContainsAny(token, " \t") {
		return Principal{}, false
	}
	p, ok := h.verify(r.Context(), token)
	if !ok || p.ClientID == "" || p.Subject == "" {
		return Principal{}, false
	}
	return p, true
}
func (h *offlineHTTP) validate(r *http.Request) int {
	origins := r.Header.Values("Origin")
	if r.Host != h.host || len(origins) > 1 || len(origins) == 1 && origins[0] != h.origin {
		return 403
	}
	if r.URL.RequestURI() != "/mcp" {
		return 404
	}
	if r.Method != http.MethodPost {
		return 405
	}
	return 0
}
func acceptJSON(values []string) bool {
	var j, s bool
	for _, line := range values {
		for _, part := range strings.Split(line, ",") {
			kind, p, e := mime.ParseMediaType(part)
			if e != nil {
				continue
			}
			if q, ok := p["q"]; ok {
				v, e := strconv.ParseFloat(q, 64)
				if e != nil || !(v > 0 && v <= 1) {
					continue
				}
			}
			switch kind {
			case "application/json":
				j = true
			case "text/event-stream":
				s = true
			}
		}
	}
	return j && s
}
func mediaStatus(r *http.Request) int {
	v := r.Header.Values("Mcp-Protocol-Version")
	if len(v) > 1 || len(v) == 1 && v[0] != "2025-06-18" {
		return 400
	}
	mimeType, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if e != nil || mimeType != "application/json" || len(r.Header.Values("Content-Type")) != 1 || len(r.Header.Values("Content-Encoding")) != 0 {
		return 415
	}
	if !acceptJSON(r.Header.Values("Accept")) {
		return 406
	}
	return 0
}
func (h *offlineHTTP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	if code := h.validate(r); code != 0 {
		if code == 405 {
			w.Header().Set("Allow", "POST")
		}
		h.reject(w, r, code)
		return
	}
	p, ok := h.caller(r)
	release, allowed := h.acquire(p.ClientID)
	if !allowed {
		h.reject(w, r, 429)
		return
	}
	defer func() {
		if release != nil {
			release()
		}
	}()
	if !ok {
		release()
		release = nil
		h.reject(w, r, 401)
		return
	}
	if code := mediaStatus(r); code != 0 {
		release()
		release = nil
		h.reject(w, r, code)
		return
	}
	data, code := readBody(w, r)
	release()
	release = nil
	if code != 0 {
		h.reject(w, r, code)
		return
	}
	s := h.queue.OfflineSession(p)
	s.stateless = true
	reply := s.Handle(r.Context(), data)
	if reply == nil {
		w.WriteHeader(202)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(reply)
}
func readBody(w http.ResponseWriter, r *http.Request) ([]byte, int) {
	const max = 65536
	if r.ContentLength > max {
		return nil, 413
	}
	control := http.NewResponseController(w)
	if control.SetReadDeadline(time.Now().Add(10*time.Second)) == nil {
		defer control.SetReadDeadline(time.Time{})
	}
	b, e := io.ReadAll(http.MaxBytesReader(w, r.Body, max))
	if _, ok := e.(*http.MaxBytesError); ok {
		return nil, 413
	}
	if e != nil {
		return nil, 408
	}
	return b, 0
}
