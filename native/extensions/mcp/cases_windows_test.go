package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestListedCasesBoundedAndScoped(t *testing.T) {
	var sql strings.Builder
	dir := t.TempDir()
	for i := 200; i >= 0; i-- {
		id := fmt.Sprintf("case-%032x", i)
		fmt.Fprintf(&sql, "INSERT INTO cases(case_id,project) VALUES('%s','one');", id)
		if i == 200 {
			continue
		} // The 201st row must never be read from disk.
		folder := filepath.Join(dir, id)
		if e := os.Mkdir(folder, 0700); e != nil {
			t.Fatal(e)
		}
		raw, _ := json.Marshal(map[string]any{"id": id, "title": fmt.Sprint(i), "schema_version": 1, "objective": "private", "acceptance": "", "created_at": "test"})
		if e := os.WriteFile(filepath.Join(folder, "TASK.json"), raw, 0600); e != nil {
			t.Fatal(e)
		}
	}
	sql.WriteString("INSERT INTO cases(case_id,project) VALUES('case-ffffffffffffffffffffffffffffffff','two');")
	svc := CaseService{DB: testJournal(t, sql.String()), Cases: dir}
	p := Principal{"one", "client", []string{"cases:read"}}
	ctx := context.Background()
	raw := []byte(`{"project_id":"one"}`)
	b, e := svc.CallRead(ctx, p, "list_cases", raw)
	var got struct{ Cases []map[string]string }
	if e != nil || json.Unmarshal(b, &got) != nil || len(got.Cases) != 200 {
		t.Fatal(e, len(got.Cases))
	}
	for i, row := range got.Cases {
		if len(row) != 2 || row["title"] != fmt.Sprint(i) {
			t.Fatal("list order/fields")
		}
	}
	if b, e = svc.CallRead(ctx, p, "list_cases", []byte(`{"project_id":"one","case_id":"x"}`)); e != ErrArguments || b != nil {
		t.Fatal(e)
	}
	if e = os.Remove(filepath.Join(dir, "case-"+strings.Repeat("0", 32), "TASK.json")); e != nil {
		t.Fatal(e)
	}
	if b, e = svc.CallRead(ctx, p, "list_cases", raw); e != ErrOperation || b != nil {
		t.Fatal("partial list")
	}
}
