package mcp

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strconv"
	"time"
)

var verifierSyntax = regexp.MustCompile("^[a-zA-Z0-9._~-]{43,128}$")

// OfflineExchange accepts only pre-registered callbacks and verified clients.
// Consent and code issuance belong to the operator workflow, never this call.
type OfflineExchange struct {
	Access    OfflineAccess
	Redirects map[string][]string
}
type exchangeInput struct {
	client, redirect, verifier string
}

func challenge(value string) string {
	b := sha256.Sum256([]byte(value))
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func (x OfflineExchange) Exchange(ctx context.Context, client, code, redirect, verifier string) (OfflinePair, error) {
	if code == "" || len(code) > 512 || !verifierSyntax.MatchString(verifier) || redirect == "" || !slices.Contains(x.Redirects[client], redirect) {
		return OfflinePair{}, ErrDenied
	}
	input := exchangeInput{client, redirect, verifier}
	var pair OfflinePair
	err := x.Access.DB.changeJournal(ctx, func(db connection, root *os.Root) error {
		at := time.Now()
		proof := accessProof(code)
		raw, e := db.one("SELECT data FROM oauth WHERE kind='code' AND client=? AND proof=? AND typeof(expires) IN ('real','integer') AND expires>CAST(? AS REAL) AND length(CAST(data AS BLOB)) BETWEEN 1 AND 65536", client, proof, strconv.FormatFloat(float64(at.UnixNano())/1e9, 'f', -1, 64))
		if e != nil {
			return ErrDenied
		}
		g, e := x.grantFromCode(raw, input, at)
		if e != nil {
			return e
		}
		if e = consumeCode(db, client, proof); e != nil {
			return e
		}
		pair, e = g.issuePair(ctx, db, root, at.Unix())
		return e
	})
	if err != nil {
		return OfflinePair{}, err
	}
	return pair, nil
}
func consumeCode(db connection, client, proof string) error {
	const filter = " WHERE kind='code' AND client=? AND proof=?"
	if e := db.rows("DELETE FROM oauth"+filter, nil, client, proof); e != nil {
		return e
	}
	return expectNone(db, "SELECT 1 FROM oauth"+filter, client, proof)
}
func (x OfflineExchange) grantFromCode(raw []byte, in exchangeInput, at time.Time) (grant, error) {
	if !validRecord(raw) {
		return grant{}, ErrDenied
	}
	f := object(raw, "client_id", "subject", "resource", "scopes", "code_challenge", "redirect_uri", "redirect_uri_provided_explicitly", "expires_at", "continuous", "pc_operations")
	c := x.Access.Clients[in.client]
	if !x.allowedClient(in.client, c) {
		return grant{}, ErrDenied
	}
	if f.str("client_id") != in.client || f.str("subject") != c.Project || x.Access.Resource == "" || f.str("resource") != x.Access.Resource {
		return grant{}, ErrDenied
	}
	scopes, ok := permittedScopes(f, c.Scopes)
	if !ok || !in.matches(f, at) {
		return grant{}, ErrDenied
	}
	continuous := string(f["continuous"]) == "true"
	if continuous && !c.Continuous {
		return grant{}, ErrDenied
	}
	var id [16]byte
	if _, e := rand.Read(id[:]); e != nil {
		return grant{}, e
	}
	return grant{Client: in.client, Subject: c.Project, Resource: x.Access.Resource, Scopes: scopes, Family: hex.EncodeToString(id[:]), End: at.Unix() + 7*86400, Continuous: continuous}, nil
}
func (in exchangeInput) matches(f fields, at time.Time) bool {
	var expires float64
	if json.Unmarshal(f["expires_at"], &expires) != nil || expires <= float64(at.UnixNano())/1e9 {
		return false
	}
	if f.str("redirect_uri") != in.redirect || subtle.ConstantTimeCompare([]byte(challenge(in.verifier)), []byte(f.str("code_challenge"))) != 1 {
		return false
	}
	var pc []string
	if p := f["pc_operations"]; p != nil && (json.Unmarshal(p, &pc) != nil || len(pc) != 0) {
		return false
	}
	return true
}
func (x OfflineExchange) allowedClient(client string, c OfflineClient) bool {
	return c.Enabled && projectID.MatchString(client) && projectID.MatchString(c.Project) && x.Access.DB.Projects[c.Project]
}
