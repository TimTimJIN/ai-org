package mcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

func TestHTTPRejectionWindow(t *testing.T) {
	q := contractFixture(t)
	h := testHandler(t, q)
	now := time.Unix(1800000000, 0)
	h.now = func() time.Time { return now }
	req := probeRequest(t, probeOrigin, callRPC)
	req.Host = "untrusted.invalid"
	const n = 32
	results := make(chan *httptest.ResponseRecorder, n)
	for i := 0; i < n; i++ {
		go func() {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req.Clone(context.Background()))
			results <- w
		}()
	}
	for i := 0; i < n; i++ {
		w := <-results
		if w.Code != 403 || w.Body.Len() != 0 {
			t.Error(w.Code)
		}
		checkResponseHeaders(t, w.Header())
	}
	db := q.Service.DB
	assertSnapshot(t, db, 0, 0, 1)
	now = now.Add(time.Minute - time.Nanosecond)
	h.ServeHTTP(httptest.NewRecorder(), req)
	assertSnapshot(t, db, 0, 0, 1)
	now = now.Add(time.Nanosecond)
	h.ServeHTTP(httptest.NewRecorder(), req)
	assertSnapshot(t, db, 0, 0, 2)
	// A restart resets in-memory sampling without dropping the existing journal.
	testHandler(t, q).ServeHTTP(httptest.NewRecorder(), req)
	assertSnapshot(t, db, 0, 0, 3)
	checkOutcomes(t, db, "http.reject:403=3")
	if e := db.changeJournal(context.Background(), func(c connection, _ *os.Root) error {
		b, e := c.one("SELECT CAST(count(*) AS TEXT) FROM audit WHERE actor='http' AND project='' AND target=''")
		if e != nil || string(b) != "3" {
			return ErrAudit
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}
func checkResponseHeaders(t *testing.T, h http.Header) {
	t.Helper()
	if h.Get("Cache-Control") != "no-store" || h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Referrer-Policy") != "no-referrer" || h.Get("Content-Security-Policy") == "" {
		t.Error("missing response headers")
	}
}
func TestHTTPRejectionRetry(t *testing.T) {
	q := contractFixture(t)
	h := testHandler(t, q)
	req := probeRequest(t, probeOrigin, callRPC)
	req.Header.Del("Authorization")
	db := q.Service.DB
	h.queue.Service.DB.Path = db.Path + ".missing"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 503 || w.Body.Len() != 0 || len(h.rejections.last) != 0 {
		t.Fatal("lost audit failure", w.Code)
	}
	h.queue.Service.DB = db
	for i := 0; i < 2; i++ {
		w = httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != 401 || w.Header().Get("WWW-Authenticate") != "Bearer" || w.Header().Get("Connection") != "close" {
			t.Fatal("rejection", w.Code)
		}
	}
	assertSnapshot(t, db, 0, 0, 1)
	checkOutcomes(t, db, "http.auth:401=1")
}

type timeoutBody struct{}

func (timeoutBody) Read([]byte) (int, error) { return 0, os.ErrDeadlineExceeded }
func (timeoutBody) Close() error             { return nil }
func TestHTTPTimeoutAndLimit(t *testing.T) {
	q := contractFixture(t)
	h := testHandler(t, q)
	now := time.Unix(1800000000, 0)
	h.now = func() time.Time { return now }
	for i := 0; i < 122; i++ {
		req := probeRequest(t, probeOrigin, callRPC)
		req.Body = timeoutBody{}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		want := 408
		if i >= 120 {
			want = 429
		}
		if w.Code != want {
			t.Fatal(i, w.Code)
		}
	}
	assertSnapshot(t, q.Service.DB, 0, 0, 2)
	checkOutcomes(t, q.Service.DB, "http.reject:408=1,http.reject:429=1")
	now = now.Add(time.Minute)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, probeRequest(t, probeOrigin, callRPC))
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	assertSnapshot(t, q.Service.DB, 1, 0, 4)
}
