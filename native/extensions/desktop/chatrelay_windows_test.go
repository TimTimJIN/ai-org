package desktop

import (
	"ai-org/native/extensions/chatrelay"
	"bytes"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"
)

// separateDesktop repeats the test where the user's screen cannot see it.
func separateDesktop(t *testing.T, flag string) bool {
	t.Helper()
	if os.Getenv(flag) == "" {
		cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v", "-test.timeout=60s")
		cmd.Env = append(os.Environ(), flag+"=1")
		out, e := cmd.CombinedOutput()
		if e != nil || !strings.Contains(string(out), "--- PASS: "+t.Name()) {
			t.Fatalf("%v\n%s", e, out)
		}
		return false
	}
	runtime.LockOSThread()
	// Windows draws only on the user's station, so pictures need a hidden desktop there.
	if os.Getenv("AI_ORG_RELAY_IMAGE") == "" {
		station := call("CreateWindowStationW", 0, 0, 0x37f, 0)
		if station == 0 || call("SetProcessWindowStation", station) == 0 {
			t.Fatal("station")
		}
	}
	name := wide("ai-org-relay-test")
	desk := call("CreateDesktopW", uintptr(unsafe.Pointer(name)), 0, 0, 0, 0x1ff, 0)
	runtime.KeepAlive(name)
	if desk == 0 || call("SetThreadDesktop", desk) == 0 {
		t.Fatal("desktop")
	}
	return true
}

func openRelay(t *testing.T, dpi uintptr) *relayWindow {
	t.Helper()
	w := &relayWindow{view: &view{dpi: dpi}, runner: chatrelay.Runner{Data: filepath.Join(t.TempDir(), "data")}}
	if e := w.show(); e != nil {
		t.Fatal(e)
	}
	call("ShowWindow", w.window, 5)
	call("SetFocus", w.control[relayCheck])
	return w
}

func (w *relayWindow) settle(t *testing.T) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); w.phase != relayIdle && call("IsWindow", w.window) != 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("no end", textOf(w.status))
		}
		w.drain()
	}
}

func (w *relayWindow) press(key uintptr) {
	w.route(&message{Window: call("GetFocus"), ID: 0x100, W: key, L: 1})
}

func enabled(h uintptr) bool { return call("IsWindowEnabled", h) != 0 }

