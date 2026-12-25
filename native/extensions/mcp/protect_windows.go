package mcp

import (
	"runtime"
	"syscall"
	"unsafe"
)

var (
	protectData   = syscall.NewLazyDLL("crypt32.dll").NewProc("CryptProtectData")
	unprotectData = syscall.NewLazyDLL("crypt32.dll").NewProc("CryptUnprotectData")
)

type dataBlob struct {
	size uint32
	data *byte
}

// protect encrypts for the current Windows user, as the Python server does.
func protect(data []byte) ([]byte, error) { return blob(protectData, data) }

func unprotect(data []byte) ([]byte, error) { return blob(unprotectData, data) }

func blob(proc *syscall.LazyProc, data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, ErrArguments
	}
	const neverAsk = 1
	in, out := dataBlob{uint32(len(data)), &data[0]}, dataBlob{}
	ok, _, err := proc.Call(uintptr(unsafe.Pointer(&in)), 0, 0, 0, 0, neverAsk, uintptr(unsafe.Pointer(&out)))
	runtime.KeepAlive(data)
	if ok == 0 {
		return nil, err
	}
	defer syscall.LocalFree(syscall.Handle(unsafe.Pointer(out.data)))
	return append([]byte(nil), unsafe.Slice(out.data, out.size)...), nil
}
