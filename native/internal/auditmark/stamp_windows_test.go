package auditmark

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func stamp(t *testing.T, path string, db bool) Stamp {
	t.Helper()
	s, err := ReadStamp(path, db)
	check(t, err)
	return s
}

func TestHeader(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state")
	var header [100]byte
	copy(header[:], "SQLite format 3\x00")
	header[18], header[19] = 1, 1
	binary.BigEndian.PutUint32(header[24:], 0x12345678)
	for _, tc := range []struct {
		name          string
		length, index int
		value         byte
		valid         bool
	}{
		{"valid", 100, 0, 'S', true}, {"short", 99, 0, 'S', false}, {"empty", 0, 0, 0, false}, {"magic", 100, 15, 1, false}, {"write WAL", 100, 18, 2, false}, {"read WAL", 100, 19, 2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := header
			b[tc.index] = tc.value
			check(t, os.WriteFile(path, b[:tc.length], 0600))
			s, err := ReadStamp(path, true)
			if tc.valid {
				check(t, err)
				if s.Counter != 0x12345678 || s.Size != 100 {
					t.Fatal(s)
				}
			} else if err == nil || s != (Stamp{}) {
				t.Fatal(s, err)
			}
		})
	}
}

func TestPaths(t *testing.T) {
	dir := t.TempDir()
	for _, path := range []string{dir, filepath.Join(dir, "missing"), "NUL", "bad\x00name"} {
		if s, err := ReadStamp(path, false); err == nil || s != (Stamp{}) {
			t.Fatal(path, s, err)
		}
	}
	t.Run("symlink", func(t *testing.T) {
		file, link := filepath.Join(dir, "file"), filepath.Join(dir, "link")
		check(t, os.WriteFile(file, nil, 0600))
		if err := os.Symlink(file, link); err != nil {
			t.Skip(err)
		}
		if s, err := ReadStamp(link, false); err == nil || s != (Stamp{}) {
			t.Fatal(s, err)
		}
	})
}

func TestFileChanges(t *testing.T) {
	for _, op := range []string{"overwrite", "replace", "truncate", "append"} {
		t.Run(op, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "segment")
			check(t, os.WriteFile(p, []byte("abc"), 0600))
			fi, err := os.Stat(p)
			check(t, err)
			before := stamp(t, p, false)
			switch op {
			case "overwrite":
				time.Sleep(20 * time.Millisecond)
				f, err := os.OpenFile(p, os.O_WRONLY, 0)
				check(t, err)
				_, err = f.WriteAt([]byte("x"), 1)
				check(t, f.Close())
				check(t, err)
				check(t, os.Chtimes(p, fi.ModTime(), fi.ModTime()))
			case "replace":
				check(t, os.Rename(p, p+".old"))
				check(t, os.WriteFile(p, []byte("abc"), 0600))
				check(t, os.Chtimes(p, fi.ModTime(), fi.ModTime()))
			case "truncate":
				check(t, os.Truncate(p, 2))
			case "append":
				f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
				check(t, err)
				_, err = f.WriteString("d")
				check(t, f.Close())
				check(t, err)
			}
			after := stamp(t, p, false)
			if before == after || op == "overwrite" && (before.LastWriteTime != after.LastWriteTime || before.ChangeTime == after.ChangeTime) || op == "replace" && before.FileID == after.FileID || op == "truncate" && after.Size != 2 || op == "append" && after.Size != 4 {
				t.Fatal(before, after)
			}
		})
	}
}

func TestSQLite(t *testing.T) {
	dll := syscall.NewLazyDLL("winsqlite3.dll")
	open, exec, closeDB := dll.NewProc("sqlite3_open"), dll.NewProc("sqlite3_exec"), dll.NewProc("sqlite3_close")
	for _, proc := range []*syscall.LazyProc{open, exec, closeDB} {
		check(t, proc.Find())
	}
	path := filepath.Join(t.TempDir(), "state.sqlite3")
	run := func(sql string) {
		t.Helper()
		name, err := syscall.BytePtrFromString(path)
		check(t, err)
		query, err := syscall.BytePtrFromString(sql)
		check(t, err)
		var db uintptr
		rc, _, _ := open.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&db)))
		if db != 0 {
			defer func() {
				if rc, _, _ := closeDB.Call(db); rc != 0 {
					t.Errorf("sqlite3_close: %d", rc)
				}
			}()
		}
		if rc != 0 {
			t.Fatalf("sqlite3_open: %d", rc)
		}
		if rc, _, _ := exec.Call(db, uintptr(unsafe.Pointer(query)), 0, 0, 0); rc != 0 {
			t.Fatalf("%s: %d", sql, rc)
		}
	}
	run("PRAGMA journal_mode=DELETE; CREATE TABLE events(id INTEGER)")
	before := stamp(t, path, true)
	for _, tc := range []struct {
		sql   string
		delta uint32
	}{
		{"BEGIN; INSERT INTO events VALUES(1); COMMIT", 1},
		{"BEGIN IMMEDIATE; SELECT * FROM events; COMMIT", 0},
		{"BEGIN; INSERT INTO events VALUES(2); INSERT INTO events VALUES(3); COMMIT", 1},
	} {
		run(tc.sql)
		after := stamp(t, path, true)
		if after.Counter != before.Counter+tc.delta {
			t.Fatal(tc.sql, before, after)
		}
		before = after
	}
}
