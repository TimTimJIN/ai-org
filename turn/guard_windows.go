package turn

import (
	"os"
	"syscall"
)

var lockFile = syscall.NewLazyDLL("kernel32.dll").NewProc("LockFile")

// guard takes the first byte of the file without waiting. The Python version
// locks the same byte with msvcrt. Windows frees it when the process ends.
func guard(path string) (*os.File, error) {
	h, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if ok, _, err := lockFile.Call(h.Fd(), 0, 0, 1, 0); ok == 0 {
		h.Close()
		return nil, err.(syscall.Errno)
	}
	return h, nil
}
