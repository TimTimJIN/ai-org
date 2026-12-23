package desktop

import (
	"runtime"
	"syscall"
	"unsafe"
)

// MSAA dynamic annotation keeps the accessible name separate from edit text.
// The SDK passes MSAAPROPID by value (indirect on Windows x64).
var ole = syscall.NewLazyDLL("ole32.dll")

type propService struct{ methods *[10]uintptr }
type accessibility struct {
	service     *propService
	initialized bool
}

var nameProperty = syscall.GUID{Data1: 0x608D3DF8, Data2: 0x8128, Data3: 0x4aa7, Data4: [8]byte{0xA4, 0x28, 0xF5, 0x5E, 0x49, 0x26, 0x72, 0x91}}

func (a *accessibility) start() {
	if runtime.GOARCH != "amd64" {
		return
	}
	hr, _, _ := ole.NewProc("CoInitializeEx").Call(0, 2)
	if int32(hr) < 0 {
		return
	}
	a.initialized = true
	cls := syscall.GUID{Data1: 0xb5f8350b, Data2: 0x0548, Data3: 0x48b1, Data4: [8]byte{0xa6, 0xee, 0x88, 0xbd, 0x00, 0xb4, 0xa5, 0xe7}}
	iid := syscall.GUID{Data1: 0x6e26e776, Data2: 0x04f0, Data3: 0x495d, Data4: [8]byte{0x80, 0xe4, 0x33, 0x30, 0x35, 0x2e, 0x31, 0x69}}
	ole.NewProc("CoCreateInstance").Call(uintptr(unsafe.Pointer(&cls)), 0, 1, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&a.service)))
}
func (a *accessibility) name(hwnd uintptr, text string) {
	if a.service == nil {
		return
	}
	p := wide(text)
	syscall.SyscallN(a.service.methods[7], uintptr(unsafe.Pointer(a.service)), hwnd, 0xfffffffc, 0, uintptr(unsafe.Pointer(&nameProperty)), uintptr(unsafe.Pointer(p)))
	runtime.KeepAlive(p)
}
func (a *accessibility) close() {
	if a.service != nil {
		syscall.SyscallN(a.service.methods[2], uintptr(unsafe.Pointer(a.service)))
		a.service = nil
	}
	if a.initialized {
		ole.NewProc("CoUninitialize").Call()
		a.initialized = false
	}
}
func (v *view) writeName(s string) {
	setText(v.writeLabel, s)
	v.access.name(v.comment.field, s)
}
