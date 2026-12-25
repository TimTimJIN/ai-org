package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const fixtureCase = "case-11111111111111111111111111111111"

func publisher(t *testing.T) (CaseService, string) {
	t.Helper()
	sql := "CREATE TABLE artifacts(id TEXT PRIMARY KEY,project TEXT,case_id TEXT,name TEXT,size INTEGER,sha256 TEXT);INSERT INTO cases(project,case_id) VALUES('one','" + fixtureCase + "');"
	svc := CaseService{DB: testJournal(t, sql), Cases: t.TempDir()}
	folder := filepath.Join(svc.Cases, fixtureCase)
	if e := os.MkdirAll(filepath.Join(folder, "outputs"), 0700); e != nil {
		t.Fatal(e)
	}
	raw, _ := json.Marshal(map[string]any{"id": fixtureCase, "title": "sample", "objective": "", "acceptance": "", "created_at": "test", "schema_version": 1})
	if e := os.WriteFile(filepath.Join(folder, "TASK.json"), raw, 0600); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(folder, "outputs", "sample.bin")
	if e := os.WriteFile(path, []byte("first"), 0600); e != nil {
		t.Fatal(e)
	}
	return svc, path
}

func TestConcurrentPublish(t *testing.T) {
	svc, path := publisher(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	start := make(chan struct{})
	var keys [8]string
	for i := range keys {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			key, e := svc.PublishLocal(ctx, "one", fixtureCase, "sample.bin")
			if e != nil {
				t.Error(e)
			}
			keys[i] = key
		}()
	}
	close(start)
	wg.Wait()
	for _, key := range keys {
		if key != keys[0] || !jobID.MatchString(key) {
			t.Fatal("multiple ids")
		}
	}
	if e := os.WriteFile(path, []byte("other"), 0600); e != nil {
		t.Fatal(e)
	}
	next, e := svc.PublishLocal(ctx, "one", fixtureCase, "sample.bin")
	if e != nil || next == keys[0] {
		t.Fatal("id not replaced", e)
	}
	if _, e = readOne(svc.DB.Path, "one", keys[0], artifactRow); e != ErrUnavailable {
		t.Fatal("old id still present")
	}
	if a, e := svc.DB.VerifyAudit(ctx); e != nil || a.Events != 2 {
		t.Fatal(a, e)
	}
}

func TestPublishRollback(t *testing.T) {
	for _, trigger := range []string{
		"CREATE TRIGGER fail BEFORE INSERT ON audit BEGIN SELECT RAISE(ABORT,'test'); END;",
		"CREATE TRIGGER fail BEFORE INSERT ON artifacts BEGIN SELECT RAISE(IGNORE); END;",
		"CREATE TRIGGER fail BEFORE DELETE ON artifacts BEGIN SELECT RAISE(IGNORE); END;",
	} {
		svc, path := publisher(t)
		ctx := context.Background()
		old, e := svc.PublishLocal(ctx, "one", fixtureCase, "sample.bin")
		if e != nil {
			t.Fatal(e)
		}
		if e = withDB(svc.DB.Path, readWrite, func(db connection) error { return db.rows(trigger, nil) }); e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(path, []byte("other"), 0600); e != nil {
			t.Fatal(e)
		}
		if id, e := svc.PublishLocal(ctx, "one", fixtureCase, "sample.bin"); e == nil || id != "" {
			t.Fatal("partial publication")
		}
		if _, e = readOne(svc.DB.Path, "one", old, artifactRow); e != nil {
			t.Fatal("lost old record", e)
		}
		if a, e := svc.DB.VerifyAudit(ctx); e != nil || a.Events != 1 {
			t.Fatal(a, e)
		}
	}
}
func TestPublishBoundaries(t *testing.T) {
	svc, path := publisher(t)
	ctx := context.Background()
	if e := os.Truncate(path, maxArtifact+1); e != nil {
		t.Fatal(e)
	}
	if _, e := svc.PublishLocal(ctx, "one", fixtureCase, "sample.bin"); e == nil {
		t.Fatal("too large")
	}
	if e := os.Truncate(path, 0); e != nil {
		t.Fatal(e)
	}
	for _, args := range [][3]string{{"two", fixtureCase, "sample.bin"}, {"one", fixtureCase, "../TASK.json"}, {"one", "case-" + strings.Repeat("2", 32), "sample.bin"}} {
		if _, e := svc.PublishLocal(ctx, args[0], args[1], args[2]); e == nil {
			t.Fatal("invalid publication")
		}
	}
	if _, e := svc.PublishLocal(ctx, "one", fixtureCase, "sample.bin"); e != nil {
		t.Fatal(e)
	}
	if e := os.Link(path, path+".link"); e != nil {
		t.Fatal(e)
	}
	if _, e := svc.PublishLocal(ctx, "one", fixtureCase, "sample.bin"); e == nil {
		t.Fatal("hardlinked source")
	}
	if a, e := svc.DB.VerifyAudit(ctx); e != nil || a.Events != 1 {
		t.Fatal(a, e)
	}
}

func TestLegacyPublish(t *testing.T) {
	root := os.Getenv("AI_ORG_PUBLISH_FIXTURE")
	if root == "" {
		t.Skip("requires generated fixture")
	}
	b, e := os.ReadFile(filepath.Join(root, "synthetic.marker"))
	if e != nil || string(b) != "temporary-only" {
		t.Fatal("marker")
	}
	svc := CaseService{DB: Store{Path: filepath.Join(root, "state.sqlite3"), Projects: map[string]bool{"one": true}}, Cases: filepath.Join(root, "cases")}
	id, e := svc.PublishLocal(context.Background(), "one", fixtureCase, "照合.bin")
	if e != nil || !jobID.MatchString(id) {
		t.Fatal("publish", e)
	}
	if e = os.WriteFile(filepath.Join(root, "result.id"), []byte(id), 0600); e != nil {
		t.Fatal(e)
	}
}
