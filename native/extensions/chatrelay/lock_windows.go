package chatrelay

import (
	"errors"
	"os"
	"strconv"
	"syscall"
	"unsafe"
)

var (
	kernel         = syscall.NewLazyDLL("kernel32.dll")
	setInformation = kernel.NewProc("SetFileInformationByHandle")
	errRunning     = errors.New("ほかの中継が実行中です。終わってから開始してください。")
	errLock        = errors.New("開始できません。保存先の権限を確認してください。")
)

const (
	accessDelete  = 0x10000
	deleteOnClose = 0x04000000
	openReparse   = 0x00200000
)

// lock is a file that Windows removes when its owner ends, also after a crash.
type lock struct{ file *os.File }

func (l *lock) release() { l.file.Close() }

func open(path string, access, share, create, flags uint32) (*os.File, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(p, access, share, nil, create, syscall.FILE_ATTRIBUTE_NORMAL|flags, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}

func takeLock(path string) (*lock, error) {
	for try := 0; ; try++ {
		f, err := open(path, syscall.GENERIC_WRITE|accessDelete, syscall.FILE_SHARE_READ, syscall.CREATE_NEW, deleteOnClose)
		if err == nil {
			if _, err = f.WriteString(strconv.Itoa(os.Getpid())); err != nil {
				f.Close()
				return nil, errLock
			}
			return &lock{f}, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, errLock
		}
		if try > 0 || !clearDead(path) {
			return nil, errRunning
		}
	}
}

// clearDead removes a lock that the Python window left when it was killed. The
// file is judged and removed through one exclusive handle, so a lock that
// another window has just taken is never removed.
func clearDead(path string) bool {
	f, err := open(path, syscall.GENERIC_READ|accessDelete, 0, syscall.OPEN_EXISTING, openReparse)
	if err != nil {
		return errors.Is(err, os.ErrNotExist)
	}
	defer f.Close()
	var b [16]byte
	n, readErr := f.Read(b[:])
	pid, err := strconv.ParseUint(string(b[:n]), 10, 32)
	if readErr != nil || n > 10 || err != nil || pid == 0 || running(uint32(pid)) {
		return false
	}
	return dispose(f)
}

func dispose(f *os.File) bool {
	remove := byte(1)
	ok, _, _ := setInformation.Call(f.Fd(), 4, uintptr(unsafe.Pointer(&remove)), 1) // FileDispositionInfo
	return ok != 0
}

// running treats every doubt as a live process.
func running(pid uint32) bool {
	h, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, pid)
	if err != nil {
		return err != syscall.Errno(87) // ERROR_INVALID_PARAMETER: no such process.
	}
	defer syscall.CloseHandle(h)
	state, err := syscall.WaitForSingleObject(h, 0)
	return err != nil || state != syscall.WAIT_OBJECT_0
}