func TestRelayWindow(t *testing.T) {
	if !separateDesktop(t, "AI_ORG_RELAY_STATION") {
		return
	}
	w := openRelay(t, 96)
	defer w.shut()
	c := w.control
	focus := func(id uintptr) {
		t.Helper()
		if got := call("GetFocus"); got != c[id] {
			t.Fatal("focus", id, call("GetDlgCtrlID", got), textOf(w.status))
		}
	}
	if !checked(c[relayDemo]) || enabled(c[relayStart]) || enabled(c[relayStop]) || enabled(c[relayAgree]) || w.primary() != relayCheck {
		t.Fatal("first state")
	}
	if send(c[relayRounds], 0x147, 0, 0) != 1 || send(c[relayRounds], 0x146, 0, 0) != chatrelay.MaxRounds {
		t.Fatal("rounds")
	}
	w.commanded(relayStart) // Not checked yet.
	if w.phase != relayIdle {
		t.Fatal("started without a check")
	}

	// Keyboard only: check, start and finish.
	focus(relayCheck)
	w.press(13)
	if w.phase != relayChecking || enabled(c[relayCheck]) || enabled(c[relayGPT]) {
		t.Fatal("check did not start")
	}
	w.settle(t)
	focus(relayStart)
	w.press(13)
	if w.phase != relayRunning || !enabled(c[relayStop]) || enabled(c[relayStart]) {
		t.Fatal("not running", textOf(w.status))
	}
	w.settle(t)
	all, e := w.read(relayLog)
	if e != nil || strings.Count(all, "模擬回答です") != 4 || !strings.Contains(all, "記録の保存先: ") || !strings.Contains(textOf(w.status), "完了") || enabled(c[relayStart]) {
		t.Fatal(all, textOf(w.status))
	}

	// A changed target needs a new check. The topic does not.
	recheck := func() { t.Helper(); send(c[relayCheck], 0xf5, 0, 0); w.settle(t) }
	recheck()
	setText(c[relayTopic], "別のテーマ")
	if !w.startable() {
		t.Fatal("topic")
	}
	setText(c[relayGPT], "別の会話")
	if w.startable() || !strings.Contains(textOf(w.status), "条件が変わりました") {
		t.Fatal("stale check", textOf(w.status))
	}
	for _, topic := range []string{" ", strings.Repeat("界", 2001)} {
		recheck()
		setText(c[relayTopic], topic)
		send(c[relayStart], 0xf5, 0, 0)
		if w.phase != relayIdle || !strings.Contains(textOf(w.status), "2,000文字") {
			t.Fatal("topic accepted", textOf(w.status))
		}
	}
	setText(c[relayTopic], "題")

	// The samples never reach a check of the real apps, which cannot be started.
	setText(c[relayGPT], sampleGPT)
	send(c[relayNative], 0xf5, 0, 0)
	if textOf(c[relayGPT])+textOf(c[relayClaude]) != "" || !enabled(c[relayAgree]) {
		t.Fatal("samples")
	}
	recheck()
	if w.checked != nil || !strings.Contains(textOf(w.status), "指定してください") {
		t.Fatal(textOf(w.status))
	}
	w.asked = chatrelay.Config{Native: true, ChatGPT: "x", Claude: "y"}
	w.finish(relayChecking, nil)
	if w.startable() || enabled(c[relayStart]) || !strings.Contains(textOf(w.status), "検証待ち") {
		t.Fatal("real send is open")
	}
	send(c[relayDemo], 0xf5, 0, 0)
	if textOf(c[relayGPT]) != sampleGPT || textOf(c[relayClaude]) != sampleClaude || enabled(c[relayAgree]) {
		t.Fatal("samples back")
	}

	// Stop, then a stop from outside, then closing while it runs.
	begin := func() {
		t.Helper()
		send(c[relayRounds], 0x14e, 4, 0)
		recheck()
		send(c[relayStart], 0xf5, 0, 0)
		if w.phase != relayRunning {
			t.Fatal(textOf(w.status))
		}
	}
	begin()
	send(c[relayStop], 0xf5, 0, 0)
	w.settle(t)
	if !strings.HasPrefix(textOf(w.status), "停止しました") {
		t.Fatal(textOf(w.status))
	}
	begin()
	if e := w.runner.Stop(); e != nil {
		t.Fatal(e)
	}
	w.settle(t)
	if !strings.HasPrefix(textOf(w.status), "停止しました") {
		t.Fatal(textOf(w.status))
	}
	begin()
	w.press(27)
	if call("IsWindow", w.window) == 0 || !strings.Contains(textOf(w.status), "閉じます") {
		t.Fatal("closed before the relay ended")
	}
	w.settle(t)
	if call("IsWindow", w.window) != 0 {
		t.Fatal("still open")
	}
	if _, e := os.Stat(filepath.Join(w.runner.Data, "RUNNING.lock")); !os.IsNotExist(e) {
		t.Fatal("lock", e)
	}
}

