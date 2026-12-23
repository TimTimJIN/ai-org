package mcp

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestConsentFlow(t *testing.T) {
	x := exchangeFixture(t)
	ctx := context.Background()
	verifier := strings.Repeat("v", 48)
	state := "合成"
	r := ConsentRequest{callback, true, challenge(verifier), x.Access.Resource, nil, &state}
	cap, e := x.Begin(ctx, "client", "local", r)
	if e != nil {
		t.Fatal(e)
	}
	if _, _, e = x.Connect(ctx, cap); e == nil {
		t.Fatal("not approved")
	}
	id := accessProof(cap)
	code := accessProof("approve:" + cap)[:8]
	if x.ApproveLocal(ctx, id, "other", code, nil) == nil || x.ApproveLocal(ctx, id, "one", "invalid!", nil) == nil || x.ApproveLocal(ctx, id, "one", code, []string{"cases:write"}) == nil {
		t.Fatal("invalid approval")
	}
	if e = x.ApproveLocal(ctx, id, "one", code, nil); e != nil {
		t.Fatal(e)
	}
	if x.ApproveLocal(ctx, id, "one", code, nil) == nil {
		t.Fatal("repeat approval")
	}
	key, got, e := x.Connect(ctx, cap)
	if e != nil || got == nil || *got != state {
		t.Fatal("handoff", e)
	}
	if _, _, e = x.Connect(ctx, cap); e == nil {
		t.Fatal("duplicate")
	}
	pair, e := x.Exchange(ctx, "client", key, callback, verifier)
	if e != nil {
		t.Fatal(e)
	}
	if _, ok := x.Access.Verify(ctx, pair.access); !ok {
		t.Fatal("readback")
	}
	assertSnapshot(t, x.Access.DB, 0, 0, 4)
}
func TestConsentLimit(t *testing.T) {
	x := exchangeFixture(t)
	ctx := context.Background()
	r := ConsentRequest{callback, true, challenge(strings.Repeat("v", 48)), x.Access.Resource, nil, nil}
	for i := 0; i < 8; i++ {
		if _, e := x.Begin(ctx, "client", "local", r); e != nil {
			t.Fatal(i, e)
		}
	}
	if _, e := x.Begin(ctx, "client", "local", r); e == nil {
		t.Fatal("excess")
	}
	if _, e := x.Begin(ctx, "client", "other", r); e != nil {
		t.Fatal(e)
	}
	mutateFixture(t, x.Access.DB, "UPDATE oauth SET expires=0 WHERE kind='pending'")
	if _, e := x.Begin(ctx, "client", "local", r); e != nil {
		t.Fatal(e)
	}
	assertCounts(t, x.Access.DB, "1/0/0/0/0")
	assertSnapshot(t, x.Access.DB, 0, 0, 1)
}
func TestCapacitySnapshot(t *testing.T) {
	db := contractFixture(t).Service.DB
	mutateFixture(t, db, `WITH RECURSIVE seq(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM seq WHERE i<100)
 INSERT INTO oauth SELECT 'pending',CAST(i AS TEXT),'example',json_object('source',CAST(i AS TEXT)),200 FROM seq`)
	room := func(now float64) error {
		return db.changeJournal(context.Background(), func(c connection, _ *os.Root) error { return pendingRoom(c, "new", now) })
	}
	if room(199) != ErrDenied {
		t.Fatal("global capacity")
	}
	assertCounts(t, db, "100/0/0/0/0")
	if e := room(200); e != nil {
		t.Fatal(e)
	}
	assertCounts(t, db, "0/0/0/0/0")
}
func TestConsentConcurrentLimit(t *testing.T) {
	x := exchangeFixture(t)
	ctx := context.Background()
	r := ConsentRequest{callback, true, challenge(strings.Repeat("v", 48)), x.Access.Resource, nil, nil}
	db := x.Access.DB
	for i := 0; i < 7; i++ {
		if _, e := x.Begin(ctx, "client", "local", r); e != nil {
			t.Fatal(e)
		}
	}
	mutateFixture(t, db, "INSERT INTO oauth VALUES('pending','expired','client','{}',1)")
	done := make(chan error, 4)
	for i := 0; i < 4; i++ {
		go func() { _, e := x.Begin(ctx, "client", "local", r); done <- e }()
	}
	ok := 0
	for i := 0; i < 4; i++ {
		if e := <-done; e == nil {
			ok++
		} else if e != ErrDenied {
			t.Error(e)
		}
	}
	if ok != 1 {
		t.Fatal(ok)
	}
	assertCounts(t, db, "8/0/0/0/0")
}
