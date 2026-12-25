package mcp

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPCSlides(t *testing.T) {
	q, p, a, permit := pcQueueFixture(t)
	mutateFixture(t, q.Service.DB, "CREATE TABLE artifacts(id TEXT PRIMARY KEY,project TEXT,case_id TEXT,name TEXT,size INTEGER,sha256 TEXT)")
	q.Enabled["pc:powerpoint"] = true
	q.Allowed["one"]["pc:powerpoint"] = true
	a.Operation = "powerpoint"
	a.Task = `[["題","本文\n次の行"],["<&>😀","https://example.com/"]]`
	permit.Fingerprint = a.fingerprint()
	ctx := context.Background()
	job, e := q.requestPCFixture(ctx, p, "one", a, permit)
	if e != nil {
		t.Fatal(e)
	}
	w := ResearchWorker{Queue: q, Clients: map[string]Principal{"client": p}}
	pc := pcRun{job.ID, a, permit}
	step, e := w.runOfficeFixture(ctx, pc)
	if e != nil || step.Status != "completed" {
		t.Fatal(step, e)
	}
	name := "powerpoint-" + job.ID + ".pptx"
	data, e := os.ReadFile(filepath.Join(q.Service.Cases, a.Case, "outputs", name))
	if e != nil {
		t.Fatal(e)
	}
	if e = withDB(q.Service.DB.Path, readOnly, func(db connection) error {
		_, e := db.one(byFilename, "one", a.Case, name)
		return e
	}); e != nil {
		t.Fatal(e)
	}
	z, e := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if e != nil || len(z.File) != 13 {
		t.Fatal("archive", e)
	}
	for _, file := range z.File {
		f, e := file.Open()
		if e != nil {
			t.Fatal(e)
		}
		b, e := io.ReadAll(f)
		f.Close()
		if e != nil || xml.Unmarshal(b, new(any)) != nil || strings.Contains(string(b), "TargetMode=") {
			t.Fatal(file.Name)
		}
	}
	data[0] ^= 1
	r := execution{pc: &pc, job: workerJob{ID: job.ID}}
	if _, e = r.reportName(a.Task, data); e == nil {
		t.Fatal("modified slides")
	}
}
func TestPCSlidesInvalid(t *testing.T) {
	for _, task := range []string{`[["\uffff","x"]]`, `[["x"]]`, `[]`} {
		if _, e := presentation(task); e == nil {
			t.Fatal(task)
		}
	}
}
