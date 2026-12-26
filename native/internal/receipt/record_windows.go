// Package receipt verifies Windows coordination files before closing a reservation.
package receipt

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

var setRelayFileInfo = syscall.NewLazyDLL("kernel32.dll").NewProc("SetFileInformationByHandle")

// known lists the only names this package ever closes.
func known(record string) bool {
	switch record {
	case "RUNNING", "PENDING", "LOCK", "LOCK-2", "LOCK-3":
		return true
	}
	return false
}

// Verify and mark the same exclusive handle for deletion. A replacement
// must never be removed by a later path-based unlink.
func Release(dir *os.Root, name string, original os.FileInfo, lock []byte) (ok bool) {
	f := Exclusive(dir, name, original, lock)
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

// Exclusive verifies the record and keeps competing readers, writers and renames out.
func Exclusive(dir *os.Root, name string, original os.FileInfo, lock []byte) *os.File {
	const deleteAccess = 0x10000
	return checkedRecordHandle(dir, name, original, lock, syscall.GENERIC_READ|deleteAccess, 0)
}

// Pin admits readers but prevents writes or replacement until the caller closes the file.
func Pin(dir *os.Root, name string, original os.FileInfo, lock []byte) *os.File {
	return checkedRecordHandle(dir, name, original, lock, syscall.GENERIC_READ, syscall.FILE_SHARE_READ)
}
func checkedRecordHandle(dir *os.Root, record string, original os.FileInfo, lock []byte, access, share uint32) *os.File {
	if dir == nil || original == nil || !known(record) {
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

func singleLink(f *os.File) bool {
	var info syscall.ByHandleFileInformation
	return syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &info) == nil && info.NumberOfLinks == 1
}
