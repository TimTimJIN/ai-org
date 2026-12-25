package mcp

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"math/big"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

const ownerName = "google-oauth2|1234567890"

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

type issuer struct {
	t     *testing.T
	key   *rsa.PrivateKey
	v     *OwnerVerifier
	at    time.Time
	calls int
	fail  error
	jwks  string
}

func ownerPolicy() (OwnerPolicy, map[string]OfflineClient) {
	sum := sha256.Sum256([]byte(ownerName))
	return OwnerPolicy{Domain: "test.invalid.auth0.com", ClientID: "only-this-client", OwnerHash: hex.EncodeToString(sum[:]), LocalClient: "alpha", Scopes: []string{"cases:read"}},
		map[string]OfflineClient{"alpha": {Enabled: true, Project: "project", Scopes: []string{"cases:read", "cases:write", "pc:run"}}}
}

func newIssuer(t *testing.T) *issuer {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	policy, clients := ownerPolicy()
	v, err := NewOwnerVerifier(8766, policy, clients)
	if err != nil {
		t.Fatal(err)
	}
	i := &issuer{t: t, key: key, v: v, at: time.Unix(1_800_000_000, 0)}
	i.jwks = `{"keys":[` + jwk(&key.PublicKey, `"use":"sig","kid":"k1","alg":"RS256"`) + `]}`
	v.now = func() time.Time { return i.at }
	v.Fetch = func(ctx context.Context, url string) ([]byte, error) {
		if i.calls++; url != "https://test.invalid.auth0.com/.well-known/jwks.json" || ctx.Err() != nil {
			t.Error("fetch", url, ctx.Err())
		}
		return []byte(i.jwks), i.fail
	}
	return i
}

func jwk(key *rsa.PublicKey, rest string) string {
	return `{"kty":"RSA","n":"` + b64(key.N.Bytes()) + `","e":"` + b64(big.NewInt(int64(key.E)).Bytes()) + `",` + rest + `}`
}

func (i *issuer) sign(header, claims string) string {
	text := b64([]byte(header)) + "." + b64([]byte(claims))
	sum := sha256.Sum256([]byte(text))
	sig, err := rsa.SignPKCS1v15(nil, i.key, crypto.SHA256, sum[:])
	if err != nil {
		i.t.Fatal(err)
	}
	return text + "." + b64(sig)
}

// issue changes the claims of a good token. nil removes one.
func (i *issuer) issue(changes map[string]any) string {
	claims := map[string]any{"sub": ownerName, "iat": i.at.Unix(), "exp": i.at.Unix() + 300, "iss": i.v.Issuer, "aud": i.v.Resource, "scope": "cases:read", "azp": "only-this-client"}
	maps.Copy(claims, changes)
	maps.DeleteFunc(claims, func(_ string, v any) bool { return v == nil })
	b, _ := json.Marshal(claims)
	return i.sign(`{"alg":"RS256","kid":"k1","typ":"JWT"}`, string(b))
}

func (i *issuer) ok(token string) bool { _, ok := i.v.Verify(i.t.Context(), token); return ok }

