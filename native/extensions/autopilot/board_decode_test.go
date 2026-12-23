package autopilot

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAmbiguousCheckpoint(t *testing.T) {
	dir := t.TempDir()
	for _, raw := range []string{
		`{"Revision":1,"Owner":"other","owner":"one","Items":[{"ID":"a"}]}`,
		`{"Revision":1,"Owner":"one","Pending":"a","Pending":"","Items":[{"ID":"a"}]}`,
		`{"Revision":1,"Owner":"one","Items":[{"ID":"a","Block":"hold","block":""}]}`,
		`{"Revision":1,"Owner":"one","Items":[{"ID":"a","Accepted":false,"Accepted":true}]}`,
		`{"Revision":2,"Owner":"one","Items":[{"ID":"a"}],"Reconciled":{"ID":"b","id":"a","Revision":1,"Evidence":"ok"}}`,
	} {
		var board Board
		if json.Unmarshal([]byte(raw), &board) == nil {
			t.Error("ambiguous input accepted")
		}
		if e := os.WriteFile(boardPath(dir, 1), []byte(raw), 0600); e != nil {
			t.Fatal(e)
		}
		if _, e := LoadBoard(dir, 1); e == nil {
			t.Error("ambiguous checkpoint loaded")
		}
	}
	if e := os.WriteFile(boardPath(dir, 1), []byte(`{"Revision":1,"Owner":"one","Pending":"a","Items":[{"ID":"a"}]}`), 0600); e != nil {
		t.Fatal(e)
	}
	earlier := time.Now().Add(-time.Minute)
	if e := os.Chtimes(boardPath(dir, 1), earlier, earlier); e != nil {
		t.Fatal(e)
	}
	resolution := Resolution{1, "a", "sample"}
	now := time.Now().Format(time.RFC3339Nano)
	for _, owner := range []string{`"Owner":"other","owner":"one"`, `"Owner":"one"`} {
		raw := `{"Revision":1,"ID":"a",` + owner + `,"Checked":"` + now + `","Summary":"inspected"}`
		if e := os.WriteFile(filepath.Join(dir, "resolution-sample.json"), []byte(raw), 0600); e != nil {
			t.Fatal(e)
		}
		if resolution.supported(dir, "one") != (owner == `"Owner":"one"`) {
			t.Error("receipt decision")
		}
	}
}
