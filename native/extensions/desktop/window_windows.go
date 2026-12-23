// Package desktop renders a local read-only case list using native Windows controls.
package desktop

import (
	"ai-org/native/internal/catalog"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

var user = syscall.NewLazyDLL("user32.dll")
var gdi = syscall.NewLazyDLL("gdi32.dll")
var kernel = syscall.NewLazyDLL("kernel32.dll")

//go:uintptrescapes
func call(p string, args ...uintptr) uintptr { r, _, _ := user.NewProc(p).Call(args...); return r }

//go:uintptrescapes
func send(h, msg, w, l uintptr) uintptr { return call("SendMessageW", h, msg, w, l) }
func wide(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(strings.ReplaceAll(s, "\x00", "�"))
	return p
}
func setText(h uintptr, s string) {
	p := wide(s)
	call("SetWindowTextW", h, uintptr(unsafe.Pointer(p)))
	runtime.KeepAlive(p)
}

type windowClass struct {
	Style                         uint32
	Proc                          uintptr
	ClassExtra, WindowExtra       int32
	Instance, Icon, Cursor, Brush uintptr
	Menu, Name                    *uint16
}
type message struct {
	Window  uintptr
	ID      uint32
	W, L    uintptr
	Time    uint32
	X, Y    int32
	Private uint32
}
type view struct {
	catalog                                                   catalog.Catalog
	instance, window, title, refresh, list, notice, font, dpi uintptr
	data                                                      []catalog.BoardRow
}

func (v *view) px(n uintptr) uintptr { return (n*v.dpi + 48) / 96 }
func (v *view) create(class, text string, style, parent, id uintptr) uintptr {
	c, p := wide(class), wide(text)
	var x, y, w, h uintptr
	if parent == 0 {
		x = 0x80000000
		y = x
		w = v.px(920)
		h = v.px(620)
	}
	handle := call("CreateWindowExW", 0, uintptr(unsafe.Pointer(c)), uintptr(unsafe.Pointer(p)), style, x, y, w, h, parent, id, v.instance, 0)
	runtime.KeepAlive(c)
	runtime.KeepAlive(p)
	if parent != 0 {
		send(handle, 0x30, v.font, 1)
	}
	return handle
}
func (v *view) layout() {
	if v.list == 0 {
		return
	}
	var r [4]int32
	call("GetClientRect", v.window, uintptr(unsafe.Pointer(&r)))
	w, h := uintptr(max(r[2], int32(v.px(360)))), uintptr(max(r[3], int32(v.px(200))))
	m := v.px(16)
	call("MoveWindow", v.title, m, m, w-v.px(180), v.px(32), 1)
	call("MoveWindow", v.refresh, w-v.px(148), v.px(10), v.px(132), v.px(36), 1)
	call("MoveWindow", v.list, m, v.px(56), w-2*m, h-v.px(116), 1)
	call("MoveWindow", v.notice, m, h-v.px(50), w-2*m, v.px(48), 1)
}
func (v *view) proc(hwnd, msg, w, l uintptr) uintptr {
	switch msg {
	case 0x24: // WM_GETMINMAXINFO: set only ptMinTrackSize (fourth POINT).
		if l != 0 {
			size := [2]int32{int32(v.px(560)), int32(v.px(360))}
			kernel.NewProc("RtlMoveMemory").Call(l+24, uintptr(unsafe.Pointer(&size)), unsafe.Sizeof(size))
		}
		return 0
	case 5:
		v.layout()
	case 0x111:
		if w == 100 {
			v.reload()
			return 0
		}
		if w == 2 {
			call("DestroyWindow", hwnd)
			return 0
		}
	case 2:
		call("PostQuitMessage", 0)
		return 0
	}
	return call("DefWindowProcW", hwnd, msg, w, l)
}
func (v *view) makeFont() {
	face := wide("Yu Gothic UI")
	v.font, _, _ = gdi.NewProc("CreateFontW").Call(0-v.px(17), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 0, 0, uintptr(unsafe.Pointer(face)))
	runtime.KeepAlive(face)
}
func (v *view) open() error {
	v.instance, _, _ = kernel.NewProc("GetModuleHandleW").Call(0)
	v.dpi = 96
	if user.NewProc("GetDpiForSystem").Find() == nil {
		v.dpi = call("GetDpiForSystem")
	}
	const name = "AiOrgBoardWindow"
	wc := windowClass{Proc: syscall.NewCallback(v.proc), Instance: v.instance, Cursor: call("LoadCursorW", 0, 32512), Brush: 16, Name: wide(name)}
	if call("RegisterClassW", uintptr(unsafe.Pointer(&wc))) == 0 {
		return errors.New("画面を準備できません。アプリを再起動してください。")
	}
	runtime.KeepAlive(wc)
	v.window = v.create(name, "ai-org　案件一覧（閲覧専用）", 0xcf0000, 0, 0)
	if v.window == 0 {
		return errors.New("画面を開けません。Windowsの表示設定を確認してください。")
	}
	v.makeFont()
	v.title = v.create("STATIC", "案件一覧　／　優先度順", 0x50000080, v.window, 101)
	v.refresh = v.create("BUTTON", "更新 (&R)", 0x50010001, v.window, 100)
	v.list = v.create("LISTBOX", "案件とタスク", 0x50b10000, v.window, 102)
	v.notice = v.create("STATIC", "", 0x50000080, v.window, 103)
	if v.title == 0 || v.refresh == 0 || v.list == 0 || v.notice == 0 {
		return errors.New("一覧を準備できません。アプリを再起動してください。")
	}
	v.layout()
	v.reload()
	return nil
}
func (v *view) close() {
	if v.window != 0 && call("IsWindow", v.window) != 0 {
		call("DestroyWindow", v.window)
	}
	if v.font != 0 {
		gdi.NewProc("DeleteObject").Call(v.font)
	}
	name := wide("AiOrgBoardWindow")
	call("UnregisterClassW", uintptr(unsafe.Pointer(name)), v.instance)
	runtime.KeepAlive(name)
}

func line(r catalog.BoardRow) string {
	prefix := "　　　　"
	if r.Parent == "" {
		prefix = "■ "
	} else if strings.HasPrefix(r.Parent, "project:") {
		prefix = "　◆ "
	}
	return prefix + "［" + r.Label + "］ " + strings.Join(strings.Fields(r.Title), " ")
}
func (v *view) reload() {
	rows, warnings, err := v.catalog.Board()
	if err != nil {
		setText(v.notice, "更新できません。保存先を確認して再度更新してください。")
		return
	}
	selected, top := send(v.list, 0x188, 0, 0), send(v.list, 0x18e, 0, 0)
	send(v.list, 0xb, 0, 0)
	send(v.list, 0x184, 0, 0)
	var width uintptr
	for i, r := range rows {
		text := line(r)
		p := wide(text)
		send(v.list, 0x180, 0, uintptr(unsafe.Pointer(p)))
		runtime.KeepAlive(p)
		width = max(width, v.px(uintptr(len([]rune(text))+2)*18))
		if selected < uintptr(len(v.data)) && v.data[selected].Key == r.Key {
			send(v.list, 0x186, uintptr(i), 0)
		}
	}
	v.data = rows
	send(v.list, 0x194, width, 0)
	send(v.list, 0x197, top, 0)
	send(v.list, 0xb, 1, 0)
	call("InvalidateRect", v.list, 0, 1)
	status := "更新しました。上下キーで移動　Enter で更新　Esc で閉じる"
	if len(rows) == 0 {
		status = "表示できる案件がありません。"
	}
	if len(warnings) > 0 {
		status = fmt.Sprintf("%d 件を読み込めません。案件の記録を確認して更新してください。", len(warnings))
	}
	setText(v.notice, status)
}
func Run(c catalog.Catalog) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	call("SetProcessDPIAware")
	v := &view{catalog: c}
	defer v.close()
	if err := v.open(); err != nil {
		return err
	}
	call("ShowWindow", v.window, 5)
	call("SetFocus", v.list)
	var m message
	for {
		n := int32(call("GetMessageW", uintptr(unsafe.Pointer(&m)), 0, 0, 0))
		if n == 0 {
			return nil
		}
		if n < 0 {
			return errors.New("画面の応答を取得できません。アプリを再起動してください。")
		}
		v.dispatch(&m)
	}
}
func (v *view) dispatch(m *message) {
	if m.ID == 0x100 {
		switch m.W {
		case 13:
			v.reload()
			return
		case 27:
			call("DestroyWindow", v.window)
			return
		}
	}
	if call("IsDialogMessageW", v.window, uintptr(unsafe.Pointer(m))) == 0 {
		call("TranslateMessage", uintptr(unsafe.Pointer(m)))
		call("DispatchMessageW", uintptr(unsafe.Pointer(m)))
	}
	runtime.KeepAlive(m)
}