func TestOwnerClaims(t *testing.T) {
	i := newIssuer(t)
	p, ok := i.v.Verify(t.Context(), i.issue(map[string]any{"scope": "cases:read pc:run cases:write"}))
	if !ok || p.Subject != "project" || p.ClientID != "alpha" || !slices.Equal(p.Scopes, []string{"cases:read"}) {
		t.Fatal(p, ok)
	}
	now := i.at.Unix()
	type m = map[string]any
	for n, good := range []m{{"aud": []string{"x", i.v.Resource}}, {"client_id": "only-this-client"}, {"azp": nil, "client_id": "only-this-client"}, {"nbf": now}, {"exp": now + 1}, {"jti": "x"}, {"iat": float64(now) - 0.5}, {"EXP": 1}} {
		if !i.ok(i.issue(good)) {
			t.Error("refused", n)
		}
	}
	for n, bad := range []m{{"iss": "https://other.invalid/"}, {"iss": nil}, {"iss": strings.TrimSuffix(i.v.Issuer, "/")}, {"aud": "urn:other"}, {"aud": nil}, {"aud": []any{i.v.Resource, 1}}, {"aud": []string{}},
		{"exp": 1}, {"exp": now}, {"exp": nil}, {"exp": "9999999999"}, {"exp": true}, {"exp": float64(now) + 60.5}, {"exp": 1e30}, {"jti": 1}, {"jti": []string{}}, {"iat": nil}, {"iat": now + 1}, {"nbf": now + 1}, {"nbf": "x"},
		{"azp": "other"}, {"client_id": "other"}, {"azp": nil}, {"client_id": 1}, {"sub": "google-oauth2|99999999"}, {"sub": nil}, {"sub": ownerName + "\n"}, {"sub": "auth0|1234567890"},
		{"scope": "pc:run"}, {"scope": []string{"cases:read"}}, {"scope": nil}, {"scope": "cases:reader"}} {
		if i.ok(i.issue(bad)) {
			t.Error("accepted", n, bad)
		}
	}
	for _, name := range []string{"jti", "exp", "iat", "nbf", "azp"} {
		if i.ok(i.issue(m{name: json.RawMessage("null")})) {
			t.Error("accepted null", name)
		}
	}
	// The kind of sign-in counts, not only the hash.
	sum := sha256.Sum256([]byte("auth0|1234567890"))
	i.v.policy.OwnerHash = hex.EncodeToString(sum[:])
	if i.ok(i.issue(m{"sub": "auth0|1234567890"})) {
		t.Error("accepted another kind of sign-in")
	}
	if i.calls != 1 {
		t.Error("asked for keys", i.calls)
	}
}

