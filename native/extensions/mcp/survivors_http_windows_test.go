package mcp

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestSurvivorHTTPOrigin(t *testing.T) {
	q := contractFixture(t)
	verify := func(context.Context, string) (Principal, bool) { return streamUser, true }
	for _, origin := range []string{"", "https://", "https://a b", "http://probe.invalid", "https://probe.invalid/", "https://probe.invalid/x", "https://u@probe.invalid", "HTTPS://probe.invalid"} {
		if h, err := q.OfflineHTTP(origin, verify); err == nil || h != nil {
			t.Error("accepted", origin)
		}
	}
	if h, err := q.OfflineHTTP(probeOrigin, nil); err == nil || h != nil {
		t.Error("accepted no verifier")
	}
}

// Only the header decides here: the verifier would accept every ticket.
func TestSurvivorHTTPCaller(t *testing.T) {
	h := testHandler(t, contractFixture(t))
	who := streamUser
	h.verify = func(context.Context, string) (Principal, bool) { return who, true }
	caller := func(value string) bool {
		r := httptest.NewRequest("POST", probeOrigin+"/mcp", nil)
		r.Header.Set("Authorization", value)
		_, ok := h.caller(r)
		return ok
	}
	long := strings.Repeat("a", 1024-len("Bearer "))
	for _, good := range []string{"Bearer x", "bearer x", "Bearer " + long} {
		if !caller(good) {
			t.Error("refused", good[:8])
		}
	}
	for _, bad := range []string{"", "Bearer", "Bearer ", "Basic x", "x", "Bearer  x", "Bearer x y", "Bearer x\ty", "Bearer " + long + "a"} {
		if caller(bad) {
			t.Errorf("accepted %.12q", bad)
		}
	}
	for _, who = range []Principal{{Subject: "one"}, {ClientID: "reader"}} {
		if caller("Bearer x") {
			t.Error("accepted", who)
		}
	}
}

func TestSurvivorHTTPHeaders(t *testing.T) {
	h := testHandler(t, contractFixture(t))
	for n, tc := range []struct {
		code   int
		change func(http.Header)
	}{
		{200, func(http.Header) {}},
		{200, func(r http.Header) { r.Del("Origin") }},
		{200, func(r http.Header) { r.Set("Mcp-Protocol-Version", "2025-06-18") }},
		{200, func(r http.Header) { r.Set("Accept", "application/json;q=1, text/event-stream;q=0.1") }},
		{400, func(r http.Header) { r["Mcp-Protocol-Version"] = []string{"2025-06-18", "2025-06-18"} }},
		{406, func(r http.Header) { r.Set("Accept", "application/json;q=2, text/event-stream") }},
		{406, func(r http.Header) { r.Set("Accept", "application/json;q=x, text/event-stream") }},
		{406, func(r http.Header) { r.Set("Accept", "application/json; =, text/event-stream") }},
		{415, func(r http.Header) { r.Set("Content-Encoding", "gzip") }},
		{415, func(r http.Header) { r.Set("Content-Type", "text/plain") }},
		{415, func(r http.Header) { r.Set("Content-Type", "application/json; =") }},
		{415, func(r http.Header) { r.Del("Content-Type") }},
	} {
		r := probeRequest(t, probeOrigin, initRPC)
		tc.change(r.Header)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Error(n, w.Code, tc.code)
		}
	}
	r := probeRequest(t, probeOrigin, initRPC)
	r.Method = "GET"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 405 || w.Header().Get("Allow") != "POST" {
		t.Error("allow", w.Code, w.Header())
	}
}

func TestSurvivorHTTPLanes(t *testing.T) {
	h := testHandler(t, contractFixture(t))
	now := time.Unix(1000, 0)
	h.now = func() time.Time { return now }
	// Bodies still being read count after their minute has passed.
	for range 4 {
		if _, ok := h.acquire("slow"); !ok {
			t.Fatal("refused")
		}
	}
	now = now.Add(2 * time.Minute)
	if _, ok := h.acquire("slow"); ok {
		t.Error("forgot open bodies")
	}
	for i := len(h.lanes); i < 2048; i++ {
		if _, ok := h.acquire("c" + strconv.Itoa(i)); !ok {
			t.Fatal("lane", i)
		}
	}
	if _, ok := h.acquire("one more"); ok || len(h.lanes) != 2048 {
		t.Error("lanes", len(h.lanes))
	}
}

