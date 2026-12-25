package mcp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"unsafe"
)

// Synthetic fixture exercises the native reader even when no Python is installed.
func seed(t *testing.T, sql string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state.sqlite3")
	lib, err := sqliteLibrary()
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Release()
	var db uintptr
	name, err := syscall.BytePtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	code, _, _ := lib.MustFindProc("sqlite3_open").Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&db)))
	if db != 0 {
		defer lib.MustFindProc("sqlite3_close").Call(db)
	}
	if code != 0 || db == 0 {
		t.Fatal("open")
	}
	data, err := syscall.BytePtrFromString(sql)
	if err != nil {
		t.Fatal(err)
	}
	code, _, _ = lib.MustFindProc("sqlite3_exec").Call(db, uintptr(unsafe.Pointer(data)), 0, 0, 0)
	if code != 0 {
		t.Fatalf("create %d", code)
	}
	return path
}

const schema = "CREATE TABLE jobs(id TEXT,project TEXT,case_id TEXT,profile TEXT,task TEXT,status TEXT,detail TEXT,created REAL,updated REAL);"

func TestIndependentReaders(t *testing.T) {
	id := strings.Repeat("1", 32)
	row := fmt.Sprintf("INSERT INTO jobs VALUES('%s','one','case-%s','test','private','queued',NULL,1,1);", id, id)
	file := seed(t, schema+row)
	before, e := os.ReadFile(file)
	if e != nil {
		t.Fatal(e)
	}
	p := Principal{"one", "client", []string{"cases:read"}}
	s := Store{Path: file, Projects: map[string]bool{"one": true}}
	done := make(chan bool, 32)
	for i := 0; i < 32; i++ {
		go func() {
			j, e := s.GetJob(context.Background(), p, "one", id)
			done <- e == nil && j.Status == "queued" && j.ID == id && j.Detail == nil
		}()
	}
	for i := 0; i < 32; i++ {
		if !<-done {
			t.Error("inconsistent concurrent read")
		}
	}
	after, e := os.ReadFile(file)
	if e != nil || string(before) != string(after) {
		t.Fatal("fixture changed")
	}
	for _, sql := range []string{schema + row + row, "CREATE TABLE jobs(id TEXT);", schema + strings.Replace(row, "NULL", "hex(zeroblob(600000))", 1)} {
		s.Path = seed(t, sql)
		if j, e := s.GetJob(context.Background(), p, "one", id); e != ErrStorage || j != (Job{}) {
			t.Fatal("invalid result not rejected")
		}
	}
}