func TestOwnerSignature(t *testing.T) {
	i := newIssuer(t)
	good := i.issue(nil)
	parts := strings.Split(good, ".")
	claims, _ := base64.RawURLEncoding.DecodeString(parts[1])
	other := newIssuer(t)
	flipped := []byte(parts[2])
	flipped[0] ^= 1
	if !i.ok(good) {
		t.Fatal("refused")
	}
	for name, bad := range map[string]string{
		"empty": "", "two parts": parts[0] + "." + parts[1], "four parts": good + ".x", "no signature": parts[0] + "." + parts[1] + ".", "flipped": parts[0] + "." + parts[1] + "." + string(flipped),
		"other key": other.sign(`{"alg":"RS256","kid":"k1"}`, string(claims)), "other claims": parts[0] + "." + b64([]byte(strings.Replace(string(claims), "300", "301", 1)+" ")) + "." + parts[2],
		"none": b64([]byte(`{"alg":"none","kid":"k1"}`)) + "." + parts[1] + ".", "hmac": i.sign(`{"alg":"HS256","kid":"k1"}`, string(claims)), "no alg": i.sign(`{"kid":"k1"}`, string(claims)),
		"upper alg": i.sign(`{"ALG":"RS256","kid":"k1"}`, string(claims)), "no kid": i.sign(`{"alg":"RS256"}`, string(claims)), "number kid": i.sign(`{"alg":"RS256","kid":1}`, string(claims)),
		"crit": i.sign(`{"alg":"RS256","kid":"k1","crit":["x"]}`, string(claims)), "unencoded": i.sign(`{"alg":"RS256","kid":"k1","b64":false}`, string(claims)), "line end": good + "\n", "line end inside": parts[0] + "\r\n." + parts[1] + "." + parts[2], "header list": i.sign(`[]`, string(claims)), "claims list": i.sign(`{"alg":"RS256","kid":"k1"}`, `[]`), "claims null": i.sign(`{"alg":"RS256","kid":"k1"}`, `null`),
		"padding": parts[0] + "=." + parts[1] + "." + parts[2], "long": i.issue(map[string]any{"x": strings.Repeat("a", 8192)}), "space": " " + good,
	} {
		if i.ok(bad) {
			t.Error("accepted", name)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, ok := i.v.Verify(ctx, good); ok {
		t.Error("answered a caller that left")
	}
}

func TestOwnerKeys(t *testing.T) {
	i := newIssuer(t)
	step := func(name string, after time.Duration, want bool, calls int) {
		t.Helper()
		i.at = i.at.Add(after)
		if got := i.ok(i.issue(nil)); got != want || i.calls != calls {
			t.Error(name, got, i.calls)
		}
	}
	step("first", 0, true, 1)
	step("kept", 299*time.Second, true, 1)
	unknown := func(calls int) {
		t.Helper()
		if i.ok(i.sign(`{"alg":"RS256","kid":"made-up"}`, `{}`)) || i.calls != calls {
			t.Error("unknown key", i.calls)
		}
	}
	unknown(2)
	unknown(2) // Not a request each.
	i.at = i.at.Add(30 * time.Second)
	if i.ok(i.sign(`{"alg":"RS256","kid":""}`, `{}`)) || i.calls != 2 {
		t.Error("asked for a key without a name")
	}
	i.at = i.at.Add(-30 * time.Second)
	step("still kept", 0, true, 2)
	i.fail = errors.New("offline")
	step("expired and offline", 300*time.Second, false, 3)
	i.fail = nil
	step("too early", 29*time.Second, false, 3)
	step("again", time.Second, true, 4)
	i.jwks = "{"
	unknown(4)
	i.at = i.at.Add(30 * time.Second)
	unknown(5)
	step("a bad answer changes nothing", 0, true, 5)

	pub := &i.key.PublicKey
	small, _ := rsa.GenerateKey(rand.Reader, 1024)
	for text, want := range map[string]int{
		jwk(pub, `"use":"sig","kid":"a"`): 1, jwk(pub, `"use":"enc","kid":"a"`): 0, jwk(pub, `"use":"sig","kid":"a","alg":"RS512"`): 0, `{"kty":"EC","use":"sig","kid":"a"}`: 0, jwk(pub, `"kid":"a"`): 0,
		jwk(pub, `"use":"sig"`): -1, jwk(&small.PublicKey, `"use":"sig","kid":"a"`): -1, `{"kty":"RSA","use":"sig","kid":"a","n":"!","e":"AQAB"}`: -1,
		strings.Replace(jwk(pub, `"use":"sig","kid":"a"`), `"e":"AQAB"`, `"e":"AQ"`, 1): -1, strings.Replace(jwk(pub, `"use":"sig","kid":"a"`), `"e":"AQAB"`, `"e":"AQAAAAE"`, 1): -1, strings.Replace(jwk(pub, `"use":"sig","kid":"a"`), `"e":"AQAB"`, `"e":"AQAA"`, 1): -1,
		strings.Replace(jwk(pub, `"use":"sig","kid":"a"`), `"e":"AQAB"`, `"e":"_____w"`, 1): -1, strings.Replace(jwk(pub, `"use":"sig","kid":"a"`), `"e":"AQAB"`, `"e":"AQAB!"`, 1): -1, strings.Replace(jwk(pub, `"use":"sig","kid":"a"`), `","e"`, `!","e"`, 1): -1,
		jwk(&rsa.PublicKey{N: new(big.Int).SetBit(new(big.Int).Set(pub.N), 8200, 1), E: 65537}, `"use":"sig","kid":"a"`): -1,
	} {
		keys, err := signingKeys([]byte(`{"keys":[` + text + `]}`))
		if (err != nil) != (want < 0) || err == nil && len(keys) != want {
			t.Error(text[:40], text[len(text)-40:], len(keys), err)
		}
	}
	if keys, err := signingKeys([]byte(`{}`)); err != nil || len(keys) != 0 {
		t.Error(keys, err)
	}
}

func TestOwnerPolicy(t *testing.T) {
	for n, change := range []func(*OwnerPolicy, map[string]OfflineClient){
		func(p *OwnerPolicy, _ map[string]OfflineClient) { p.Scopes = []string{"pc:run"} }, func(p *OwnerPolicy, _ map[string]OfflineClient) { p.Scopes = nil },
		func(p *OwnerPolicy, _ map[string]OfflineClient) { p.Scopes = []string{"cases:read", "research:run"} }, // Not of the local client.
		func(p *OwnerPolicy, _ map[string]OfflineClient) { p.Domain = "attacker.invalid" }, func(p *OwnerPolicy, _ map[string]OfflineClient) { p.Domain = "x/.auth0.com" }, func(p *OwnerPolicy, _ map[string]OfflineClient) { p.Domain += "\n" },
		func(p *OwnerPolicy, _ map[string]OfflineClient) { p.LocalClient = "missing" }, func(p *OwnerPolicy, c map[string]OfflineClient) { p.LocalClient = "al pha"; c["al pha"] = c["alpha"] }, func(p *OwnerPolicy, _ map[string]OfflineClient) { p.OwnerHash = "" }, func(p *OwnerPolicy, _ map[string]OfflineClient) { p.ClientID = "short" },
		func(_ *OwnerPolicy, c map[string]OfflineClient) { x := c["alpha"]; x.Enabled = false; c["alpha"] = x }, func(_ *OwnerPolicy, c map[string]OfflineClient) { x := c["alpha"]; x.Project = ""; c["alpha"] = x },
	} {
		p, c := ownerPolicy()
		change(&p, c)
		if v, err := NewOwnerVerifier(8766, p, c); err == nil || v != nil {
			t.Error("accepted", n)
		}
	}
	p, c := ownerPolicy()
	for _, port := range []int{0, 1023, 65536} {
		if _, err := NewOwnerVerifier(port, p, c); err == nil {
			t.Error("port", port)
		}
	}
	if v, err := NewOwnerVerifier(8766, p, c); err != nil || v.Resource != "http://127.0.0.1:8766/mobile/mcp" || v.Issuer != "https://test.invalid.auth0.com/" {
		t.Error(v, err)
	}
}

func TestOwnerFetch(t *testing.T) {
	status, body := 200, "keys"
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path == "/moved" || r.Header.Get("Authorization") != "" {
			t.Error("request", r.Method, r.URL)
		}
		w.Header().Set("Location", "/moved")
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
	defer s.Close()
	if b, err := fetchKeys(t.Context(), s.Client(), s.URL); err != nil || string(b) != "keys" {
		t.Fatal(b, err)
	}
	if _, err := FetchKeys(t.Context(), "https://a b/"); err == nil {
		t.Error("no address")
	}
	if _, err := FetchKeys(t.Context(), s.URL); err == nil {
		t.Error("trusted an unknown certificate")
	}
	for _, status = range []int{302, 404, 500} {
		if _, err := fetchKeys(t.Context(), s.Client(), s.URL); err == nil {
			t.Error(status)
		}
	}
	status, body = 200, strings.Repeat("a", 1<<20+1)
	if _, err := fetchKeys(t.Context(), s.Client(), s.URL); err == nil {
		t.Error("too large")
	}
}

// Callers that come together share one request, and one that leaves while the
// keys are read does not spoil it for the others.
func TestOwnerTogether(t *testing.T) {
	i := newIssuer(t)
	token, reply, asked := i.issue(nil), i.v.Fetch, make(chan struct{})
	goOn := make(chan struct{})
	i.v.Fetch = func(ctx context.Context, url string) ([]byte, error) {
		close(asked)
		<-goOn
		if d, ok := ctx.Deadline(); !ok || time.Until(d) > 5*time.Second {
			t.Error("waits without a limit")
		}
		return reply(ctx, url) // Fails the test if its context has ended.
	}
	ctx, cancel := context.WithCancel(t.Context())
	results := make(chan bool, 9)
	go func() { _, ok := i.v.Verify(ctx, token); results <- ok }()
	<-asked
	for range 8 {
		go func() { _, ok := i.v.Verify(t.Context(), token); results <- ok }()
	}
	cancel()
	close(goOn)
	for range 9 {
		if !<-results {
			t.Error("refused")
		}
	}
	if i.calls != 1 {
		t.Error("requests", i.calls)
	}
}
