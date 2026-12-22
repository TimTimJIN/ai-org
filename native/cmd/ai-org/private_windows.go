package main

import (
	"os"
	"syscall"
	"unsafe"
)

var convertSD = syscall.NewLazyDLL("advapi32.dll").NewProc("ConvertStringSecurityDescriptorToSecurityDescriptorW")

// Supply a protected DACL at CREATE_NEW, before any secret bytes exist.
func createPrivate(path string) (*os.File, error) {
	token, e := syscall.OpenCurrentProcessToken()
	if e != nil {
		return nil, e
	}
	defer token.Close()
	user, e := token.GetTokenUser()
	if e != nil {
		return nil, e
	}
	sid, e := user.User.Sid.String()
	if e != nil {
		return nil, e
	}
	spec, e := syscall.UTF16PtrFromString("D:P(A;;FA;;;SY)(A;;FA;;;" + sid + ")")
	if e != nil {
		return nil, e
	}
	var sa syscall.SecurityAttributes
	sa.Length = uint32(unsafe.Sizeof(sa))
	ok, _, fail := convertSD.Call(uintptr(unsafe.Pointer(spec)), 1, uintptr(unsafe.Pointer(&sa.SecurityDescriptor)), 0)
	if ok == 0 {
		return nil, fail
	}
	defer syscall.LocalFree(syscall.Handle(sa.SecurityDescriptor))
	name, e := syscall.UTF16PtrFromString(path)
	if e != nil {
		return nil, e
	}
	h, e := syscall.CreateFile(name, syscall.GENERIC_WRITE, 0, &sa, syscall.CREATE_NEW, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if e != nil {
		return nil, &os.PathError{Op: "create", Path: path, Err: e}
	}
	return os.NewFile(uintptr(h), path), nil
}
