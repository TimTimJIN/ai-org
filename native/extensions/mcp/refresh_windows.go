package mcp

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"slices"
	"strconv"
	"time"
)

// OfflinePair is returned only after a successful commit. Keep values out of
// logs, serialized test reports, and command-line arguments.
type OfflinePair struct{ access, refresh string }
type grant struct {
	Client     string   `json:"client_id"`
	Subject    string   `json:"subject"`
	Resource   string   `json:"resource"`
	Scopes     []string `json:"scopes"`
	Family     string   `json:"family"`
	End        int64    `json:"family_expires_at"`
	Expires    int64    `json:"expires_at"`
	Continuous bool     `json:"continuous"`
	PC         []string `json:"pc_operations"`
}

func (a OfflineAccess) refreshGrant(db connection, client, proof string, now int64) (grant, bool, error) {
	var g grant
	raw, e := db.one(credentialQuery, "used_refresh", proof)
	used := e == nil
	if e == ErrUnavailable {
		raw, e = db.one(credentialQuery, "refresh", proof)
	}
	if e != nil {
		return g, false, ErrDenied
	}
	p, ok := a.decodeAccess(raw, now)
	if !ok || p.ClientID != client {
		return g, false, ErrDenied
	}
	var row struct{ Data string }
	if json.Unmarshal(raw, &row) != nil || json.Unmarshal([]byte(row.Data), &g) != nil || len(g.PC) > 0 {
		return grant{}, false, ErrDenied
	}
	return g, used, nil
}
func (g *grant) narrow(request []string) error {
	if request == nil {
		return nil
	}
	if len(request) == 0 {
		return ErrDenied
	}
	for _, v := range request {
		if !slices.Contains(g.Scopes, v) {
			return ErrDenied
		}
	}
	g.Scopes = slices.Clone(request)
	return nil
}

// Rotate is limited to isolated copies and a preverified client. A replay
// must commit the revocation even though the caller receives a denial.
func (a OfflineAccess) Rotate(ctx context.Context, client, token string, scopes []string) (OfflinePair, error) {
	if len(token) == 0 || len(token) > 512 || a.Resource == "" {
		return OfflinePair{}, ErrDenied
	}
	proof := accessProof(token)
	var pair OfflinePair
	replay := false
	e := a.DB.changeJournal(ctx, func(db connection, root *os.Root) error {
		now := time.Now().Unix()
		g, used, err := a.refreshGrant(db, client, proof, now)
		if err != nil {
			return err
		}
		if used {
			replay = true
			return g.revokeReplay(ctx, db, root)
		}
		if g.Continuous && !a.Clients[client].Continuous {
			return ErrDenied
		}
		if err = g.narrow(scopes); err != nil {
			return err
		}
		if err = g.retire(db, proof, now); err != nil {
			return err
		}
		pair, err = g.issuePair(ctx, db, root, now)
		return err
	})
	if e != nil {
		return OfflinePair{}, e
	}
	if replay {
		return OfflinePair{}, ErrDenied
	}
	return pair, nil
}

const liveFamily = " WHERE client=? AND json_extract(data,'$.family')=? AND kind!='used_refresh'"

func (g grant) clearLive(db connection) error {
	if e := db.rows("DELETE FROM oauth"+liveFamily, nil, g.Client, g.Family); e != nil {
		return e
	}
	return expectNone(db, "SELECT 1 FROM oauth"+liveFamily, g.Client, g.Family)
}
func (g grant) revokeReplay(ctx context.Context, db connection, root *os.Root) error {
	if e := g.clearLive(db); e != nil {
		return e
	}
	return appendEvent(ctx, db, root, auditEvent{At: journalTime(), Actor: "oauth", Project: g.Subject, Action: "oauth.refresh_replay", Outcome: "revoked"})
}
func (g grant) retire(db connection, proof string, now int64) error {
	if e := db.rows("DELETE FROM oauth WHERE kind='used_refresh' AND expires<=CAST(? AS REAL)", nil, strconv.FormatInt(now, 10)); e != nil {
		return e
	}
	if e := db.rows("UPDATE oauth SET kind='used_refresh' WHERE kind='refresh' AND client=? AND proof=?", nil, g.Client, proof); e != nil {
		return e
	}
	if _, e := db.one("SELECT 1 FROM oauth WHERE kind='used_refresh' AND client=? AND proof=?", g.Client, proof); e != nil {
		return ErrStorage
	}
	return g.clearLive(db)
}
func (g grant) issuePair(ctx context.Context, db connection, root *os.Root, now int64) (OfflinePair, error) {
	lifetime := int64(86400)
	if g.Continuous {
		lifetime = 180 * 86400
		g.End = now + lifetime
	}
	access, e := g.insert(db, "access", now+900)
	if e != nil {
		return OfflinePair{}, e
	}
	refresh, e := g.insert(db, "refresh", now+lifetime)
	if e != nil {
		return OfflinePair{}, e
	}
	e = appendEvent(ctx, db, root, auditEvent{At: journalTime(), Actor: g.Client, Project: g.Subject, Action: "oauth.issue", Outcome: "ok"})
	if e != nil {
		return OfflinePair{}, e
	}
	return OfflinePair{access, refresh}, nil
}
func (g grant) insert(db connection, kind string, until int64) (string, error) {
	var buf [32]byte
	if _, e := rand.Read(buf[:]); e != nil {
		return "", e
	}
	token := base64.RawURLEncoding.EncodeToString(buf[:])
	proof := accessProof(token)
	g.Expires = min(until, g.End)
	g.PC = []string{}
	b, e := json.Marshal(g)
	if e != nil {
		return "", e
	}
	stamp := strconv.FormatInt(g.Expires, 10)
	if e = db.rows("INSERT INTO oauth VALUES(?,?,?,?,CAST(? AS REAL))", nil, kind, proof, g.Client, string(b), stamp); e != nil {
		return "", e
	}
	if _, e = db.one("SELECT 1 FROM oauth WHERE kind=? AND proof=? AND client=? AND data=? AND expires=CAST(? AS REAL)", kind, proof, g.Client, string(b), stamp); e != nil {
		return "", ErrStorage
	}
	return token, nil
}
