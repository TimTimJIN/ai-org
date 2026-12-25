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

const tableFixture = `[["題","リンク","値"],["=1+2","https://example.com/","  <&>😀  "],["+1","@a","_x0041_"]]`

func TestPCSpreadsheet(t *testing.T) {
	q, p, a, permit := pcQueueFixture(t)
	mutateFixture(t, q.Service.DB, "CREATE TABLE artifacts(id TEXT PRIMARY KEY,project TEXT,case_id TEXT,name TEXT,size INTEGER,sha256 TEXT)")
	q.Enabled["pc:excel"] = true
	q.Allowed["one"]["pc:excel"] = true
	a.Operation = "excel"
	a.Task = tableFixture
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
	name := "excel-" + job.ID + ".xlsx"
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
	verifySheet(t, data)
	data[len(data)/2] ^= 1
	r := execution{pc: &pc, job: workerJob{ID: job.ID}}
	if _, e = r.reportName(a.Task, data); e == nil {
		t.Fatal("modified workbook")
	}
}

func verifySheet(t *testing.T, data []byte) {
	t.Helper()
	z, e := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if e != nil || len(z.File) != 6 {
		t.Fatal("archive")
	}
	found := false
	for _, file := range z.File {
		f, e := file.Open()
		if e != nil {
			t.Fatal(e)
		}
		b, e := io.ReadAll(f)
		f.Close()
		if e != nil || xml.Unmarshal(b, new(any)) != nil || bytes.Contains(b, []byte("External")) {
			t.Fatal(file.Name)
		}
		if file.Name != "xl/worksheets/sheet1.xml" {
			continue
		}
		found = true
		var sheet struct {
			Cells []struct {
				Type  string `xml:"t,attr"`
				Value string `xml:"is>t"`
			} `xml:"sheetData>row>c"`
		}
		if xml.Unmarshal(b, &sheet) != nil || len(sheet.Cells) != 9 {
			t.Fatal("cells")
		}
		for _, cell := range sheet.Cells {
			if cell.Type != "inlineStr" {
				t.Fatal("not text")
			}
		}
		if sheet.Cells[3].Value != "=1+2" || sheet.Cells[5].Value != "  <&>😀  " || sheet.Cells[8].Value != "_x005F_x0041_" {
			t.Fatal("values")
		}
		for _, v := range []string{`state="frozen"`, `autoFilter ref="A1:C3"`, `showGridLines="0"`} {
			if !strings.Contains(string(b), v) {
				t.Fatal(v)
			}
		}
	}
	if !found {
		t.Fatal("missing sheet")
	}
}

func TestPCSpreadsheetReject(t *testing.T) {
	for _, task := range []string{`[["\uffff"]]`, `[["\ufffe"]]`, `[[null]]`, `[]`} {
		if _, e := spreadsheet(task); e == nil {
			t.Fatal(task)
		}
	}
}
