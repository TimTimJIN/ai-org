package desktop

import (
	"ai-org/native/internal/catalog"

	"fmt"
	"os"
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// Query only handles created by this test. No desktop enumeration, user data,
// screen reader activation or changes to the user's display settings.
func TestNativeEditNames(t *testing.T) {
	if runtime.GOARCH != "amd64" || os.Getenv("AI_ORG_TEST_UIA") != "1" {
		t.Skip("opt-in Windows UI Automation check")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	old := call("SetThreadDpiAwarenessContext", ^uintptr(1))
	if old == 0 {
		t.Fatal("system DPI context")
	}
	defer call("SetThreadDpiAwarenessContext", old)
	v := view{catalog: catalog.Catalog{Cases: t.TempDir()}}
	defer v.close()
	if err := v.open(); err != nil {
		t.Fatal(err)
	}
	dpi := call("GetDpiForWindow", v.window)
	if dpi == 0 || dpi != v.dpi {
		t.Fatal("window DPI", dpi, v.dpi)
	}
	t.Log("system DPI", dpi)
	call("KillTimer", v.window, boardTimer)
	// Keep the test window hidden and use the real system scale.
	if call("SetWindowPos", v.window, 0, 0, 0, v.px(560), v.px(360), 0x16) == 0 {
		t.Fatal("window size")
	}
	var bounds [4]int32
	if call("GetClientRect", v.window, uintptr(unsafe.Pointer(&bounds))) == 0 {
		t.Fatal("client bounds")
	}
	for _, hw := range []uintptr{v.detail, v.recovery.identity, v.comment.field, v.writeLabel, v.ownerLabel, v.refresh, v.pause.button, v.list, v.notice} {
		var r [4]int32
		if call("GetWindowRect", hw, uintptr(unsafe.Pointer(&r))) == 0 {
			t.Fatal("control bounds")
		}
		call("MapWindowPoints", 0, v.window, uintptr(unsafe.Pointer(&r)), 2)
		if r[0] < 0 || r[1] < 0 || r[2] > bounds[2] || r[3] > bounds[3] || r[2] <= r[0] || r[3] <= r[1] {
			t.Fatal("control outside client area", r, bounds)
		}
	}
	setText(v.detail, "synthetic detail")
	setText(v.recovery.identity, "synthetic owner")
	setText(v.comment.field, "synthetic input")
	for _, label := range []string{"コメント", "停止を確認した根拠", "再開方針"} {
		v.writeName(label)
		probeNames(t, &v, label)
	}
}

// Windows x64 ABI. Use the system UI Automation client in an MTA separate
// from the STA window thread. Query only controls owned by this test.
type uiProxy struct{ table *[11]uintptr }

func (p *uiProxy) release() { syscall.SyscallN(p.table[2], uintptr(unsafe.Pointer(p))) }

type uiVariant struct {
	kind     uint16
	reserved [3]uint16
	value    uintptr
	extra    uintptr
}

func (p *uiProxy) property(id uintptr) (string, error) {
	var result uiVariant
	hr, _, _ := syscall.SyscallN(p.table[10], uintptr(unsafe.Pointer(p)), id, uintptr(unsafe.Pointer(&result)))
	if int32(hr) < 0 {
		return "", fmt.Errorf("property %d: %x", id, hr)
	}
	defer syscall.NewLazyDLL("oleaut32.dll").NewProc("VariantClear").Call(uintptr(unsafe.Pointer(&result)))
	switch result.kind {
	case 3:
		return fmt.Sprint(int32(result.value)), nil
	case 8:
		if result.value == 0 {
			return "", nil
		}
		n, _, _ := syscall.NewLazyDLL("oleaut32.dll").NewProc("SysStringLen").Call(result.value)
		if n > 512 {
			return "", fmt.Errorf("unexpected label length")
		}
		return syscall.UTF16ToString(unsafe.Slice(*(**uint16)(unsafe.Pointer(&result.value)), n)), nil
	}
	return "", fmt.Errorf("unexpected property %d type %d", id, result.kind)
}
func (p *uiProxy) verify(h uintptr, want string) error {
	var el *uiProxy
	hr, _, _ := syscall.SyscallN(p.table[6], uintptr(unsafe.Pointer(p)), h, uintptr(unsafe.Pointer(&el)))
	if int32(hr) < 0 || el == nil {
		return fmt.Errorf("ElementFromHandle %x", hr)
	}
	defer el.release()
	role, e := el.property(30003)
	if e != nil {
		return e
	}
	label, e := el.property(30005)
	if e != nil {
		return e
	}
	if role != "50004" || label != want {
		return fmt.Errorf("expected %s: got %s %q", want, role, label)
	}
	return nil
}

func queryEdits(handles []uintptr, labels []string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := ole.NewProc("CoInitializeEx").Call(0, 0)
	if int32(hr) < 0 {
		return fmt.Errorf("CoInitializeEx %x", hr)
	}
	defer ole.NewProc("CoUninitialize").Call()
	cls := syscall.GUID{Data1: 0xff48dba4, Data2: 0x60ef, Data3: 0x4201, Data4: [8]byte{0xaa, 0x87, 0x54, 0x10, 0x3e, 0xef, 0x59, 0x4e}}
	iid := syscall.GUID{Data1: 0x30cbe57d, Data2: 0xd9d0, Data3: 0x452a, Data4: [8]byte{0xab, 0x13, 0x7a, 0xc5, 0xac, 0x48, 0x25, 0xee}}
	var client *uiProxy
	hr, _, _ = ole.NewProc("CoCreateInstance").Call(uintptr(unsafe.Pointer(&cls)), 0, 1, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&client)))
	if int32(hr) < 0 || client == nil {
		return fmt.Errorf("UIA client %x", hr)
	}
	defer client.release()
	if err := client.verify(handles[2], "synthetic input"); err == nil {
		return fmt.Errorf("edit contents mistaken for accessible label")
	}
	for i, h := range handles {
		if err := client.verify(h, labels[i]); err != nil {
			return err
		}
	}
	return nil
}
func probeNames(t *testing.T, v *view, label string) {
	t.Helper()
	handles := []uintptr{v.detail, v.recovery.identity, v.comment.field}
	labels := []string{"案件の詳細", "解除対象の編集権", label}
	done := make(chan error, 1)
	go func() { done <- queryEdits(handles, labels) }()
	var msg message
	deadline := time.After(15 * time.Second)
	for {
		select {
		case <-deadline:
			t.Fatal("UIA timeout")
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
			return
		default:
			if call("PeekMessageW", uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 1) != 0 {
				v.dispatch(&msg)
			} else {
				time.Sleep(time.Millisecond)
			}
		}
	}
}
