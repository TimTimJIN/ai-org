package mcp

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// OwnerPolicy maps the one owner of an outside sign-in to one local client.
type OwnerPolicy struct {
	Domain, ClientID, OwnerHash, LocalClient string
	Scopes                                   []string // What the owner gets, whatever the token says.
}

// OwnerVerifier accepts access tokens of the outside issuer for the owner only.
// Fetch reads the public keys of the issuer. Nothing of a token is stored.
type OwnerVerifier struct {
	Issuer, Resource string
	Fetch            func(ctx context.Context, url string) ([]byte, error)

	policy         OwnerPolicy
	project        string
	now            func() time.Time
	mu             sync.Mutex
	keys           map[string]*rsa.PublicKey
	expires, retry time.Time
}

var (
	ownerDomain  = regexp.MustCompile(`\A[a-z0-9-]+(\.[a-z0-9-]+)*\.auth0\.com\z`)
	ownerClient  = regexp.MustCompile(`\A[A-Za-z0-9_-]{8,128}\z`)
	ownerHash    = regexp.MustCompile(`\A[a-f0-9]{64}\z`)
	ownerSubject = regexp.MustCompile(`\Agoogle-oauth2\|[0-9]{5,40}\z`)
	errToken     = errors.New("token refused")
)

// NewOwnerVerifier refuses any policy that is wider than the local client's.
func NewOwnerVerifier(port int, p OwnerPolicy, clients map[string]OfflineClient) (*OwnerVerifier, error) {
	local := clients[p.LocalClient]
	if port < 1024 || port > 65535 || !ownerDomain.MatchString(p.Domain) || !ownerClient.MatchString(p.ClientID) || !ownerHash.MatchString(p.OwnerHash) ||
		!projectID.MatchString(p.LocalClient) || !local.Enabled || !projectID.MatchString(local.Project) || len(p.Scopes) == 0 {
		return nil, ErrArguments
	}
	scopes, _ := json.Marshal(p.Scopes)
	if _, ok := permittedScopes(fields{"scopes": scopes}, local.Scopes); !ok {
		return nil, ErrArguments
	}
	p.Scopes = slices.Clone(p.Scopes)
	return &OwnerVerifier{Issuer: "https://" + p.Domain + "/", Resource: fmt.Sprintf("http://127.0.0.1:%d/mobile/mcp", port),
		Fetch: FetchKeys, policy: p, project: local.Project, now: time.Now}, nil
}

// FetchKeys uses no proxy settings of the environment and follows no redirect.
func FetchKeys(ctx context.Context, url string) ([]byte, error) {
	transport := &http.Transport{TLSHandshakeTimeout: 5 * time.Second, DisableKeepAlives: true}
	return fetchKeys(ctx, &http.Client{Transport: transport}, url)
}

func fetchKeys(ctx context.Context, client *http.Client, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, errors.New(res.Status)
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20+1))
	if err == nil && len(raw) > 1<<20 {
		err = errors.New("keys too large")
	}
	return raw, err
}

// Verify is an OfflineVerifier. It does not say why a token is refused.
func (v *OwnerVerifier) Verify(ctx context.Context, token string) (Principal, bool) {
	if ctx.Err() != nil || v.check(ctx, token) != nil {
		return Principal{}, false
	}
	return Principal{Subject: v.project, ClientID: v.policy.LocalClient, Scopes: slices.Clone(v.policy.Scopes)}, true
}

func (v *OwnerVerifier) check(ctx context.Context, token string) error {
	parts := strings.Split(token, ".")
	// The decoder would skip line ends.
	if len(token) > 8192 || len(parts) != 3 || strings.ContainsAny(token, "\r\n") {
		return errToken
	}
	var raw [3][]byte
	for i, part := range parts {
		var err error
		if raw[i], err = base64.RawURLEncoding.Strict().DecodeString(part); err != nil {
			return errToken
		}
	}
	// Exact names: a struct would also accept "ALG".
	var header, claims map[string]json.RawMessage
	if !validRecord(raw[0]) || json.Unmarshal(raw[0], &header) != nil {
		return errToken
	}
	kid := fields(header).str("kid")
	_, extended := header["crit"]
	_, unencoded := header["b64"]
	if extended || unencoded || fields(header).str("alg") != "RS256" || kid == "" {
		return errToken
	}
	key, err := v.key(ctx, kid)
	if err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(key, crypto.SHA256, sum[:], raw[2]) != nil {
		return errToken
	}
	if !validRecord(raw[1]) || json.Unmarshal(raw[1], &claims) != nil || !v.live(claims) || !v.owner(claims) {
		return errToken
	}
	return nil
}

