//go:build windows

package casestore

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
	"unsafe"
)

var caseIDPattern = regexp.MustCompile(`\Acase-[0-9a-f]{32}\z`)

var (
	kernel32                  = syscall.NewLazyDLL("kernel32.dll")
	ntdll                     = syscall.NewLazyDLL("ntdll.dll")
	procGetFinalPathName      = kernel32.NewProc("GetFinalPathNameByHandleW")
	procSetFileInformation    = kernel32.NewProc("SetFileInformationByHandle")
	procLockFileEx            = kernel32.NewProc("LockFileEx")
	procUnlockFileEx          = kernel32.NewProc("UnlockFileEx")
	procNtSetInformationFile  = ntdll.NewProc("NtSetInformationFile")
	procRtlNtStatusToDosError = ntdll.NewProc("RtlNtStatusToDosError")
)

const (
	accessDelete         = 0x00010000
	accessSynchronize    = 0x00100000
	accessReadAttributes = 0x00000080
	accessListDirectory  = 0x00000001

	shareRW  = syscall.FILE_SHARE_READ | syscall.FILE_SHARE_WRITE
	shareRWD = shareRW | syscall.FILE_SHARE_DELETE

	flagNoFollow = syscall.FILE_FLAG_OPEN_REPARSE_POINT | syscall.FILE_FLAG_BACKUP_SEMANTICS

	errAccessDenied     = syscall.Errno(5)
	errSharingViolation = syscall.Errno(32)
	errLockViolation    = syscall.Errno(33)

	fileDispositionInfo   = 4  // FILE_INFO_BY_HANDLE_CLASS for SetFileInformationByHandle
	fileRenameInformation = 10 // FILE_INFORMATION_CLASS for NtSetInformationFile
	lockExclusive         = 0x2
	lockFailImmediately   = 0x1
)

// Waits before retrying an open that hit a transient Windows sharing conflict (P1-42):
// at most 20ms, like the Python reader.
var openRetryDelays = []time.Duration{5 * time.Millisecond, 15 * time.Millisecond}

// Waits before retrying the publishing rename: 1..15ms and 30ms, 150ms in all, like the
// Python replace_json. Only the rename is repeated, never the write.
var renameRetryDelays = func() []time.Duration {
	var d []time.Duration
	for ms := 1; ms <= 15; ms++ {
		d = append(d, time.Duration(ms)*time.Millisecond)
	}
	return append(d, 30*time.Millisecond)
}()

// Waits before retrying the gate lock: about 124ms in all.
var lockRetryDelays = []time.Duration{1, 2, 3, 4, 5, 6, 7, 8, 8, 8, 8, 8, 8, 8, 8, 8, 8, 8, 8}

// Store is one opened case. Its methods are safe for use by several goroutines.
type Store struct {
	mu                sync.Mutex
	caseID            string
	casePath          string         // final path of the case folder, \\?\ form
	caseDir           syscall.Handle // pinned: no delete sharing, so it cannot be renamed
	editing           syscall.Handle // pinned .editing, or 0 until it exists
	feedback, applied syscall.Handle
	relay, outputs    syscall.Handle
	reviews           syscall.Handle // pinned reviews, or 0 until it exists
	caseRoot          *os.Root
	closed            bool
	active            int // operations in progress (WithLock counts until fn returns)
}

// begin registers an operation so that Close cannot unpin the folders under it.
func (s *Store) begin() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return os.ErrClosed
	}
	s.active++
	return nil
}

func (s *Store) end() {
	s.mu.Lock()
	s.active--
	s.mu.Unlock()
}

