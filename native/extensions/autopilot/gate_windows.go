package autopilot

import (
	"os"
	"syscall"
	"time"
	"unsafe"
)

var (
	lockFileEx   = syscall.NewLazyDLL("kernel32.dll").NewProc("LockFileEx")
	unlockFileEx = syscall.NewLazyDLL("kernel32.dll").NewProc("UnlockFileEx")
)

// gateWait is far longer than any journal write takes.
var gateWait = 30 * time.Second

func lockGate(f *os.File) (func(), error) {
	const immediately, exclusive = 1, 2
	var at syscall.Overlapped
	for end := time.Now().Add(gateWait); ; time.Sleep(20 * time.Millisecond) {
		if ok, _, _ := lockFileEx.Call(f.Fd(), exclusive|immediately, 0, 1, 0, uintptr(unsafe.Pointer(&at))); ok != 0 {
			return func() { unlockFileEx.Call(f.Fd(), 0, 1, 0, uintptr(unsafe.Pointer(&at))) }, nil
		}
		if time.Now().After(end) {
			return nil, ErrBlocked
		}
	}
}
