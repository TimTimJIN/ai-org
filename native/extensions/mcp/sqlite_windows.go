package mcp

import (
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"unsafe"
)

var kernel = syscall.NewLazyDLL("kernel32.dll")
var copyBytes = kernel.NewProc("RtlMoveMemory")

func sqliteLibrary() (*syscall.DLL, error) {
	var buf [32768]uint16
	n, _, _ := kernel.NewProc("GetSystemDirectoryW").Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 || n >= uintptr(len(buf)) {
		return nil, ErrStorage
	}
	return syscall.LoadDLL(filepath.Join(syscall.UTF16ToString(buf[:n]), "winsqlite3.dll"))
}

const (
	readOnly   = 1
	readWrite  = 2 // never create a missing database
	sqliteRow  = 100
	sqliteDone = 101
)

type connection struct {
	proc map[string]*syscall.Proc
	db   uintptr
	mark *journalMark // Set only by changeJournal.
}

// Keep a successful system DLL load for the process lifetime. The published
// table is read-only. A failed load publishes nothing and can be retried.
var sqliteAPI struct {
	sync.Mutex
	table map[string]*syscall.Proc
}

func sqliteProcedures() (map[string]*syscall.Proc, error) {
	sqliteAPI.Lock()
	defer sqliteAPI.Unlock()
	if sqliteAPI.table != nil {
		return sqliteAPI.table, nil
	}
	lib, e := sqliteLibrary()
	if e != nil {
		return nil, ErrStorage
	}
	proc := map[string]*syscall.Proc{}
	for _, name := range []string{"open_v2", "close", "prepare_v2", "finalize", "bind_text", "step", "column_text", "column_bytes", "busy_timeout"} {
		p, e := lib.FindProc("sqlite3_" + name)
		if e != nil {
			lib.Release()
			return nil, ErrStorage
		}
		proc[name] = p
	}
	sqliteAPI.table = proc
	return proc, nil
}

func withDB(path string, flags uintptr, fn func(connection) error) error {
	if !filepath.IsAbs(path) || filepath.Base(path) != "state.sqlite3" {
		return ErrStorage
	}
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() {
		return ErrStorage
	}
	proc, e := sqliteProcedures()
	if e != nil {
		return e
	}
	var db uintptr
	filename, e := syscall.BytePtrFromString(path)
	if e != nil {
		return ErrStorage
	}

	rc, _, _ := proc["open_v2"].Call(uintptr(unsafe.Pointer(filename)), uintptr(unsafe.Pointer(&db)), flags, 0)
	if db != 0 {
		defer proc["close"].Call(db)
	}
	if rc != 0 || db == 0 {
		return ErrStorage
	}
	if rc, _, _ := proc["busy_timeout"].Call(db, 1500); rc != 0 {
		return ErrStorage
	}
	return fn(connection{proc: proc, db: db})
}

func (db connection) rows(statement string, visit func([]byte) error, args ...string) error {
	proc := db.proc
	var stmt uintptr
	sql, e := syscall.BytePtrFromString(statement)
	if e != nil {
		return ErrStorage
	}
	rc, _, _ := proc["prepare_v2"].Call(db.db, uintptr(unsafe.Pointer(sql)), uintptr(len(statement)), uintptr(unsafe.Pointer(&stmt)), 0)
	if stmt != 0 {
		defer proc["finalize"].Call(stmt)
	}
	if rc != 0 || stmt == 0 {
		return ErrStorage
	}
	if err := db.bind(stmt, args); err != nil {
		return err
	}
	for {
		rc, _, _ = proc["step"].Call(stmt)
		if rc == sqliteDone {
			return nil
		}
		if rc != sqliteRow || visit == nil {
			return ErrStorage
		}
		ptr, _, _ := proc["column_text"].Call(stmt, 0)
		size, _, _ := proc["column_bytes"].Call(stmt, 0)
		if ptr == 0 || size == 0 || size > 1<<20 {
			return ErrStorage
		}
		b := make([]byte, int(size))
		copyBytes.Call(uintptr(unsafe.Pointer(&b[0])), ptr, size)
		if err := visit(b); err != nil {
			return err
		}
	}
}

func (db connection) one(sql string, args ...string) ([]byte, error) {
	var row []byte
	err := db.rows(sql, func(b []byte) error {
		if row != nil {
			return ErrStorage
		}
		row = b
		return nil
	}, args...)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, ErrUnavailable
	}
	return row, nil
}
func readOne(path, project, id, statement string) ([]byte, error) {
	var result []byte
	err := withDB(path, readOnly, func(db connection) error {
		var e error
		result, e = db.one(statement, project, id)
		return e
	})
	return result, err
}

// All readers of a multi-statement snapshot share one connection. On any
// failure SQLite rolls back the uncommitted transaction when the handle closes.
func (db connection) transaction(write bool, fn func() error) error {
	begin := "BEGIN"
	if write {
		begin = "BEGIN IMMEDIATE"
	}
	if err := db.rows(begin, nil); err != nil {
		return err
	}
	if err := fn(); err != nil {
		return err
	}
	return db.rows("COMMIT", nil)
}

func (db connection) bind(stmt uintptr, args []string) error {
	for i, v := range args {
		b, e := syscall.BytePtrFromString(v)
		if e != nil {
			return ErrStorage
		}
		rc, _, _ := db.proc["bind_text"].Call(stmt, uintptr(i+1), uintptr(unsafe.Pointer(b)), uintptr(len(v)), ^uintptr(0))
		if rc != 0 {
			return ErrStorage
		}
	}
	return nil
}