// Open binds a Store to casesDir\caseID. casesDir is a trusted absolute path.
func Open(casesDir, caseID string) (*Store, error) {
	if !caseIDPattern.MatchString(caseID) {
		return nil, fmt.Errorf("%w: case id %q", ErrCase, caseID)
	}
	if !filepath.IsAbs(casesDir) {
		return nil, fmt.Errorf("%w: casesDir must be absolute", ErrUnsafe)
	}
	root, err := os.OpenRoot(casesDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	base, err := finalPathOf(casesDir)
	if err != nil {
		return nil, err
	}
	s := &Store{caseID: caseID, casePath: base + `\` + caseID}
	ok := false
	defer func() {
		if !ok {
			s.Close()
		}
	}()
	// Pin the case folder first, then open it as a Root: once pinned it cannot be swapped.
	if s.caseDir, err = s.openChecked(s.casePath, true, accessListDirectory|accessReadAttributes, shareRW,
		syscall.OPEN_EXISTING); err != nil {
		return nil, err
	}
	if s.caseRoot, err = root.OpenRoot(caseID); err != nil {
		return nil, err
	}
	task, err := s.readFile(s.casePath + `\TASK.json`)
	if err != nil {
		return nil, fmt.Errorf("%w: TASK.json: %w", ErrCase, err)
	}
	if err := checkTask(task, caseID); err != nil {
		return nil, err
	}
	if _, err := s.subDir(".editing", false); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	ok = true
	return s, nil
}

// CaseID returns the id of the opened case.
func (s *Store) CaseID() string { return s.caseID }

// Close releases the pinned folders. The Store cannot be used afterwards. While an
// operation is in progress (including inside WithLock) Close returns ErrBusy and keeps
// the folders pinned. Closing twice is allowed.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active > 0 {
		return ErrBusy
	}
	s.closed = true
	for _, h := range []*syscall.Handle{&s.editing, &s.reviews, &s.applied, &s.feedback, &s.relay, &s.outputs, &s.caseDir} {
		if *h != 0 {
			syscall.CloseHandle(*h)
			*h = 0
		}
	}
	if s.caseRoot != nil {
		s.caseRoot.Close()
		s.caseRoot = nil
	}
	return nil
}

// Read returns a record. A missing record (or a missing .editing) is fs.ErrNotExist.
func (s *Store) Read(name string) ([]byte, error) {
	if err := s.begin(); err != nil {
		return nil, err
	}
	defer s.end()
	path, err := s.recordPath(name, opRead, false)
	if err != nil {
		return nil, err
	}
	return s.readFile(path)
}

// Create publishes a new record. It never overwrites: an existing record is fs.ErrExist
// and stays unchanged.
func (s *Store) Create(name string, data []byte) error { return s.publish(name, data, false) }

// Replace atomically replaces a record (or creates it). On any failure the previous
// record stays unchanged. It is the update the Python hub does with replace_json.
func (s *Store) Replace(name string, data []byte) error { return s.publish(name, data, true) }

// Remove deletes exactly the checked record. A missing record is fs.ErrNotExist.
func (s *Store) Remove(name string) error {
	if err := s.begin(); err != nil {
		return err
	}
	defer s.end()
	path, err := s.recordPath(name, opRemove, false)
	if err != nil {
		return err
	}
	h, err := s.openFileChecked(path, accessDelete|accessReadAttributes|accessSynchronize, shareRWD,
		syscall.OPEN_EXISTING)
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(h)
	return setDisposition(h)
}

// WithLock runs fn while holding an exclusive lock on the first byte of .editing\gate.
// It waits about 124ms for another holder, then returns ErrBusy without running fn.
func (s *Store) WithLock(fn func() error) error {
	return s.withGate(true, fn)
}

// WithReadLock shares the writer's byte range without creating or writing the gate.
func (s *Store) WithReadLock(fn func() error) error {
	return s.withGate(false, fn)
}

func (s *Store) withGate(write bool, fn func() error) error {
	if err := s.begin(); err != nil {
		return err
	}
	defer s.end()
	dir, err := s.subDir(".editing", write)
	if err != nil {
		return err
	}
	access, mode, flags := uint32(syscall.GENERIC_READ), uint32(syscall.OPEN_EXISTING), uintptr(lockFailImmediately)
	if write {
		access |= syscall.GENERIC_WRITE
		mode = syscall.OPEN_ALWAYS
		flags |= lockExclusive
	}
	h, err := s.openFileChecked(dir+`\gate`, access, shareRW, mode)
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(h)
	var ov syscall.Overlapped // offset 0, length 1: the byte msvcrt.locking locks
	for attempt := 0; ; attempt++ {
		r, _, e := procLockFileEx.Call(uintptr(h), flags, 0, 1, 0,
			uintptr(unsafe.Pointer(&ov)))
		if r != 0 {
			break
		}
		if e != errLockViolation {
			return e
		}
		if attempt >= len(lockRetryDelays) {
			return ErrBusy
		}
		time.Sleep(lockRetryDelays[attempt] * time.Millisecond)
	}
	defer procUnlockFileEx.Call(uintptr(h), 0, 1, 0, uintptr(unsafe.Pointer(&ov)))
	return fn()
}

// ---- internals ------------------------------------------------------------------------

// checkTask matches CaseStore.read in hub/workspace_hub.py: a JSON object in UTF-8 (no
// BOM) with id equal to the case, schema_version 1, and string title, objective,
// acceptance and created_at. Keys match exactly (encoding/json would ignore case) and a
// key may appear only once. Other keys, such as confirmed_by, are allowed.
func checkTask(raw []byte, caseID string) error {
	bad := func(why string) error { return fmt.Errorf("%w: TASK.json %s", ErrCase, why) }
	if !utf8.Valid(raw) || bytes.HasPrefix(raw, []byte("\xef\xbb\xbf")) {
		return bad("is not UTF-8 JSON")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return bad("is not a JSON object")
	}
	fields := map[string]json.RawMessage{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return bad("is not valid JSON")
		}
		key := tok.(string)
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return bad("is not valid JSON")
		}
		if _, dup := fields[key]; dup {
			return bad("repeats the key " + key)
		}
		fields[key] = value
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return bad("is not valid JSON")
	}
	if _, err := dec.Token(); err != io.EOF {
		return bad("has data after the object")
	}
	text := func(key string) (string, bool) {
		var s string
		v, ok := fields[key]
		if !ok || len(v) == 0 || v[0] != '"' || json.Unmarshal(v, &s) != nil {
			return "", false
		}
		return s, true
	}
	if id, ok := text("id"); !ok || id != caseID {
		return bad("id does not match " + caseID)
	}
	if string(fields["schema_version"]) != "1" {
		return bad("schema_version is not 1")
	}
	for _, key := range []string{"title", "objective", "acceptance", "created_at"} {
		if _, ok := text(key); !ok {
			return bad(key + " is not a string")
		}
	}
	return nil
}

func (s *Store) recordPath(name string, op int, create bool) (string, error) {
	dir, base, err := locate(name, op)
	if err != nil {
		return "", err
	}
	path, err := s.subDir(dir, create)
	if err != nil {
		return "", err
	}
	return path + `\` + base, nil
}

// subDir pins a folder of the case ("" is the case folder itself; .editing and reviews
// are created through the case Root when asked) and returns its expected path.
func (s *Store) subDir(name string, create bool) (string, error) {
	if name == `feedback\applied` {
		if _, err := s.subDir("feedback", create); err != nil {
			return "", err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return "", os.ErrClosed
	}
	if name == "" {
		return s.casePath, nil
	}
	var pin *syscall.Handle
	switch name {
	case ".editing":
		pin = &s.editing
	case "reviews":
		pin = &s.reviews
	case "outputs":
		pin = &s.outputs
	case "relay":
		pin = &s.relay
	case "feedback":
		pin = &s.feedback
	case `feedback\applied`:
		pin = &s.applied
	default:
		return "", fmt.Errorf("%w: folder %q", ErrName, name)
	}
	path := s.casePath + `\` + name
	if *pin != 0 {
		return path, nil
	}
	h, err := s.openChecked(path, true, accessListDirectory|accessReadAttributes, shareRW, syscall.OPEN_EXISTING)
	if errors.Is(err, fs.ErrNotExist) && create {
		if err = s.caseRoot.Mkdir(name, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return "", err
		}
		h, err = s.openChecked(path, true, accessListDirectory|accessReadAttributes, shareRW, syscall.OPEN_EXISTING)
	}
	if err != nil {
		return "", err
	}
	*pin = h
	return path, nil
}

func (s *Store) dirHandle(name string) syscall.Handle {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch name {
	case "":
		return s.caseDir
	case ".editing":
		return s.editing
	case "reviews":
		return s.reviews
	case "outputs":
		return s.outputs
	case "relay":
		return s.relay
	case "feedback":
		return s.feedback
	case `feedback\applied`:
		return s.applied
	}
	return 0
}

func (s *Store) readFile(path string) ([]byte, error) {
	h, err := s.openFileChecked(path, syscall.GENERIC_READ, shareRWD, syscall.OPEN_EXISTING)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(h), path)
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxBytes {
		return nil, ErrTooLarge
	}
	return data, nil
}

func (s *Store) publish(name string, data []byte, replace bool) error {
	if err := s.begin(); err != nil {
		return err
	}
	defer s.end()
	op := opCreate
	if replace {
		op = opReplace
	}
	if _, _, err := locate(name, op); err != nil {
		return err
	}
	if len(data) > MaxBytes {
		return ErrTooLarge
	}
	return s.publishWith(name, op, replace, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	})
}

// publishWith writes a new temporary file in the record's folder with write, flushes it,
// and publishes it by a rename relative to the pinned folder handle.
func (s *Store) publishWith(name string, op int, replace bool, write func(io.Writer) error) error {
	target, err := s.recordPath(name, op, true)
	if err != nil {
		return err
	}
	dirName, base, _ := locate(name, op)
	dir := target[:strings.LastIndexByte(target, '\\')]
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return err
	}
	// Same temporary naming as the Python hub. No sharing: nobody else can touch it.
	temp := dir + `\.` + hex.EncodeToString(id[:]) + ".tmp"
	h, err := s.openFileChecked(temp, syscall.GENERIC_WRITE|accessDelete|accessReadAttributes|accessSynchronize, 0,
		syscall.CREATE_NEW)
	if err != nil {
		return err
	}
	published := false
	defer func() {
		if !published {
			setDisposition(h) // the temporary file never becomes the record
		}
		syscall.CloseHandle(h)
	}()
	if err := write(handleWriter{h}); err != nil {
		return err
	}
	if err := syscall.FlushFileBuffers(h); err != nil {
		return err
	}
	folder := s.dirHandle(dirName)
	for attempt := 0; ; attempt++ {
		if replace {
			// Replace only a record that passes the same checks as Read: never a hard link
			// (its other names would keep the old data) or a reparse point.
			if err := s.checkExisting(target); err != nil {
				return err
			}
		}
		err = renameRelative(h, folder, base, replace)
		if err == nil {
			break
		}
		if !isTransient(err) || attempt >= len(renameRetryDelays) {
			if err == syscall.ERROR_ALREADY_EXISTS || err == syscall.ERROR_FILE_EXISTS {
				return fmt.Errorf("%s: %w", name, fs.ErrExist)
			}
			return err
		}
		time.Sleep(renameRetryDelays[attempt])
	}
	// Commit point: the rename succeeded relative to the pinned folder handle, so the
	// record is published exactly there. Nothing after this may report failure, or a
	// caller would discard (for example) the token of an owner record that now exists.
	published = true
	return nil
}

type handleWriter struct{ h syscall.Handle }

func (w handleWriter) Write(p []byte) (int, error) {
	if err := writeAll(w.h, p); err != nil {
		return 0, err
	}
	return len(p), nil
}

// checkExisting verifies the record that Replace is about to replace. A missing record
// is fine (Replace then creates it).
func (s *Store) checkExisting(path string) error {
	h, err := s.openFileChecked(path, accessReadAttributes, shareRWD, syscall.OPEN_EXISTING)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return syscall.CloseHandle(h)
}

// openFileChecked opens a record (or the gate, or a temporary file) without following
// reparse points and checks the handle, retrying briefly on transient sharing conflicts.
func (s *Store) openFileChecked(path string, access, share, disposition uint32) (syscall.Handle, error) {
	for attempt := 0; ; attempt++ {
		h, err := s.openChecked(path, false, access, share, disposition)
		if err == nil || !isTransient(err) || attempt >= len(openRetryDelays) {
			return h, err
		}
		time.Sleep(openRetryDelays[attempt])
	}
}

// openChecked opens path without following a final reparse point and verifies the handle:
// the right kind, no reparse point, one link for files, and exactly the expected final path
// (so no parent was a link and nothing was swapped in).
func (s *Store) openChecked(path string, dir bool, access, share, disposition uint32) (syscall.Handle, error) {
	p16, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	h, err := syscall.CreateFile(p16, access, share, nil, disposition, syscall.FILE_ATTRIBUTE_NORMAL|flagNoFollow, 0)
	if err != nil {
		if err == syscall.ERROR_FILE_NOT_FOUND || err == syscall.ERROR_PATH_NOT_FOUND {
			return 0, fmt.Errorf("%s: %w", filepath.Base(path), fs.ErrNotExist)
		}
		if err == syscall.ERROR_FILE_EXISTS {
			return 0, fmt.Errorf("%s: %w", filepath.Base(path), fs.ErrExist)
		}
		return 0, err
	}
	if err := verify(h, path, dir); err != nil {
		if disposition == syscall.CREATE_NEW {
			setDisposition(h)
		}
		syscall.CloseHandle(h)
		return 0, err
	}
	return h, nil
}

func verify(h syscall.Handle, want string, dir bool) error {
	var info syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(h, &info); err != nil {
		return err
	}
	isDir := info.FileAttributes&syscall.FILE_ATTRIBUTE_DIRECTORY != 0
	switch {
	case info.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0:
		return fmt.Errorf("%w: %s is a reparse point", ErrUnsafe, filepath.Base(want))
	case isDir != dir:
		return fmt.Errorf("%w: %s has the wrong type", ErrUnsafe, filepath.Base(want))
	case !dir && info.NumberOfLinks != 1:
		return fmt.Errorf("%w: %s has %d links", ErrUnsafe, filepath.Base(want), info.NumberOfLinks)
	}
	final, err := finalPath(h)
	if err != nil {
		return err
	}
	if !strings.EqualFold(final, want) {
		return fmt.Errorf("%w: %s resolves elsewhere", ErrUnsafe, filepath.Base(want))
	}
	return nil
}

// finalPathOf resolves the trusted casesDir (following its links, if any) once.
func finalPathOf(path string) (string, error) {
	p16, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	h, err := syscall.CreateFile(p16, accessReadAttributes, shareRWD, nil, syscall.OPEN_EXISTING,
		syscall.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", err
	}
	defer syscall.CloseHandle(h)
	return finalPath(h)
}

func finalPath(h syscall.Handle) (string, error) {
	buf := make([]uint16, 512)
	for {
		n, _, e := procGetFinalPathName.Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0)
		if n == 0 {
			return "", e
		}
		if int(n) < len(buf) {
			return syscall.UTF16ToString(buf[:n]), nil
		}
		buf = make([]uint16, n+1)
	}
}

// renameRelative renames the open handle to name inside the directory handle dir.
// With replace false an existing entry is refused (STATUS_OBJECT_NAME_COLLISION).
func renameRelative(h, dir syscall.Handle, name string, replace bool) error {
	if dir == 0 {
		return fmt.Errorf("%w: the folder is not pinned", ErrUnsafe)
	}
	var info struct {
		ReplaceIfExists byte
		RootDirectory   syscall.Handle
		FileNameLength  uint32
		FileName        [syscall.MAX_PATH]uint16
	}
	n16, err := syscall.UTF16FromString(name)
	if err != nil {
		return err
	}
	if replace {
		info.ReplaceIfExists = 1
	}
	info.RootDirectory = dir
	copy(info.FileName[:], n16)
	info.FileNameLength = uint32((len(n16) - 1) * 2)
	var iosb struct{ Status, Information uintptr }
	status, _, _ := procNtSetInformationFile.Call(uintptr(h), uintptr(unsafe.Pointer(&iosb)),
		uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info), fileRenameInformation)
	if status == 0 {
		return nil
	}
	code, _, _ := procRtlNtStatusToDosError.Call(status)
	return syscall.Errno(code)
}

func setDisposition(h syscall.Handle) error {
	info := struct{ DeleteFile byte }{1}
	r, _, e := procSetFileInformation.Call(uintptr(h), fileDispositionInfo, uintptr(unsafe.Pointer(&info)),
		unsafe.Sizeof(info))
	if r == 0 {
		return e
	}
	return nil
}

func writeAll(h syscall.Handle, data []byte) error {
	for len(data) > 0 {
		var n uint32
		if err := syscall.WriteFile(h, data, &n, nil); err != nil {
			return err
		}
		data = data[n:]
	}
	return nil
}

func isTransient(err error) bool {
	var code syscall.Errno
	return errors.As(err, &code) && (code == errAccessDenied || code == errSharingViolation || code == errLockViolation)
}

// CreateStream publishes a new review copy written by write. It is not limited to
// MaxBytes and never overwrites. A failure leaves no file behind.
func (s *Store) CreateStream(name string, write func(io.Writer) error) error {
	if err := s.begin(); err != nil {
		return err
	}
	defer s.end()
	if _, _, err := locate(name, opStream); err != nil {
		return err
	}
	return s.publishWith(name, opStream, false, write)
}

// OpenRecord opens a review copy for reading after the handle checks. The caller closes
// the file. It is not limited to MaxBytes.
func (s *Store) OpenRecord(name string) (*os.File, error) {
	if err := s.begin(); err != nil {
		return nil, err
	}
	defer s.end()
	path, err := s.recordPath(name, opOpen, false)
	if err != nil {
		return nil, err
	}
	h, err := s.openFileChecked(path, syscall.GENERIC_READ, shareRWD, syscall.OPEN_EXISTING)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}

// List returns the names of the records in a folder that locate accepts for reading:
// folder ".editing" lists recovery records, folder "reviews" lists review copies and
// notes. A missing folder lists nothing. Names are only candidates: every read checks
// the record again.
func (s *Store) List(folder string) ([]string, error) {
	if err := s.begin(); err != nil {
		return nil, err
	}
	defer s.end()
	if folder != ".editing" && folder != "reviews" && folder != "feedback" {
		return nil, fmt.Errorf("%w: folder %q", ErrName, folder)
	}
	if _, err := s.subDir(folder, false); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	s.mu.Lock()
	root := s.caseRoot
	s.mu.Unlock()
	dir, err := root.Open(folder)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		name := entry.Name()
		if folder == "feedback" {
			if feedbackName.MatchString("feedback/" + name) {
				names = append(names, "feedback/"+name)
			}
			continue
		}
		if folder == "reviews" {
			name = "reviews/" + name
		}
		if recoveryName.MatchString(name) || reviewCopyName.MatchString(name) || reviewNoteName.MatchString(name) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names, nil
}

// OpenSource opens a case file chosen for a review copy. rel is relative to the case
// folder (either slash). Like CaseEditing.review_source it refuses absolute or drive
// paths, "..", parts that start with "." or contain ":", and the feedback and reviews
// folders. The file must be a regular file with one link, and the handle's final path
// must be exactly the requested path, so no part may be a link or a short name. The file
// is opened without write or delete sharing: nobody can change it while it stays open,
// and a file that a writer holds open is refused (retry after the writer pauses).
// It returns the normalized name (forward slashes) and the open file.
func (s *Store) OpenSource(rel string) (string, *os.File, error) {
	if err := s.begin(); err != nil {
		return "", nil, err
	}
	defer s.end()
	parts, err := sourceParts(rel)
	if err != nil {
		return "", nil, err
	}
	s.mu.Lock()
	closed, casePath := s.closed, s.casePath
	s.mu.Unlock()
	if closed {
		return "", nil, os.ErrClosed
	}
	path := casePath + `\` + strings.Join(parts, `\`)
	h, err := s.openFileChecked(path, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, syscall.OPEN_EXISTING)
	if err != nil {
		return "", nil, err
	}
	return strings.Join(parts, "/"), os.NewFile(uintptr(h), path), nil
}

// sourceParts mirrors PureWindowsPath(rel).parts with the checks of review_source.
func sourceParts(rel string) ([]string, error) {
	bad := fmt.Errorf("%w: review source %q", ErrName, rel)
	if rel == "" || strings.ContainsRune(rel, 0) || strings.HasPrefix(rel, `\`) || strings.HasPrefix(rel, "/") ||
		(len(rel) >= 2 && rel[1] == ':') {
		return nil, bad
	}
	var parts []string
	for _, part := range strings.FieldsFunc(rel, func(r rune) bool { return r == '/' || r == '\\' }) {
		if part == "." {
			continue
		}
		if part == ".." || strings.HasPrefix(part, ".") || strings.Contains(part, ":") {
			return nil, bad
		}
		parts = append(parts, part)
	}
	if len(parts) == 0 {
		return nil, bad
	}
	if first := strings.ToLower(parts[0]); first == "feedback" || first == "reviews" {
		return nil, bad
	}
	return parts, nil
}
