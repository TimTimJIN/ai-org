package mcp

import (
	"ai-org/native/internal/catalog"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"time"
	"unicode/utf8"
)

// OfflineAccess reads isolated rc.11 snapshots. Configuration is supplied
// by the host. Keep it immutable for the lifetime of a verifier.
type OfflineAccess struct {
	DB       Store
	Resource string
	Clients  map[string]OfflineClient
}
type OfflineClient struct {
	Enabled    bool
	Project    string
	Scopes     []string
	Continuous bool
}

const credentialQuery = `SELECT json_object('client',client,'expires',CAST(expires AS INTEGER),'data',data)
 FROM oauth WHERE kind=? AND proof=? AND typeof(client)='text'
 AND typeof(expires) IN ('integer','real') AND expires=CAST(expires AS INTEGER)
 AND typeof(data)='text' AND length(CAST(data AS BLOB)) BETWEEN 1 AND 65536`

func accessProof(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
func (a OfflineAccess) Verify(ctx context.Context, token string) (Principal, bool) {
	return a.verifyAt(ctx, token, time.Now)
}
func (a OfflineAccess) verifyAt(ctx context.Context, token string, now func() time.Time) (Principal, bool) {
	if ctx.Err() != nil || len(token) == 0 || len(token) > 512 || a.Resource == "" {
		return Principal{}, false
	}
	var raw []byte
	err := withDB(a.DB.Path, readOnly, func(db connection) error {
		var e error
		raw, e = db.one(credentialQuery, "access", accessProof(token))
		return e
	})
	if err != nil || ctx.Err() != nil {
		return Principal{}, false
	}
	return a.decodeAccess(raw, now().Unix())
}
func validRecord(b []byte) bool {
	return utf8.Valid(b) && json.Valid(b) && catalog.ValidJSONEscapes(b)
}
func (a OfflineAccess) decodeAccess(raw []byte, now int64) (Principal, bool) {
	var row struct {
		Client, Data string
		Expires      int64
	}
	if !validRecord(raw) || json.Unmarshal(raw, &row) != nil || row.Expires <= now || !projectID.MatchString(row.Client) {
		return Principal{}, false
	}
	client := a.Clients[row.Client]
	if !client.Enabled || !projectID.MatchString(client.Project) || !a.DB.Projects[client.Project] {
		return Principal{}, false
	}
	b := []byte(row.Data)
	if !validRecord(b) {
		return Principal{}, false
	}
	f := object(b, "client_id", "subject", "resource", "expires_at", "family", "family_expires_at", "continuous", "scopes", "pc_operations")
	if f.str("client_id") != row.Client || f.str("subject") != client.Project || f.str("resource") != a.Resource || !validLifetime(f, row.Expires) {
		return Principal{}, false
	}
	scopes, ok := permittedScopes(f, client.Scopes)
	if !ok {
		return Principal{}, false
	}
	return Principal{Subject: client.Project, ClientID: row.Client, Scopes: scopes}, true
}
func validLifetime(f fields, expires int64) bool {
	var end, familyEnd int64
	if json.Unmarshal(f["expires_at"], &end) != nil || end != expires || !jobID.MatchString(f.str("family")) {
		return false
	}
	return json.Unmarshal(f["family_expires_at"], &familyEnd) == nil && familyEnd >= end
}
func permittedScopes(f fields, allowed []string) ([]string, bool) {
	var scopes []string
	if json.Unmarshal(f["scopes"], &scopes) != nil || len(scopes) == 0 {
		return nil, false
	}
	for _, scope := range scopes {
		switch scope {
		case "cases:read", "cases:write", "cases:control", "research:run", "artifacts:read":
		default:
			return nil, false
		}
		if !slices.Contains(allowed, scope) {
			return nil, false
		}
	}
	return scopes, true
}
