package mcp

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

type ConsentRequest struct {
	Redirect  string   `json:"redirect_uri"`
	Explicit  bool     `json:"redirect_uri_provided_explicitly"`
	Challenge string   `json:"code_challenge"`
	Resource  string   `json:"resource"`
	Scopes    []string `json:"scopes"`
	State     *string  `json:"state"`
}
type pendingConsent struct {
	ConsentRequest
	Source        string `json:"source"`
	Project       string `json:"project"`
	Status        string `json:"status"`
	ApprovalProof string `json:"approval_proof"`
	Continuous    bool   `json:"continuous"`
}

func opaqueValue() string {
	var buf [32]byte
	rand.Read(buf[:])
	return base64.RawURLEncoding.EncodeToString(buf[:])
}
func (x OfflineExchange) validRequest(client string, r ConsentRequest) bool {
	c := x.Access.Clients[client]
	if !x.allowedClient(client, c) || r.Resource == "" || r.Resource != x.Access.Resource || r.Redirect == "" || !slices.Contains(x.Redirects[client], r.Redirect) {
		return false
	}
	b, e := base64.RawURLEncoding.Strict().DecodeString(r.Challenge)
	if e != nil || len(b) != 32 || len(r.Challenge) != 43 {
		return false
	}
	raw, _ := json.Marshal(r.Scopes)
	_, ok := permittedScopes(fields{"scopes": raw}, c.Scopes)
	return ok
}

// Begin creates only a pending request. The source label is host supplied.
func (x OfflineExchange) Begin(ctx context.Context, client, source string, r ConsentRequest) (string, error) {
	cfg := x.Access.Clients[client]
	if len(r.Scopes) == 0 {
		r.Scopes = cfg.Scopes
	}
	if !projectID.MatchString(source) || !x.validRequest(client, r) {
		return "", ErrDenied
	}
	cap := opaqueValue()
	proof := accessProof(strings.ToUpper(accessProof("approve:" + cap)[:8]))
	data, e := json.Marshal(pendingConsent{r, source, cfg.Project, "pending", proof, false})
	if e != nil || len(data) > 65536 {
		return "", ErrArguments
	}
	e = x.Access.DB.changeJournal(ctx, func(db connection, root *os.Root) error {
		now := journalTime()
		if err := pendingRoom(db, source, now); err != nil {
			return err
		}
		if err := db.rows("INSERT INTO oauth VALUES('pending',?,?,?,CAST(? AS REAL))", nil, accessProof(cap), client, string(data), stampTime(now+300)); err != nil {
			return err
		}
		var sampled bool
		return sampleWithin(ctx, db, root, client, cfg.Project, time.Now, &sampled)
	})
	if e != nil {
		return "", e
	}
	return cap, nil
}
func stampTime(at float64) string { return strconv.FormatFloat(at, 'f', -1, 64) }
func pendingRoom(db connection, source string, now float64) error {
	if e := db.rows("DELETE FROM oauth WHERE kind='pending' AND expires<=CAST(? AS REAL)", nil, stampTime(now)); e != nil {
		return e
	}
	_, e := db.one("SELECT count(*) FROM oauth WHERE kind='pending' HAVING count(*)<100 AND count(CASE WHEN json_extract(data,'$.source')=? THEN 1 END)<8", source)
	if e != nil {
		return ErrDenied
	}
	return nil
}
func (x OfflineExchange) pending(db connection, id string) (pendingConsent, string, error) {
	var p pendingConsent
	b, e := db.one("SELECT json_object('client',client,'data',data) FROM oauth WHERE kind='pending' AND proof=? AND expires>CAST(? AS REAL)", id, stampTime(journalTime()))
	if e != nil || !validRecord(b) {
		return p, "", ErrDenied
	}
	row := object(b)
	raw := []byte(row.str("data"))
	client := row.str("client")
	if !validRecord(raw) || object(raw, "redirect_uri", "redirect_uri_provided_explicitly", "code_challenge", "resource", "scopes", "state", "source", "project", "status", "approval_proof", "continuous") == nil || json.Unmarshal(raw, &p) != nil {
		return p, "", ErrDenied
	}
	if !x.validRequest(client, p.ConsentRequest) || p.Project != x.Access.Clients[client].Project {
		return p, "", ErrDenied
	}
	return p, client, nil
}

// ApproveLocal is for the isolated operator console only. It is not an HTTP method.
func (x OfflineExchange) ApproveLocal(ctx context.Context, id, project, code string, scopes []string) error {
	if len(id) != 64 || len(code) != 8 {
		return ErrDenied
	}
	return x.Access.DB.changeJournal(ctx, func(db connection, root *os.Root) error {
		p, client, e := x.pending(db, id)
		if e != nil || p.Project != project || p.Status != "pending" || subtle.ConstantTimeCompare([]byte(p.ApprovalProof), []byte(accessProof(strings.ToUpper(code)))) != 1 {
			return ErrDenied
		}
		g := grant{Scopes: p.Scopes}
		if e := g.narrow(scopes); e != nil {
			return e
		}
		p.Scopes = g.Scopes
		p.Status = "approved"
		p.Continuous = x.Access.Clients[client].Continuous
		data, e := json.Marshal(p)
		if e != nil {
			return e
		}
		if e = db.rows("UPDATE oauth SET data=? WHERE kind='pending' AND proof=?", nil, string(data), id); e != nil {
			return e
		}
		if _, e = db.one("SELECT 1 FROM oauth WHERE kind='pending' AND proof=? AND data=?", id, string(data)); e != nil {
			return ErrStorage
		}
		return appendEvent(ctx, db, root, auditEvent{At: journalTime(), Actor: "local-operator", Project: project, Action: "oauth.approve", Target: client, Outcome: "ok"})
	})
}
func (x OfflineExchange) Connect(ctx context.Context, cap string) (string, *string, error) {
	if len(cap) != 43 {
		return "", nil, ErrDenied
	}
	id := accessProof(cap)
	var state *string
	code := opaqueValue()
	e := x.Access.DB.changeJournal(ctx, func(db connection, root *os.Root) error {
		p, client, e := x.pending(db, id)
		if e != nil || p.Status != "approved" {
			return ErrDenied
		}
		state = p.State
		expires := journalTime() + 60
		data, e := json.Marshal(map[string]any{"client_id": client, "subject": p.Project, "resource": p.Resource, "scopes": p.Scopes, "redirect_uri": p.Redirect, "redirect_uri_provided_explicitly": p.Explicit, "code_challenge": p.Challenge, "expires_at": expires, "continuous": p.Continuous, "pc_operations": []string{}})
		if e != nil {
			return e
		}
		if e = db.rows("INSERT INTO oauth VALUES('code',?,?,?,CAST(? AS REAL))", nil, accessProof(code), client, string(data), stampTime(expires)); e != nil {
			return e
		}
		if e = db.rows("DELETE FROM oauth WHERE kind='pending' AND proof=?", nil, id); e != nil {
			return e
		}
		if e = expectNone(db, "SELECT 1 FROM oauth WHERE kind='pending' AND proof=?", id); e != nil {
			return e
		}
		return appendEvent(ctx, db, root, auditEvent{At: journalTime(), Actor: client, Project: p.Project, Action: "oauth.code_issue", Outcome: "ok"})
	})
	if e != nil {
		return "", nil, e
	}
	return code, state, nil
}
