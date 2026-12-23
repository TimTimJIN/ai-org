package mcp

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestLocalManage(t *testing.T) {
	ctx := context.Background()
	svc := contractFixture(t).Service
	svc.DB.Projects["other"] = true
	r, e := svc.Register(ctx, streamUser, "one", RegisterInput{"合成😀", "test", "", "trial"})
	if e != nil {
		t.Fatal(e)
	}
	review, e := svc.ShowDraft(ctx, "one", r.ID)
	if e != nil || review.AcceptDigest != "0179488293fcfa69e3e5d557e72e03341e7be97d2dc5d6c4443ae203f9a38d11" {
		t.Fatal("digest", e)
	}
	if _, e := svc.ShowDraft(ctx, "other", r.ID); e == nil {
		t.Fatal("project")
	}
	path := filepath.Join(filepath.Dir(svc.DB.Path), "inbox", r.ID+".json")
	if e = os.WriteFile(path, []byte(`{"title":"changed","objective":"test"}`), 0600); e != nil {
		t.Fatal(e)
	}
	if svc.ConfirmLocal(ctx, "one", r.ID, review.AcceptDigest) == nil {
		t.Fatal("stale review")
	}
	assertSnapshot(t, svc.DB, 1, 0, 2)
	review, e = svc.ShowDraft(ctx, "one", r.ID)
	if e != nil {
		t.Fatal(e)
	}
	mutateFixture(t, svc.DB, "CREATE TRIGGER stop_local BEFORE INSERT ON audit BEGIN SELECT RAISE(ABORT,'fixture'); END")
	if svc.ConfirmLocal(ctx, "one", r.ID, review.AcceptDigest) == nil {
		t.Fatal("missing rollback")
	}
	mutateFixture(t, svc.DB, "DROP TRIGGER stop_local")
	caseID := "case-" + r.ID
	if svc.BindLocal(ctx, "other", caseID) == nil {
		t.Fatal("unbound ownership")
	}
	if e = svc.ConfirmLocal(ctx, "one", r.ID, review.AcceptDigest); e != nil {
		t.Fatal(e)
	}
	if e = svc.BindLocal(ctx, "one", caseID); e != nil {
		t.Fatal(e)
	}
	if svc.BindLocal(ctx, "other", caseID) == nil || svc.BindLocal(ctx, "one", "../test") == nil {
		t.Fatal("binding")
	}
	assertSnapshot(t, svc.DB, 0, 1, 4)
	checkOutcomes(t, svc.DB, "case.bind:ok=1,case.confirm:ok=1,register_case:attempt=1,register_case:ok=1")
}
