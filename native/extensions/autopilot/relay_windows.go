package autopilot

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

// ExecuteRelay owns the queue reservation and writes the immutable receipt.
// The host reserves the case relay. The transport checks allowed on every delivery.
func (h QueueHost) ExecuteRelay(ctx context.Context, selected Position, permit func(Invocation) bool, deliver func(context.Context, *os.Root, Invocation, func() bool) error) (Position, error) {
	if selected.Pending != "" || selected.Digest == "" || selected.Next < 0 || h.Run != nil || h.Cases == nil || !caseID.MatchString(h.Case) || permit == nil || deliver == nil {
		return Position{}, ErrBlocked
	}
	dir, err := h.Cases.OpenRoot(h.Case + "/relay")
	if err != nil {
		return Position{}, ErrBlocked
	}
	defer dir.Close()
	if present(dir, "RUNNING") || present(dir, "STOP") || present(dir, "PENDING") {
		return Position{}, ErrBlocked
	}
	h.Run = func(ctx context.Context, job Invocation) (receipt string, failure error) {
		if ctx.Err() != nil || !permit(job) || !job.permit() || present(dir, "STOP") || present(dir, "PENDING") {
			return "", ErrBlocked
		}
		lock, err := json.Marshal(map[string]any{"run": job.Run, "pid": os.Getpid(), "at": h.Now().Format("2006-01-02T15:04:05")})
		if err != nil {
			return "", ErrBlocked
		}
		orig, err := exclusiveRecord(dir, "RUNNING", lock)
		if err != nil {
			return "", ErrBlocked
		}
		owned := func() bool {
			st, e := dir.Lstat("RUNNING")
			if e != nil || !st.Mode().IsRegular() || !os.SameFile(orig, st) || st.Size() != int64(len(lock)) {
				return false
			}
			raw, e := read(dir, "RUNNING", "")
			return e == nil && bytes.Equal(raw, lock)
		}
		defer func() {
			if !releaseRelay(dir, orig, lock) {
				receipt, failure = "", ErrBlocked
			}
		}()
		// Keep observers read-only across both turns and receipt persistence.
		pin := checkedRelayHandle(dir, orig, lock, syscall.GENERIC_READ, syscall.FILE_SHARE_READ)
		if pin == nil {
			return "", ErrBlocked
		}
		defer func() {
			if pin.Close() != nil {
				receipt, failure = "", ErrBlocked
			}
		}()
		allowed := func() bool {
			return ctx.Err() == nil && permit(job) && job.permit() && owned() && !present(dir, "STOP") && ctx.Err() == nil
		}
		if !allowed() || present(dir, "PENDING") {
			return "", ErrBlocked
		}

		if err := deliver(ctx, dir, job, allowed); err != nil || !allowed() || present(dir, "PENDING") {
			return "", ErrBlocked
		}
		var nonce [16]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			return "", ErrBlocked
		}
		receipt = hex.EncodeToString(nonce[:])
		row, err := json.Marshal(map[string]string{"kind": "done", "outcome": "done", "run_id": receipt})
		if err != nil {
			return "", ErrBlocked
		}
		if _, err = exclusiveRecord(h.Root, "results/"+job.Run+".json", row); err != nil {
			return "", ErrBlocked
		}
		return receipt, nil
	}
	return h.execute(ctx, &selected)
}

var setRelayFileInfo = syscall.NewLazyDLL("kernel32.dll").NewProc("SetFileInformationByHandle")

// Verify and mark the same exclusive handle for deletion. A replacement
// must never be removed by a later path-based unlink.
func releaseRelay(dir *os.Root, original os.FileInfo, lock []byte) (ok bool) {
	return releaseOwnedRecord(dir, "RUNNING", original, lock)
}

func releaseOwnedRecord(dir *os.Root, name string, original os.FileInfo, lock []byte) (ok bool) {
	const deleteAccess = 0x10000
	f := checkedRecordHandle(dir, name, original, lock, syscall.GENERIC_READ|deleteAccess, 0)
	if f == nil {
		return false
	}
	defer func() {
		if f.Close() != nil {
			ok = false
		}
	}()
	const fileDispositionInfo = 4
	remove := uint32(1)
	r, _, _ := setRelayFileInfo.Call(f.Fd(), fileDispositionInfo, uintptr(unsafe.Pointer(&remove)), unsafe.Sizeof(remove))
	return r != 0
}

func openOwnedRelay(dir *os.Root, original os.FileInfo, lock []byte) *os.File {
	const deleteAccess = 0x10000
	return checkedRelayHandle(dir, original, lock, syscall.GENERIC_READ|deleteAccess, 0)
}

func checkedRelayHandle(dir *os.Root, original os.FileInfo, lock []byte, access, share uint32) *os.File {
	return checkedRecordHandle(dir, "RUNNING", original, lock, access, share)
}

func checkedRecordHandle(dir *os.Root, record string, original os.FileInfo, lock []byte, access, share uint32) *os.File {
	if record != "RUNNING" && record != "LOCK" {
		return nil
	}
	path := filepath.Join(dir.Name(), record)
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil
	}
	h, err := syscall.CreateFile(name, access, share, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil
	}
	f := os.NewFile(uintptr(h), path)
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || !os.SameFile(st, original) || !singleLink(f) || st.Size() != int64(len(lock)) {
		f.Close()
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(f, int64(len(lock))+1))
	if err != nil || !bytes.Equal(raw, lock) {
		f.Close()
		return nil
	}
	return f
}
