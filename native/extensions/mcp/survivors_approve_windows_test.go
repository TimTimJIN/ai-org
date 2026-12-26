package mcp

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base32"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Another enabled client of the owner's project is not the owner.
func TestSurvivorOtherClient(t *testing.T) {
	f := newApproval(t)
	clients := map[string]OfflineClient{}
	for name, c := range f.Config.Clients {
		clients[name] = c
	}
	clients["second"] = clients["client"]
	f.Config.Clients = clients
	if err := f.permitted("client", "one", f.ask); err != nil {
		t.Fatal(err)
	}
	if err := f.permitted("second", "one", f.ask); err != ErrDenied {
		t.Error("another client", err)
	}
}

// A case that exists on disk but belongs to no project here gets no code, and a
// malformed case name is not written to the audit record.
func TestSurvivorCase(t *testing.T) {
	f := newApproval(t)
	bad := f.ask
	bad.Case = "not a case\nname"
	f.refuse("case name", f.owner, "one", bad)
	f.holds("no raw name in the record", "NOT EXISTS(SELECT 1 FROM audit WHERE target LIKE 'not a case%')")
	f.change("UPDATE cases SET project='two'")
	f.refuse("case of another project", f.owner, "one", f.ask)
	f.holds("nothing kept", "NOT EXISTS(SELECT 1 FROM oauth WHERE kind='pc_pending')")
}

// An unreadable record of failures refuses even a request that is right.
func TestSurvivorLimitUnreadable(t *testing.T) {
	x := newFactor(t)
	sealed := x.seal(x.proof(x.show(x.ask)))
	x.change("INSERT OR REPLACE INTO oauth VALUES('otp_limit','owner','!factor','x',4102444800)")
	if got := x.submit(sealed); got != "denied" {
		t.Error("unreadable limit", got)
	}
	x.holds("nothing queued", "NOT EXISTS(SELECT 1 FROM jobs)")
	x.change("DELETE FROM oauth WHERE kind='otp_limit'")
	if got := x.submit(sealed); got != "queued" {
		t.Error("the request itself was right", got)
	}
	x.holds("a list, also for the Python server", "(SELECT json_type(data,'$.failures') FROM oauth WHERE kind='otp_limit')='array'")
}

// Digits that match a seed that is too short are still refused.
func TestSurvivorShortSeed(t *testing.T) {
	x := newFactor(t)
	for _, seed := range []string{"", "fifteen bytes !"} {
		x.seed = []byte(seed)
		x.enrol(enrolment{x.Config.Binding, base32.StdEncoding.EncodeToString(x.seed), -1})
		if got := x.submit(x.seal(x.proof(x.show(x.ask)))); got != "denied" {
			t.Errorf("seed of %d bytes: %s", len(seed), got)
		}
	}
}

// Only the owner with an authenticator makes an attempt that counts.
func TestSurvivorNoAttempt(t *testing.T) {
	x := newFactor(t)
	none := func(why string) {
		t.Helper()
		if got := x.submit("no proof"); got != "denied" {
			t.Error(why, got)
		}
		x.holds(why, "NOT EXISTS(SELECT 1 FROM oauth WHERE kind='otp_limit')")
	}
	c := *x.Config
	x.Config.Clients = map[string]OfflineClient{"client": {Project: "one"}}
	none("disabled client")
	*x.Config = c
	path := filepath.Join(x.card.dir, factorSeed)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	none("not enrolled")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	none("a folder in place of the enrolment")
}

// If the refusal cannot be recorded, the attempt is not counted either.
func TestSurvivorAuditFails(t *testing.T) {
	x := newFactor(t)
	x.change("CREATE TRIGGER fail BEFORE INSERT ON audit WHEN new.action='otp.check' BEGIN SELECT RAISE(ABORT,'fail'); END")
	if got := x.submit("no proof"); got != "denied" {
		t.Error(got)
	}
	x.holds("one transaction", "NOT EXISTS(SELECT 1 FROM oauth WHERE kind='otp_limit')")
}

// The card is not shown for a request that no longer holds.
func TestSurvivorShowChanged(t *testing.T) {
	x := newFactor(t)
	p := x.propose(x.ask)
	x.change("UPDATE oauth SET expires=1 WHERE kind='pc_pending'")
	if got, text, err := x.card.Show(context.Background(), p); err == nil || text != "" || got != (Proposal{}) {
		t.Error(got, text, err)
	}
}

// Other kinds and sizes of key are refused, not used.
func TestSurvivorKeyKinds(t *testing.T) {
	x := newFactor(t)
	path := filepath.Join(x.card.dir, factorKey)
	_, other, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	small, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	for why, key := range map[string]any{"kind": other, "size": small} {
		raw, err := x509.MarshalPKCS8PrivateKey(key)
		if err == nil {
			raw, err = protect(raw)
		}
		if err == nil {
			err = os.WriteFile(path, raw, 0600)
		}
		if err != nil {
			t.Fatal(err)
		}
		if f, err := LoadFactor(x.Approvals); err == nil || f != nil {
			t.Error("accepted", why)
		}
	}
	raw, err := protect([]byte(strings.Repeat("x", 1<<16)))
	if err == nil {
		err = os.WriteFile(path, raw, 0600)
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err := readProtected(path); err != ErrStorage {
		t.Error("too large", err)
	}
}

// A reply that is only partly readable says nothing, even if it began with ok.
func TestSurvivorReply(t *testing.T) {
	f := &fakeScreen{t: t, answers: []map[string]any{{"ok": true, "text": 1}, screen(chatFrame("本文"), true, true)}}
	if got, err := f.ask(); err != ErrOperation || got != "" {
		t.Error(got, err)
	}
	// Another mark after the right one does not hide it.
	text := chatFrame("本文") + "\n\nRELAY: BLOCKED other"
	f = &fakeScreen{t: t, answers: []map[string]any{{"ok": true}, screen(text, true, true)}}
	if got, err := f.ask(); err != nil || got != text {
		t.Error(got, err)
	}
}
