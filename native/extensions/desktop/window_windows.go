// Package desktop renders a local case list using native Windows controls.
package desktop

import (
	"ai-org/native/internal/catalog"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"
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
	createButton                                              uintptr
	created                                                   string
	catalog                                                   catalog.Catalog
	recovery                                                  recoveryForm
	pause                                                     pauseAction
	actions                                                   caseActions
	comment                                                   composer
	result                                                    string
	access                                                    accessibility
	detailLabel, writeLabel, ownerLabel                       uintptr
	detail                                                    uintptr
	details                                                   detailState
	overview                                                  overviewState
	instance, window, title, refresh, list, notice, font, dpi uintptr
	data                                                      []catalog.BoardRow
	pending                                                   <-chan boardResult
	again                                                     bool
	next                                                      time.Time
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
	w, h := uintptr(max(r[2], int32(v.px(500)))), uintptr(max(r[3], int32(v.px(200))))
	m := v.px(16)
	if w < v.px(675) {
		call("ShowWindow", v.title, 0)
	} else {
		call("ShowWindow", v.title, 5)
		call("MoveWindow", v.title, m, m, w-v.px(474), v.px(32), 1)
	}
	call("MoveWindow", v.createButton, w-v.px(452), v.px(10), v.px(128), v.px(36), 1)
	half := (w - 3*m) / 2
	call("MoveWindow", v.comment.button, w-v.px(314), v.px(10), v.px(158), v.px(36), 1)
	call("MoveWindow", v.comment.field, half+2*m, v.px(82), w-half-3*m, h-v.px(186), 1)
	call("MoveWindow", v.refresh, w-v.px(148), v.px(10), v.px(132), v.px(36), 1)

	call("MoveWindow", v.list, m, v.px(56), half, h-v.px(160), 1)
	call("MoveWindow", v.detail, half+2*m, v.px(82), w-half-3*m, h-v.px(186), 1)
	call("MoveWindow", v.writeLabel, half+2*m, v.px(54), w-half-3*m, v.px(26), 1)
	call("MoveWindow", v.detailLabel, half+2*m, v.px(54), w-half-3*m-v.px(150), v.px(26), 1)
	call("MoveWindow", v.actions.button, w-m-v.px(142), v.px(49), v.px(142), v.px(30), 1)
	v.recoveryLayout(w, h, m, half)
	call("MoveWindow", v.pause.button, m, h-v.px(98), v.px(142), v.px(36), 1)
	call("MoveWindow", v.pause.hint, m+v.px(154), h-v.px(92), w-2*m-v.px(278), v.px(40), 1)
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
	case 0x113: // WM_TIMER
		v.timer(w)
		return 0
	case 0x10:
		v.closeRequest()
		return 0
	case 5:
		v.layout()
	case 0x111:
		return v.command(hwnd, w, l)
	case 2:
		call("KillTimer", hwnd, boardTimer)
		call("PostQuitMessage", 0)
		return 0
	}
	return call("DefWindowProcW", hwnd, msg, w, l)
}
func (v *view) command(hwnd, w, l uintptr) uintptr {
	if v.pauseCommand(w) || v.commentCommand(w) {
		return 0
	}
	switch w {
	case newCaseButton:
		v.newCase()
	case actionButton:
		v.openActions()
	case 100:
		if v.writing() {
			v.back(true)
		} else {
			v.result = ""
			v.refreshBoard(true)
		}
	case 102 | (1 << 16):
		v.created = ""
		v.result = ""
		v.selectDetail()
	case 2:
		v.closeRequest()
	default:
		return call("DefWindowProcW", hwnd, 0x111, w, l)
	}
	return 0
}
func (v *view) makeFont() {
	face := wide("Yu Gothic UI")
	v.font, _, _ = gdi.NewProc("CreateFontW").Call(0-v.px(17), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 0, 0, uintptr(unsafe.Pointer(face)))
	runtime.KeepAlive(face)
}
func (v *view) ready() bool {
	for _, h := range []uintptr{v.createButton, v.title, v.refresh, v.list, v.notice, v.detail, v.comment.button, v.comment.field, v.pause.button, v.pause.hint, v.recovery.open, v.recovery.identity, v.recovery.confirm, v.actions.button, v.detailLabel, v.writeLabel, v.ownerLabel} {
		if h == 0 {
			return false
		}
	}
	return true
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
	v.window = v.create(name, "ai-org　案件一覧", 0xcf0000, 0, 0)
	if v.window == 0 {
		return errors.New("画面を開けません。Windowsの表示設定を確認してください。")
	}
	v.makeFont()
	v.title = v.create("STATIC", "案件一覧　／　優先度順", 0x50004080, v.window, 101)
	v.refresh = v.create("BUTTON", "更新 (&R)", 0x50010001, v.window, 100)
	v.list = v.create("LISTBOX", "案件とタスク", 0x50b10001, v.window, 102)
	v.detailLabel = v.create("STATIC", "案件の詳細", 0x50000000, v.window, 112)
	v.detail = v.create("EDIT", v.unselected(), 0x50a10844, v.window, 104)
	v.actions.button = v.create("BUTTON", "案件の操作 (&O)", 0x50010000, v.window, actionButton)
	v.comment.button = v.create("BUTTON", "コメントを書く (&C)", 0x50010000, v.window, 105)
	v.writeLabel = v.create("STATIC", "コメント", 0x40000000, v.window, 113)
	v.comment.field = v.create("EDIT", "", 0x40a11044, v.window, 106)
	v.pause.button = v.create("BUTTON", "停止を要求 (&P)", 0x50010000, v.window, 107)
	v.pause.hint = v.create("STATIC", "", 0x50000080, v.window, 108)
	v.recoveryControls()
	v.createButton = v.create("BUTTON", "新規作成 (&N)", 0x50010000, v.window, newCaseButton)
	v.notice = v.create("STATIC", "", 0x50000080, v.window, 103)
	if !v.ready() {
		return errors.New("一覧を準備できません。アプリを再起動してください。")
	}
	v.access.start()
	v.nameDetail()
	v.access.name(v.recovery.identity, "解除対象の編集権")
	v.layout()
	v.showPause()
	if call("SetTimer", v.window, boardTimer, pollMillis, 0) == 0 {
		return errors.New("自動更新を開始できません。アプリを再起動してください。")
	}
	v.refreshBoard(true)
	return nil
}
func (v *view) close() {
	defer v.access.close()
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
func (v *view) display(rows []catalog.BoardRow, warnings []string, err error) {
	if err != nil {
		setText(v.notice, "更新できません。保存先を確認して再度更新してください。")
		return
	}
	if v.created != "" || !slices.Equal(rows, v.data) {
		v.replaceRows(rows)
	}
	v.selectDetail()
	status := "更新しました。上下キーで移動　Enter で更新　Esc で閉じる"
	if len(rows) == 0 {
		status = "表示できる案件がありません。"
	}
	if len(warnings) > 0 {
		status = fmt.Sprintf("%d 件を読み込めません。案件の記録を確認して更新してください。", len(warnings))
	}
	if v.result != "" && len(warnings) == 0 {
		status = v.result
	}
	setText(v.notice, status)
}
func (v *view) textWidth(dc uintptr, p *uint16, s string) uintptr {
	var size [2]int32
	length, _, _ := kernel.NewProc("lstrlenW").Call(uintptr(unsafe.Pointer(p)))
	ok, _, _ := gdi.NewProc("GetTextExtentPoint32W").Call(dc, uintptr(unsafe.Pointer(p)), length, uintptr(unsafe.Pointer(&size)))
	if ok == 0 {
		return v.px(uintptr(len([]rune(s))+2) * 18)
	}
	return uintptr(size[0]) + v.px(8)
}
func (v *view) matches(i uintptr, key string) bool {
	return i < uintptr(len(v.data)) && v.data[i].Key == key
}
func (v *view) replaceRows(rows []catalog.BoardRow) {
	selected, top := send(v.list, 0x188, 0, 0), send(v.list, 0x18e, 0, 0)
	anchor := top
	target := -1
	if v.created != "" {
		target = slices.IndexFunc(rows, func(row catalog.BoardRow) bool { return row.Key == v.created })
		v.created = ""
	}
	send(v.list, 0xb, 0, 0)
	send(v.list, 0x184, 0, 0)
	dc := call("GetDC", v.list)
	old, _, _ := gdi.NewProc("SelectObject").Call(dc, v.font)
	var width uintptr
	for i, r := range rows {
		if v.matches(top, r.Key) {
			anchor = uintptr(i)
		}
		text := line(r)
		p := wide(text)
		send(v.list, 0x180, 0, uintptr(unsafe.Pointer(p)))
		width = max(width, v.textWidth(dc, p, text))
		runtime.KeepAlive(p)
		if i == target || target < 0 && v.matches(selected, r.Key) {
			send(v.list, 0x186, uintptr(i), 0)
		}
	}
	gdi.NewProc("SelectObject").Call(dc, old)
	call("ReleaseDC", v.list, dc)
	if target >= 0 {
		anchor = uintptr(target)
	}
	v.data = rows
	send(v.list, 0x194, width, 0)
	if len(rows) > 0 {
		send(v.list, 0x197, min(anchor, uintptr(len(rows)-1)), 0)
	}
	send(v.list, 0xb, 1, 0)
	call("InvalidateRect", v.list, 0, 1)
}

// Run shows the board. overview gives the text for the time when no case is
// selected. It runs outside the UI thread and may be nil.
func Run(c catalog.Catalog, overview func() string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	call("SetProcessDPIAware")
	v := &view{catalog: c, overview: overviewState{read: overview}}
	v.actions.copy, v.actions.show = v.setClipboard, v.exploreFolder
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
		case 9:
			back := call("GetKeyState", 16) >> 15 & 1
			next := call("GetNextDlgTabItem", v.window, call("GetFocus"), back)
			if next != 0 {
				call("SetFocus", next)
			}
			return
		case 13:
			v.enter(m)
			return
		case 27:
			v.closeRequest()
			return
		}
	}
	if call("IsDialogMessageW", v.window, uintptr(unsafe.Pointer(m))) == 0 {
		call("TranslateMessage", uintptr(unsafe.Pointer(m)))
		call("DispatchMessageW", uintptr(unsafe.Pointer(m)))
	}
	runtime.KeepAlive(m)
}
