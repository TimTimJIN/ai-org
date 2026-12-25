package main

import (
	"errors"
	"strings"
	"syscall"
	"unsafe"
)

var finalPath = syscall.NewLazyDLL("kernel32.dll").NewProc("GetFinalPathNameByHandleW")

// inPlace refuses a file or folder that is really somewhere else. An app installed as
// a package gets a private copy of what it creates under AppData, which hooks,
// scheduled tasks and other programs do not see.
func inPlace(path string) error {
	name, e := syscall.UTF16PtrFromString(path)
	if e != nil {
		return e
	}
	h, e := syscall.CreateFile(name, 0, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if e != nil {
		return e
	}
	defer syscall.CloseHandle(h)
	buf := make([]uint16, 32768)
	n, _, e := finalPath.Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0)
	if n == 0 || n >= uintptr(len(buf)) {
		return e
	}
	if real := strings.TrimPrefix(syscall.UTF16ToString(buf), `\\?\`); !strings.EqualFold(real, path) {
		return errors.New("installation is really in " + real + "; run promote from an ordinary terminal")
	}
	return nil
}
