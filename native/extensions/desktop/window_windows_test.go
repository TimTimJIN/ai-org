package desktop

import (
	"ai-org/native/internal/catalog"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func TestDesktop(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	root := t.TempDir()
	v := view{catalog: catalog.Catalog{Cases: root}}
	defer v.close()
	if e := v.open(); e != nil {
		t.Fatal(e)
	}
	read := func() string {
		var b [512]uint16
		call("GetWindowTextW", v.notice, uintptr(unsafe.Pointer(&b[0])), 512)
		return syscall.UTF16ToString(b[:])
	}
	if !strings.Contains(read(), "ありません") {
		t.Fatal(read())
	}
	for i := 0; i < 40; i++ {
		id := fmt.Sprintf("case-%032x", i)
		dir := filepath.Join(root, id)
		if e := os.Mkdir(dir, 0700); e != nil {
			t.Fatal(e)
		}
		task := fmt.Sprintf(`{"schema_version":1,"title":"例：試験%d","objective":"","acceptance":"","created_at":"%03d","id":"%s"}`, i, i, id)
		if e := os.WriteFile(filepath.Join(dir, "TASK.json"), []byte(task), 0600); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(filepath.Join(dir, "STATUS.md"), []byte("状態: 進行中"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	send(v.window, 0x111, 100, v.refresh)
	if send(v.list, 0x18b, 0, 0) != 41 {
		t.Fatal(read(), len(v.data))
	}
	send(v.list, 0x186, 15, 0)
	send(v.list, 0x197, 5, 0)
	v.reload()
	if send(v.list, 0x188, 0, 0) != 15 || send(v.list, 0x18e, 0, 0) != 5 {
		t.Fatal("lost position")
	}
	dir := os.Getenv("AI_ORG_DESKTOP_CAPTURE")
	for _, dpi := range []uintptr{96, 144} {
		old := v.font
		v.dpi = dpi
		v.makeFont()
		for _, hw := range []uintptr{v.title, v.refresh, v.list, v.notice} {
			send(hw, 0x30, v.font, 1)
		}
		gdi.NewProc("DeleteObject").Call(old)
		v.layout()
		var limits [10]int32
		send(v.window, 0x24, 0, uintptr(unsafe.Pointer(&limits)))
		if limits[6] != int32(v.px(560)) || limits[7] != int32(v.px(360)) {
			t.Fatal("size", limits)
		}
		flags := uintptr(0x14)
		if dir != "" {
			flags = 0x54
		}
		call("SetWindowPos", v.window, 0, ^uintptr(5999), 0, v.px(560), v.px(360), flags)
		v.layout()
		send(v.list, 0x197, 10, 0)
		call("RedrawWindow", v.window, 0, 0, 0x185)
		if dir != "" {
			time.Sleep(150 * time.Millisecond)
		}
		if dir != "" {
			f := filepath.Join(dir, fmt.Sprint(dpi))
			if e := os.WriteFile(f, []byte(fmt.Sprint(v.window)), 0600); e != nil {
				t.Fatal(e)
			}
			for n := 0; n < 200; n++ {
				if _, e := os.Stat(f + ".png"); e == nil {
					break
				}
				var m message
				for call("PeekMessageW", uintptr(unsafe.Pointer(&m)), 0, 0, 0, 1) != 0 {
					v.dispatch(&m)
				}
				time.Sleep(50 * time.Millisecond)
			}
		}
	}
	if dir != "" {
		call("SetFocus", v.list)
	}
	key := func(k uintptr) { v.dispatch(&message{Window: call("GetFocus"), ID: 0x100, W: k}) }
	if dir != "" {
		key(9)
		if call("GetFocus") != v.refresh {
			t.Fatal("tab")
		}
		key(9)
		if call("GetFocus") != v.list {
			t.Fatal("tab back")
		}
	}
	v.catalog.Cases = filepath.Join(root, "missing")
	key(13)
	if !strings.Contains(read(), "確認して再度更新") || send(v.list, 0x18b, 0, 0) != 41 {
		t.Fatal(read())
	}

	selected := v.data[15].Key
	v.catalog.Cases = root
	if e := os.WriteFile(filepath.Join(root, v.data[1].Key, "STATUS.md"), []byte("状態: 完了"), 0600); e != nil {
		t.Fatal(e)
	}
	key(13)
	if !strings.Contains(read(), "更新しました") || send(v.list, 0x188, 0, 0) != 14 || v.data[14].Key != selected {
		t.Fatal("recovery", read())
	}
	key(27)
	if call("IsWindow", v.window) != 0 {
		t.Fatal("escape")
	}
}