// No control may overlap another or leave the window at the smallest size.
func TestRelayLayout(t *testing.T) {
	if !separateDesktop(t, "AI_ORG_RELAY_LAYOUT") {
		return
	}
	call("SetProcessDPIAware")
	for _, dpi := range []uintptr{96, 144} {
		w := openRelay(t, dpi)
		call("SetWindowPos", w.window, 0, 0, 0, 1, 1, 0x16) // Windows applies the minimum.
		var client [4]int32
		call("GetClientRect", w.window, uintptr(unsafe.Pointer(&client)))
		var boxes [][4]int32
		for h := call("GetWindow", w.window, 5); h != 0; h = call("GetWindow", h, 2) {
			var r [4]int32
			call("GetWindowRect", h, uintptr(unsafe.Pointer(&r)))
			call("MapWindowPoints", 0, w.window, uintptr(unsafe.Pointer(&r)), 2)
			if r[0] < 0 || r[1] < 0 || r[2] > client[2] || r[3] > client[3] || r[2] <= r[0] || r[3]-r[1] < int32(w.px(20)) {
				t.Fatal(dpi, "outside", textOf(h), r, client)
			}
			for _, b := range boxes {
				if r[0] < b[2] && b[0] < r[2] && r[1] < b[3] && b[1] < r[3] {
					t.Fatal(dpi, "overlap", textOf(h), r, b)
				}
			}
			boxes = append(boxes, r)
			w.fits(t, h, r)
		}
		if len(boxes) != 18 {
			t.Fatal(len(boxes))
		}
		if dir := os.Getenv("AI_ORG_RELAY_IMAGE"); dir != "" {
			w.picture(t, filepath.Join(dir, map[uintptr]string{96: "relay-96.bmp", 144: "relay-144.bmp"}[dpi]))
		}
		w.shut()
	}
}

// fits measures each label and button with the font of the window.
func (w *relayWindow) fits(t *testing.T, h uintptr, r [4]int32) {
	t.Helper()
	var class [32]uint16
	call("GetClassNameW", h, uintptr(unsafe.Pointer(&class[0])), 32)
	if class[0] == 'E' || class[0] == 'C' {
		return
	}
	dc := call("GetDC", h)
	defer call("ReleaseDC", h, dc)
	old, _, _ := gdi.NewProc("SelectObject").Call(dc, w.font)
	defer gdi.NewProc("SelectObject").Call(dc, old)
	box := [4]int32{0, 0, r[2] - r[0], 0}
	if class[0] == 'B' {
		box[2] -= int32(w.px(24))
	}
	p := wide(textOf(h))
	call("DrawTextW", dc, uintptr(unsafe.Pointer(p)), ^uintptr(0), uintptr(unsafe.Pointer(&box)), 0x410) // DT_CALCRECT | DT_WORDBREAK
	runtime.KeepAlive(p)
	if box[3] > r[3]-r[1] {
		t.Fatal("text is cut", textOf(h), box, r)
	}
}

func (w *relayWindow) picture(t *testing.T, path string) {
	t.Helper()
	var r [4]int32
	call("GetWindowRect", w.window, uintptr(unsafe.Pointer(&r)))
	width, height := r[2]-r[0], r[3]-r[1]
	screen := call("GetDC", 0)
	dc, _, _ := gdi.NewProc("CreateCompatibleDC").Call(screen)
	bmp, _, _ := gdi.NewProc("CreateCompatibleBitmap").Call(screen, uintptr(width), uintptr(height))
	gdi.NewProc("SelectObject").Call(dc, bmp)
	call("RedrawWindow", w.window, 0, 0, 0x185) // Draw the window and its controls now.
	if call("PrintWindow", w.window, dc, 0) == 0 {
		t.Fatal("picture")
	}
	head := struct {
		Size                   uint32
		Width, Height          int32
		Planes, Bits           uint16
		Compression, ImageSize uint32
		X, Y                   int32
		Used, Important        uint32
	}{Size: 40, Width: width, Height: -height, Planes: 1, Bits: 32}
	pixels := make([]byte, int(width)*int(height)*4)
	gdi.NewProc("GetDIBits").Call(dc, bmp, 0, uintptr(height), uintptr(unsafe.Pointer(&pixels[0])), uintptr(unsafe.Pointer(&head)), 0)
	var out bytes.Buffer
	out.WriteString("BM")
	_ = binary.Write(&out, binary.LittleEndian, []uint32{uint32(54 + len(pixels)), 0, 54})
	_ = binary.Write(&out, binary.LittleEndian, head)
	out.Write(pixels)
	if e := os.WriteFile(path, out.Bytes(), 0600); e != nil {
		t.Fatal(e)
	}
}
