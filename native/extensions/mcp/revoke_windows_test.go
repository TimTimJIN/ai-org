package mcp

import (
	"context"
	"os"
	"strings"
	"testing"
)

func storeFamily(t *testing.T, a OfflineAccess, client, suffix, family string) {
	t.Helper()
	data := strings.NewReplacer("0123456789abcdef0123456789abcdef", family, `"client"`, `"`+client+`"`, "2000", "4102444800", "3000", "4102444801").Replace(fixtureRecord)
	for _, kind := range []string{"access", "refresh", "used_refresh"} {
		if e := a.DB.changeJournal(context.Background(), func(db connection, _ *os.Root) error {
			return db.rows("INSERT INTO oauth VALUES(?,?,?,?,4102444800)", nil, kind, accessProof(kind+suffix), client, data)
		}); e != nil {
			t.Fatal(e)
		}
	}
}
func assertCounts(t *testing.T, s Store, want string) {
	t.Helper()
	e := withDB(s.Path, readOnly, func(db connection) error {
		b, e := db.one(`SELECT printf('%d/%d/%d/%d/%d',(SELECT count(*) FROM oauth),(SELECT count(*) FROM job_authority),
 (SELECT count(*) FROM jobs WHERE status='queued'),(SELECT count(*) FROM jobs WHERE id='1' AND status='cancelled' AND task='' AND detail='Client revoked'),(SELECT count(*) FROM jobs WHERE id='2' AND status='running' AND task='keep'))`)
		if e != nil || string(b) != want {
			t.Errorf("snapshot %s expected %s", b, want)
		}
		return e
	})
	if e != nil {
		t.Fatal(e)
	}
}
func TestOfflineRevokeFamily(t *testing.T) {
	a := accessFixture(contractFixture(t).Service.DB)
	a.Clients["second"] = a.Clients["client"]
	ctx := context.Background()
	storeFamily(t, a, "client", "a", strings.Repeat("a", 32))
	storeFamily(t, a, "client", "b", strings.Repeat("b", 32))
	storeFamily(t, a, "second", "c", strings.Repeat("a", 32))
	if e := a.RevokeFamily(ctx, "second", "accessa"); e != nil {
		t.Fatal(e)
	}
	assertCounts(t, a.DB, "9/0/0/0/0")
	done := make(chan error, 3)
	for _, key := range []string{"accessa", "refresha", "used_refresha"} {
		go func() { done <- a.RevokeFamily(ctx, "client", key) }()
	}
	for i := 0; i < 3; i++ {
		if e := <-done; e != nil {
			t.Error(e)
		}
	}
	assertCounts(t, a.DB, "6/0/0/0/0")
	for _, suffix := range []string{"a", "b", "c"} {
		if _, ok := a.Verify(ctx, "access"+suffix); ok != (suffix != "a") {
			t.Fatal("family isolation")
		}
	}
	checkOutcomes(t, a.DB, "oauth.revoke:ok=1")
}
func TestOfflineClientRollback(t *testing.T) {
	a := accessFixture(contractFixture(t).Service.DB)
	ctx := context.Background()
	storeFamily(t, a, "client", "a", strings.Repeat("a", 32))
	storeFamily(t, a, "second", "b", strings.Repeat("b", 32))
	mutateFixture(t, a.DB, `INSERT INTO jobs VALUES ('1','one','test','test','clear','queued',NULL,1,1),('2','one','test','test','keep','running',NULL,1,1),('3','one','test','test','keep','queued',NULL,1,1)`)
	mutateFixture(t, a.DB, `INSERT INTO job_authority VALUES ('1','client',NULL),('2','client',NULL),('3','second',NULL)`)
	mutateFixture(t, a.DB, `CREATE TRIGGER reject_event BEFORE INSERT ON audit BEGIN SELECT RAISE(ABORT,'fixture'); END`)
	if e := a.RevokeClient(ctx, "client"); e == nil {
		t.Fatal("missing rollback")
	}
	assertCounts(t, a.DB, "6/3/2/0/1")
	assertSnapshot(t, a.DB, 0, 0, 0)
	mutateFixture(t, a.DB, "DROP TRIGGER reject_event")
	if e := a.RevokeClient(ctx, "client"); e != nil {
		t.Fatal(e)
	}
	assertCounts(t, a.DB, "3/1/1/1/1")
	checkOutcomes(t, a.DB, "oauth.revoke_client:ok=1")
}
