package mcp

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"
	"time"
)

const probeOrigin = "https://probe.invalid"

func testHandler(t *testing.T, q ResearchQueue) *offlineHTTP {
	t.Helper()
	h, e := q.OfflineHTTP(probeOrigin, func(_ context.Context, ticket string) (Principal, bool) {
		if ticket == "readonly" {
			return Principal{"one", "reader", []string{"cases:read"}}, true
		}
		return streamUser, ticket == "fixture"
	})
	if e != nil {
		t.Fatal(e)
	}
	return h.(*offlineHTTP)
}
func probeRequest(t *testing.T, endpoint, body string) *http.Request {
	t.Helper()
	r, e := http.NewRequest("POST", endpoint+"/mcp", strings.NewReader(body))
	if e != nil {
		t.Fatal(e)
	}
	r.Host = "probe.invalid"
	r.Header.Set("Origin", probeOrigin)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	r.Header.Set("Authorization", "Bearer fixture")
	return r
}
func TestHTTPProxy(t *testing.T) {
	q := contractFixture(t)
	upstream := httptest.NewServer(testHandler(t, q))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)
	proxy := httptest.NewTLSServer(httputil.NewSingleHostReverseProxy(u))
	defer proxy.Close()
	client := proxy.Client()
	client.Timeout = 5 * time.Second
	post := func(body, role string, want int) string {
		t.Helper()
		req := probeRequest(t, proxy.URL, body)
		req.Header.Set("Authorization", "Bearer "+role)
		response, e := client.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		defer response.Body.Close()
		checkResponseHeaders(t, response.Header)
		b, e := io.ReadAll(response.Body)
		if e != nil || response.StatusCode != want || response.Header.Get("Cache-Control") != "no-store" {
			t.Fatal(response.StatusCode, e)
		}
		return string(b)
	}
	if !strings.Contains(post(initRPC, "fixture", 200), "protocolVersion") {
		t.Fatal("initialize")
	}
	if post(readyRPC, "fixture", 202) != "" {
		t.Fatal("notification")
	}
	if !strings.Contains(post(callRPC, "readonly", 200), `"isError":true`) {
		t.Fatal("permissions")
	}
	assertSnapshot(t, q.Service.DB, 0, 0, 1)
	first := post(callRPC, "fixture", 200)
	if !strings.Contains(first, "draft_id") || post(callRPC, "fixture", 200) != first {
		t.Fatal("replay")
	}
	if post(callRPC, "invalid", 401) != "" {
		t.Fatal("unverified")
	}
	assertSnapshot(t, q.Service.DB, 1, 0, 6)
}
func TestHTTPReject(t *testing.T) {
	q := contractFixture(t)
	h := testHandler(t, q)
	for _, tc := range []struct {
		code   int
		change func(*http.Request)
	}{
		{403, func(r *http.Request) { r.Host = "else.invalid" }},
		{403, func(r *http.Request) { r.Header.Add("Origin", probeOrigin) }},
		{403, func(r *http.Request) { r.Header.Set("Origin", "null") }},
		{401, func(r *http.Request) { r.Header.Add("Authorization", "Bearer fixture") }},
		{401, func(r *http.Request) { r.Header.Del("Authorization"); r.Header.Set("Forwarded", "for=127.0.0.1") }},
		{404, func(r *http.Request) { r.URL.RawQuery = "extra=1" }},
		{405, func(r *http.Request) { r.Method = "GET" }},
		{400, func(r *http.Request) { r.Header.Set("MCP-Protocol-Version", "unknown") }},
		{406, func(r *http.Request) { r.Header.Set("Accept", "application/json, text/event-stream;q=0.0") }},
		{415, func(r *http.Request) { r.Header.Add("Content-Type", "text/plain") }},
		{413, func(r *http.Request) { r.ContentLength = 65537 }},
		{413, func(r *http.Request) {
			r.ContentLength = -1
			r.Body = io.NopCloser(strings.NewReader(strings.Repeat(" ", 65537)))
		}},
	} {
		req := probeRequest(t, probeOrigin, callRPC)
		tc.change(req)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != tc.code || w.Body.Len() != 0 {
			t.Fatal(w.Code, tc.code)
		}
	}
	assertSnapshot(t, q.Service.DB, 0, 0, 8)
	checkOutcomes(t, q.Service.DB, "http.auth:401=1,http.reject:400=1,http.reject:403=1,http.reject:404=1,http.reject:405=1,http.reject:406=1,http.reject:413=1,http.reject:415=1")
}
func TestHTTPQuota(t *testing.T) {
	h := testHandler(t, contractFixture(t))
	now := time.Unix(1000, 0)
	h.now = func() time.Time { return now }
	for key, limit := range map[string]int{"": 60, "client": 120} {
		for i := 0; i < limit; i++ {
			release, ok := h.acquire(key)
			if !ok {
				t.Fatal(i)
			}
			release()
		}
		if _, ok := h.acquire(key); ok {
			t.Fatal("quota")
		}
	}
	now = now.Add(time.Minute)
	var releases []func()
	for i := 0; i < 4; i++ {
		release, ok := h.acquire("client")
		if !ok {
			t.Fatal(i)
		}
		releases = append(releases, release)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, probeRequest(t, probeOrigin, callRPC))
	if w.Code != 429 {
		t.Fatal(w.Code)
	}
	for _, release := range releases {
		release()
	}
	if len(h.lanes) != 1 {
		t.Fatal("expired bucket")
	}
}