func (v *OwnerVerifier) live(claims fields) bool {
	now := float64(v.now().Unix())
	at := func(name string) (float64, bool) {
		var n *float64
		if json.Unmarshal(claims[name], &n) != nil || n == nil {
			return 0, false
		}
		return math.Trunc(*n), true
	}
	exp, hasEnd := at("exp")
	iat, hasStart := at("iat")
	var end int64 // Whole seconds only.
	if !hasEnd || !hasStart || exp <= now || iat > now || json.Unmarshal(claims["exp"], &end) != nil {
		return false
	}
	var id *string
	if raw, present := claims["jti"]; present && (json.Unmarshal(raw, &id) != nil || id == nil) {
		return false
	}
	if _, present := claims["nbf"]; present {
		if nbf, ok := at("nbf"); !ok || nbf > now {
			return false
		}
	}
	return true
}

func (v *OwnerVerifier) owner(claims fields) bool {
	var audience []string
	if one := claims.str("aud"); one != "" {
		audience = []string{one}
	} else if json.Unmarshal(claims["aud"], &audience) != nil {
		return false
	}
	sub := claims.str("sub")
	sum := sha256.Sum256([]byte(sub))
	if claims.str("iss") != v.Issuer || !slices.Contains(audience, v.Resource) || !ownerSubject.MatchString(sub) ||
		subtle.ConstantTimeCompare([]byte(hex.EncodeToString(sum[:])), []byte(v.policy.OwnerHash)) != 1 {
		return false
	}
	named := false
	for _, name := range []string{"azp", "client_id"} {
		if _, present := claims[name]; present {
			if named = true; claims.str(name) != v.policy.ClientID {
				return false
			}
		}
	}
	granted := strings.Fields(claims.str("scope"))
	return named && !slices.ContainsFunc(v.policy.Scopes, func(s string) bool { return !slices.Contains(granted, s) })
}

// key keeps the keys for five minutes and asks at most every 30 seconds, so
// that made-up key names cannot cause a request each.
func (v *OwnerVerifier) key(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	now := v.now()
	if key := v.keys[kid]; key != nil && now.Before(v.expires) {
		return key, nil
	}
	if now.Before(v.retry) {
		return nil, errToken
	}
	v.retry = now.Add(30 * time.Second)
	// A caller that hangs up must not use up the only attempt.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	raw, err := v.Fetch(ctx, v.Issuer+".well-known/jwks.json")
	if err != nil {
		return nil, errToken
	}
	keys, err := signingKeys(raw)
	if err != nil {
		return nil, err
	}
	v.keys, v.expires = keys, now.Add(5*time.Minute)
	if key := keys[kid]; key != nil {
		return key, nil
	}
	return nil, errToken
}

func signingKeys(raw []byte) (map[string]*rsa.PublicKey, error) {
	var set struct {
		Keys []fields `json:"keys"`
	}
	if !validRecord(raw) || json.Unmarshal(raw, &set) != nil {
		return nil, errToken
	}
	keys := map[string]*rsa.PublicKey{}
	for _, k := range set.Keys {
		_, named := k["alg"]
		if k.str("use") != "sig" || k.str("kty") != "RSA" || named && k.str("alg") != "RS256" {
			continue
		}
		n, e1 := base64.RawURLEncoding.DecodeString(k.str("n"))
		e, e2 := base64.RawURLEncoding.DecodeString(k.str("e"))
		key := &rsa.PublicKey{N: new(big.Int).SetBytes(n)}
		if len(e) <= 4 {
			key.E = int(new(big.Int).SetBytes(e).Int64())
		}
		if e1 != nil || e2 != nil || k.str("kid") == "" || key.N.BitLen() < 2048 || key.N.BitLen() > 8192 || key.E < 3 || key.E%2 == 0 || key.E > math.MaxInt32 {
			return nil, errToken
		}
		keys[k.str("kid")] = key
	}
	return keys, nil
}