type deadlineWriter struct {
	*httptest.ResponseRecorder
	set []time.Time
}

func (w *deadlineWriter) SetReadDeadline(at time.Time) error { w.set = append(w.set, at); return nil }

type panicBody struct{}

func (panicBody) Read([]byte) (int, error) { panic("body") }
func (panicBody) Close() error             { return nil }

func TestSurvivorHTTPBody(t *testing.T) {
	h := testHandler(t, contractFixture(t))
	w := &deadlineWriter{ResponseRecorder: httptest.NewRecorder()}
	start := time.Now()
	h.ServeHTTP(w, probeRequest(t, probeOrigin, initRPC))
	if w.Code != 200 || len(w.set) != 2 || w.set[0].Before(start.Add(9*time.Second)) || w.set[0].After(time.Now().Add(10*time.Second)) || !w.set[1].IsZero() {
		t.Error("deadline", w.Code, w.set)
	}
	// A reader that fails hard gives its place back.
	r := probeRequest(t, probeOrigin, initRPC)
	r.Body = panicBody{}
	func() {
		defer func() { _ = recover() }()
		h.ServeHTTP(httptest.NewRecorder(), r)
	}()
	for id, l := range h.lanes {
		if l.bodies != 0 {
			t.Error("kept a place", id, l.bodies)
		}
	}
}

func TestSurvivorOwnerEncoding(t *testing.T) {
	i := newIssuer(t)
	now := strconv.FormatInt(i.at.Unix(), 10)
	end := strconv.FormatInt(i.at.Unix()+300, 10)
	claims := func(extra string) string {
		return `{"sub":"` + ownerName + `","iat":` + now + `,"exp":` + end + `,"iss":"` + i.v.Issuer + `","aud":"` + i.v.Resource + `","scope":"cases:read","azp":"only-this-client"` + extra + `}`
	}
	header := `{"alg":"RS256","kid":"k1"}`
	if !i.ok(i.sign(header, claims(""))) {
		t.Fatal("refused a good token")
	}
	for name, token := range map[string]string{
		"header escape": i.sign(`{"alg":"RS256","kid":"k1","x":"\ud800"}`, claims("")),
		"claims escape": i.sign(header, claims(`,"x":"\ud800"`)),
		"header utf8":   i.sign("{\"alg\":\"RS256\",\"kid\":\"k1\",\"x\":\"\xff\"}", claims("")),
		"claims utf8":   i.sign(header, claims(",\"x\":\"\xff\"")),
		"header list":   i.sign(`[]`, claims("")),
		"claims list":   i.sign(header, `[]`),
	} {
		if i.ok(token) {
			t.Error("accepted", name)
		}
	}
	// Signed, whole groups, then one character that is not base64url.
	for len(header)%3 != 0 {
		header += " "
	}
	text := b64([]byte(header)) + "!." + b64([]byte(claims("")))
	sum := sha256.Sum256([]byte(text))
	sig, err := rsa.SignPKCS1v15(nil, i.key, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	if i.ok(text + "." + b64(sig)) {
		t.Error("accepted a broken header part")
	}
}

func TestSurvivorOwnerKeySet(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 3072)
	if err != nil {
		t.Fatal(err)
	}
	good := jwk(&key.PublicKey, `"use":"sig","kid":"a"`)
	if keys, err := signingKeys([]byte(`{"keys":[` + good + `]}`)); err != nil || len(keys) != 1 {
		t.Fatal(len(keys), err)
	}
	for name, raw := range map[string]string{
		"not a list": `{"keys":1}`,
		"escape":     `{"keys":[` + good + `],"x":"\ud800"}`,
		"modulus":    `{"keys":[` + strings.Replace(good, `","e"`, `!","e"`, 1) + `]}`,
	} {
		if keys, err := signingKeys([]byte(raw)); err == nil {
			t.Error("accepted", name, len(keys))
		}
	}
}
