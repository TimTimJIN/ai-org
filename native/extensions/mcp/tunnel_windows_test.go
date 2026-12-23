package mcp

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"
	"time"
)

// Exercise a private TLS forwarding path with a fresh backend on each
// restart. Explicit transports prevent use of a workstation HTTP proxy.
func TestIsolatedTunnelRestart(t *testing.T) {
	q := contractFixture(t)
	var first string
	for round := 0; round < 2; round++ {
		result := forwardingRound(t, q)
		if round == 0 {
			first = result
		} else if first != result {
			t.Fatal("replay changed")
		}
		assertSnapshot(t, q.Service.DB, 1, 0, int64(3*(round+1)))
	}
	checkOutcomes(t, q.Service.DB, "http.reject:403=2,register_case:attempt=2,register_case:ok=2")
}
func forwardingRound(t *testing.T, q ResearchQueue) string {
	t.Helper()
	backend := httptest.NewServer(testHandler(t, q))
	defer backend.Close()
	u, e := url.Parse(backend.URL)
	if e != nil || u.Hostname() != "127.0.0.1" {
		t.Fatal("loopback required")
	}
	transport := &http.Transport{DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	proxy := httputil.NewSingleHostReverseProxy(u)
	proxy.Transport = transport
	proxy.ErrorHandler = func(w http.ResponseWriter, _ *http.Request, _ error) { w.WriteHeader(http.StatusBadGateway) }
	tunnel := httptest.NewTLSServer(proxy)
	defer tunnel.Close()
	client := tunnel.Client()
	client.Timeout = 5 * time.Second
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	post := func(origin string, want int) string {
		t.Helper()
		req := probeRequest(t, tunnel.URL, callRPC)
		req.Header.Set("Origin", origin)
		res, e := client.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		defer res.Body.Close()
		b, e := io.ReadAll(res.Body)
		if e != nil || res.StatusCode != want {
			t.Fatal(res.StatusCode, want, e)
		}
		return string(b)
	}
	if post("https://other.invalid", 403) != "" {
		t.Fatal("unexpected body")
	}
	got := post(probeOrigin, 200)
	if !strings.Contains(got, "draft_id") {
		t.Fatal("missing receipt")
	}
	backend.Close()
	if post(probeOrigin, 502) != "" {
		t.Fatal("backend offline")
	}
	tunnel.Close()
	req := probeRequest(t, tunnel.URL, callRPC)
	if res, e := client.Do(req); e == nil {
		res.Body.Close()
		t.Fatal("forwarder still reachable")
	}
	return got
}
