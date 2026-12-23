package mcp

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestRotateReplay(t *testing.T) {
	a := accessFixture(contractFixture(t).Service.DB)
	storeFamily(t, a, "client", "a", strings.Repeat("a", 32))
	ctx := context.Background()
	for _, v := range [][]string{{}, {"cases:write"}} {
		if pair, e := a.Rotate(ctx, "client", "refresha", v); e == nil || pair != (OfflinePair{}) {
			t.Fatal("scope expansion")
		}
	}
	done := make(chan OfflinePair, 2)
	for i := 0; i < 2; i++ {
		go func() { p, _ := a.Rotate(ctx, "client", "refresha", nil); done <- p }()
	}
	one, two := <-done, <-done
	if (one.access == "") == (two.access == "") {
		t.Fatal("expected one commit")
	}
	if one.access == "" {
		one = two
	}
	if _, ok := a.Verify(ctx, one.access); ok {
		t.Fatal("replay")
	}
	assertCounts(t, a.DB, "2/0/0/0/0")
	checkOutcomes(t, a.DB, "oauth.issue:ok=1,oauth.refresh_replay:revoked=1")
}
func TestRotateRollback(t *testing.T) {
	a := accessFixture(contractFixture(t).Service.DB)
	storeFamily(t, a, "client", "a", strings.Repeat("a", 32))
	ctx := context.Background()
	mutateFixture(t, a.DB, `CREATE TRIGGER stop_second BEFORE INSERT ON oauth WHEN NEW.kind='refresh' BEGIN SELECT RAISE(ABORT,'stop'); END`)
	if p, e := a.Rotate(ctx, "client", "refresha", nil); e == nil || p != (OfflinePair{}) {
		t.Fatal("partial result")
	}
	assertCounts(t, a.DB, "3/0/0/0/0")
	if _, ok := a.Verify(ctx, "accessa"); !ok {
		t.Fatal("rollback")
	}
	mutateFixture(t, a.DB, "DROP TRIGGER stop_second")
	first, e := a.Rotate(ctx, "client", "refresha", nil)
	if e != nil {
		t.Fatal(e)
	}
	next, e := a.Rotate(ctx, "client", first.refresh, []string{"cases:read"})
	if e != nil {
		t.Fatal(e)
	}
	if _, ok := a.Verify(ctx, next.access); !ok {
		t.Fatal("missing current")
	}
	if _, ok := a.Verify(ctx, first.access); ok {
		t.Fatal("stale")
	}
	if _, e := a.Rotate(ctx, "client", "refresha", nil); e != ErrDenied {
		t.Fatal("old replay")
	}
	if _, ok := a.Verify(ctx, next.access); ok {
		t.Fatal("family still active")
	}
	checkOutcomes(t, a.DB, "oauth.issue:ok=2,oauth.refresh_replay:revoked=1")
}
func TestPairTransaction(t *testing.T) {
	db := contractFixture(t).Service.DB
	mutateFixture(t, db, "CREATE TABLE pair_test(k TEXT PRIMARY KEY)")
	for _, v := range []struct{ second, want string }{{"one", "0:"}, {"two", "2:one,two"}} {
		err := db.changeJournal(context.Background(), func(c connection, _ *os.Root) error {
			if e := c.rows("INSERT INTO pair_test VALUES('one')", nil); e != nil {
				return e
			}
			return c.rows("INSERT INTO pair_test VALUES(?)", nil, v.second)
		})
		if (err != nil) != (v.want == "0:") {
			t.Fatal("transaction outcome")
		}
		if e := withDB(db.Path, readOnly, func(c connection) error {
			b, e := c.one("SELECT CAST(count(*) AS TEXT) || ':' || coalesce(group_concat(k,','),'') FROM (SELECT k FROM pair_test ORDER BY k)")
			if string(b) != v.want {
				t.Error("unexpected count")
			}
			return e
		}); e != nil {
			t.Fatal(e)
		}
	}
}
