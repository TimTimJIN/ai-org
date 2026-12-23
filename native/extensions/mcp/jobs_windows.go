// Package mcp contains offline migration probes, not an HTTP listener.
package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
	"unsafe"
)

var (
	ErrUnavailable = errors.New("record unavailable")
	ErrStorage     = errors.New("state unavailable")
	projectID      = regexp.MustCompile("^[a-zA-Z0-9_-]{1,80}$")
	jobID          = regexp.MustCompile("^[0-9a-f]{32}$")
)

// Principal is supplied by a trusted verifier, never decoded from client input.
type Principal struct {
	Subject, ClientID string
	Scopes            []string
}

type Job struct {
	ID      string  `json:"id"`
	Case    string  `json:"case_id"`
	Profile string  `json:"profile"`
	Status  string  `json:"status"`
	Detail  *string `json:"detail"`
	Created float64 `json:"created"`
	Updated float64 `json:"updated"`
}

type Store struct {
	Path     string
	Projects map[string]bool
}

func (s Store) read(ctx context.Context, principal Principal, project, id, sql string) ([]byte, error) {
	allowed := false
	for _, scope := range principal.Scopes {
		if scope == "cases:read" {
			allowed = true
		}
	}
	if !allowed || principal.ClientID == "" || principal.Subject != project || !projectID.MatchString(project) || !s.Projects[project] || !jobID.MatchString(id) {
		return nil, ErrUnavailable
	}
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	raw, err := readOne(s.Path, project, id, sql)
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	return raw, err
}

func (s Store) GetJob(ctx context.Context, principal Principal, project, id string) (Job, error) {
	raw, err := s.read(ctx, principal, project, id, query)
	if err != nil {
		return Job{}, err
	}
	var j Job
	if json.Unmarshal(raw, &j) != nil || j.ID != id || j.Status == "" {
		return Job{}, ErrStorage
	}
	return j, nil
}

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

const query = `SELECT json_object('id',id,'case_id',case_id,'profile',profile,'status',status,
'detail',detail,'created',created,'updated',updated) FROM jobs WHERE project=? AND id=?`

func readOne(path, project, id, statement string) ([]byte, error) {
	if !filepath.IsAbs(path) || filepath.Base(path) != "state.sqlite3" {
		return nil, ErrStorage
	}
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() {
		return nil, ErrStorage
	}
	lib, e := sqliteLibrary()
	if e != nil {
		return nil, ErrStorage
	}
	defer lib.Release()
	proc := map[string]*syscall.Proc{}
	for _, name := range []string{"open_v2", "close", "prepare_v2", "finalize", "bind_text", "step", "column_text", "column_bytes", "busy_timeout"} {
		p, e := lib.FindProc("sqlite3_" + name)
		if e != nil {
			return nil, ErrStorage
		}
		proc[name] = p
	}
	var db uintptr
	filename, e := syscall.BytePtrFromString(path)
	if e != nil {
		return nil, ErrStorage
	}
	const readOnly = 1
	rc, _, _ := proc["open_v2"].Call(uintptr(unsafe.Pointer(filename)), uintptr(unsafe.Pointer(&db)), readOnly, 0)
	if db != 0 {
		defer proc["close"].Call(db)
	}
	if rc != 0 || db == 0 {
		return nil, ErrStorage
	}
	if rc, _, _ := proc["busy_timeout"].Call(db, 1500); rc != 0 {
		return nil, ErrStorage
	}
	return selectRow(proc, db, statement, project, id)
}

func selectRow(proc map[string]*syscall.Proc, db uintptr, statement, project, id string) ([]byte, error) {
	var stmt uintptr
	sql, err := syscall.BytePtrFromString(statement)
	if err != nil {
		return nil, ErrStorage
	}
	rc, _, _ := proc["prepare_v2"].Call(db, uintptr(unsafe.Pointer(sql)), uintptr(len(statement)), uintptr(unsafe.Pointer(&stmt)), 0)
	if stmt != 0 {
		defer proc["finalize"].Call(stmt)
	}
	if rc != 0 || stmt == 0 {
		return nil, ErrStorage
	}
	for i, v := range []string{project, id} {
		b, e := syscall.BytePtrFromString(v)
		if e != nil {
			return nil, ErrStorage
		}
		rc, _, _ = proc["bind_text"].Call(stmt, uintptr(i+1), uintptr(unsafe.Pointer(b)), uintptr(len(v)), ^uintptr(0))
		if rc != 0 {
			return nil, ErrStorage
		}
	}
	return singleJSON(proc, stmt)
}

func singleJSON(proc map[string]*syscall.Proc, stmt uintptr) ([]byte, error) {
	rc, _, _ := proc["step"].Call(stmt)
	if rc == 101 {
		return nil, ErrUnavailable
	}
	if rc != 100 {
		return nil, ErrStorage
	}
	ptr, _, _ := proc["column_text"].Call(stmt, 0)
	size, _, _ := proc["column_bytes"].Call(stmt, 0)
	if ptr == 0 || size == 0 || size > 1<<20 {
		return nil, ErrStorage
	}
	b := make([]byte, int(size))
	copyBytes.Call(uintptr(unsafe.Pointer(&b[0])), ptr, size)
	rc, _, _ = proc["step"].Call(stmt)
	if rc != 101 {
		return nil, ErrStorage
	}
	return b, nil
}
