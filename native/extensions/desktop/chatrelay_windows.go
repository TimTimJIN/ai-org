package desktop

import (
	"ai-org/native/extensions/chatrelay"
	"context"
	"errors"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

const (
	relayDemo = 401 + iota
	relayNative
	relayGPT
	relayClaude
	relayTopic
	relayRounds
	relayAgree
	relayCheck
	relayStart
	relayStop
	relayLog
	relayTimer
)

const (
	sampleGPT    = "例：ChatGPT の会話"
	sampleClaude = "https://claude.ai/chat/sample"
	relayClass   = "AiOrgChatRelayWindow"
)

type relayPhase int

const (
	relayIdle relayPhase = iota
	relayChecking
	relayRunning
)

// relayEvent carries a result to the window thread. A nil done is a log line.
type relayEvent struct {
	text string
	done *relayPhase
	err  error
}

type relayWindow struct {
	*view
	runner  chatrelay.Runner
	control map[uintptr]uintptr
	labels  [4]uintptr
	status  uintptr
	hints   [2]uintptr
	phase   relayPhase
	checked *chatrelay.Config // The conditions that passed the check.
	asked   chatrelay.Config
	filling bool
	closing bool
	cancel  context.CancelFunc
	work    sync.WaitGroup
	lock    sync.Mutex
	events  []relayEvent
}

// RunChatRelay shows the relay window. The folder holds its lock and logs.
func RunChatRelay(data string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	call("SetProcessDPIAware")
	w := &relayWindow{view: &view{}, runner: chatrelay.Runner{Data: data}}
	defer w.shut()
	if err := w.show(); err != nil {
		return err
	}
	call("ShowWindow", w.window, 5)
	call("SetFocus", w.control[relayCheck])
	var m message
	for {
		n := int32(call("GetMessageW", uintptr(unsafe.Pointer(&m)), 0, 0, 0))
		if n == 0 {
			return nil
		}
		if n < 0 {
			return errors.New("画面の応答を取得できません。アプリを再起動してください。")
		}
		w.route(&m)
	}
}

func (w *relayWindow) shut() {
	if w.cancel != nil {
		w.cancel()
	}
	w.work.Wait()
	w.access.close()
	if w.window != 0 && call("IsWindow", w.window) != 0 {
		call("DestroyWindow", w.window)
	}
	if w.font != 0 {
		gdi.NewProc("DeleteObject").Call(w.font)
	}
	name := wide(relayClass)
	call("UnregisterClassW", uintptr(unsafe.Pointer(name)), w.instance)
	runtime.KeepAlive(name)
}

func (w *relayWindow) show() error {
	w.instance, _, _ = kernel.NewProc("GetModuleHandleW").Call(0)
	if w.dpi == 0 {
		w.dpi = 96
		if user.NewProc("GetDpiForSystem").Find() == nil {
			w.dpi = call("GetDpiForSystem")
		}
	}
	wc := windowClass{Proc: syscall.NewCallback(w.receive), Instance: w.instance, Cursor: call("LoadCursorW", 0, 32512), Brush: 16, Name: wide(relayClass)}
	if call("RegisterClassW", uintptr(unsafe.Pointer(&wc))) == 0 {
		return errors.New("画面を準備できません。アプリを再起動してください。")
	}
	runtime.KeepAlive(wc)
	w.window = w.create(relayClass, "Chat Relay　検証版", 0x2cf0000, 0, 0)
	if w.window == 0 {
		return errors.New("画面を開けません。Windowsの表示設定を確認してください。")
	}
	w.makeFont()
	if !w.build() {
		return errors.New("画面を準備できません。アプリを再起動してください。")
	}
	w.place()
	w.arrange()
	w.refreshControls()
	if call("SetTimer", w.window, relayTimer, 100, 0) == 0 {
		return errors.New("画面の更新を開始できません。アプリを再起動してください。")
	}
	return nil
}

// place opens the window inside the visible part of the screen.
func (w *relayWindow) place() {
	var monitor struct {
		size         uint32
		bounds, work [4]int32
		flags        uint32
	}
	monitor.size = uint32(unsafe.Sizeof(monitor))
	width, height := int32(w.px(760)), int32(w.px(700))
	if call("GetMonitorInfoW", call("MonitorFromWindow", w.window, 2), uintptr(unsafe.Pointer(&monitor))) == 0 {
		call("SetWindowPos", w.window, 0, 0, 0, uintptr(width), uintptr(height), 0x16)
		return
	}
	area := monitor.work
	width, height = min(width, area[2]-area[0]), min(height, area[3]-area[1])
	x, y := area[0]+(area[2]-area[0]-width)/2, area[1]+(area[3]-area[1]-height)/2
	call("SetWindowPos", w.window, 0, uintptr(x), uintptr(y), uintptr(width), uintptr(height), 0x14)
}

func (w *relayWindow) build() bool {
	ok := true
	w.control = map[uintptr]uintptr{}
	add := func(class, text string, style, id uintptr) uintptr {
		h := w.create(class, text, style, w.window, id)
		ok = ok && h != 0
		if id != 0 {
			w.control[id] = h
		}
		return h
	}
	label := func(i int, text string) { w.labels[i] = add("STATIC", text, 0x50000000, 0) }
	add("BUTTON", "模擬テスト（外部送信なし） (&D)", 0x50030009, relayDemo)
	add("BUTTON", "実アプリ接続（読取確認のみ） (&N)", 0x50000009, relayNative)
	label(0, "ChatGPT のチャット名（画面の表示と完全に一致）")
	add("EDIT", sampleGPT, 0x50830080, relayGPT)
	label(1, "Claude の既存チャットの URL")
	add("EDIT", sampleClaude, 0x50810080, relayClaude)
	label(2, "話し合うテーマ（2,000文字以内）")
	add("EDIT", "既存チャット同士を中継する際の使いやすい運用を検討してください。", 0x50a11044, relayTopic)
	label(3, "往復数")
	add("COMBOBOX", "", 0x50210003, relayRounds)
	w.hints[0] = add("STATIC", "1往復は ChatGPT の回答と Claude の回答です。", 0x50000000, 0)
	add("BUTTON", "実アプリではテーマと回答を両サービスへ送り、回答を PC に保存することを確認 (&A)", 0x50012003, relayAgree)
	add("BUTTON", "接続を確認 (&C)", 0x50010000, relayCheck)
	add("BUTTON", "模擬中継を開始 (&S)", 0x50010000, relayStart)
	add("BUTTON", "中継を停止 (&P)", 0x50010000, relayStop)
	w.status = add("STATIC", "まず模擬テストで流れを確認できます。実アプリへは送信しません。", 0x50000080, 0)
	add("EDIT", "", 0x50a10844, relayLog)
	w.hints[1] = add("STATIC", "停止は次の送信を止めます。送信済みの内容と相手側の生成は取り消しません。\n実アプリの確認は、両アプリで対象の会話を開いてから行ってください。", 0x50000080, 0)
	for _, n := range []string{"1", "2", "3", "4", "5"} {
		p := wide(n)
		send(w.control[relayRounds], 0x143, 0, uintptr(unsafe.Pointer(p))) // CB_ADDSTRING
		runtime.KeepAlive(p)
	}
	send(w.control[relayRounds], 0x14e, 1, 0) // Two rounds.
	send(w.control[relayDemo], 0xf1, 1, 0)
	send(w.control[relayTopic], 0xc5, 65535, 0)
	send(w.control[relayLog], 0xc5, 0x7ffffffe, 0)
	w.access.start()
	w.access.name(w.control[relayGPT], "ChatGPT のチャット名")
	w.access.name(w.control[relayClaude], "Claude の既存チャットの URL")
	w.access.name(w.control[relayTopic], "話し合うテーマ")
	w.access.name(w.control[relayRounds], "往復数")
	w.access.name(w.control[relayLog], "中継の記録")
	return ok
}

// arrange keeps every control in place and gives the rest to the log.
func (w *relayWindow) arrange() {
	if w.control[relayLog] == 0 {
		return
	}
	var r [4]int32
	call("GetClientRect", w.window, uintptr(unsafe.Pointer(&r)))
	width := uintptr(max(r[2], int32(w.px(640))))
	height := uintptr(max(r[3], int32(w.px(540))))
	m := w.px(16)
	put := func(h, x, y, cx, cy uintptr) { call("MoveWindow", h, x, w.px(y), cx, w.px(cy), 1) }
	full := width - 2*m
	put(w.control[relayDemo], m, 12, w.px(280), 28)
	put(w.control[relayNative], m+w.px(296), 12, w.px(300), 28)
	put(w.labels[0], m, 48, full, 24)
	put(w.control[relayGPT], m, 72, full, 28)
	put(w.labels[1], m, 108, full, 24)
	put(w.control[relayClaude], m, 132, full, 28)
	put(w.labels[2], m, 168, full, 24)
	put(w.control[relayTopic], m, 192, full, 62)
	put(w.labels[3], m, 267, w.px(60), 24)
	put(w.control[relayRounds], m+w.px(64), 263, w.px(60), 180)
	put(w.hints[0], m+w.px(140), 267, full-w.px(140), 24)
	put(w.control[relayAgree], m, 296, full, 46)
	put(w.control[relayCheck], m, 350, w.px(150), 36)
	put(w.control[relayStart], m+w.px(162), 350, w.px(180), 36)
	put(w.control[relayStop], width-m-w.px(150), 350, w.px(150), 36)
	put(w.status, m, 394, full, 48)
	call("MoveWindow", w.control[relayLog], m, w.px(446), full, height-w.px(446+58), 1)
	call("MoveWindow", w.hints[1], m, height-w.px(52), full, w.px(48), 1)
}

func (w *relayWindow) receive(hwnd, msg, wp, lp uintptr) uintptr {
	switch msg {
	case 0x24: // WM_GETMINMAXINFO
		if lp != 0 {
			size := [2]int32{int32(w.px(680)), int32(w.px(620))}
			kernel.NewProc("RtlMoveMemory").Call(lp+24, uintptr(unsafe.Pointer(&size)), unsafe.Sizeof(size))
		}
		return 0
	case 5:
		w.arrange()
	case 0x113:
		w.drain()
		return 0
	case 0x10:
		w.requestClose()
		return 0
	case 0x111:
		if w.commanded(wp) {
			return 0
		}
	case 2:
		call("KillTimer", hwnd, relayTimer)
		call("PostQuitMessage", 0)
		return 0
	}
	return call("DefWindowProcW", hwnd, msg, wp, lp)
}

func (w *relayWindow) route(m *message) {
	if m.ID == 0x100 {
		switch m.W {
		case 9:
			back := call("GetKeyState", 16) >> 15 & 1
			if next := call("GetNextDlgTabItem", w.window, call("GetFocus"), back); next != 0 {
				call("SetFocus", next)
			}
			return
		case 13:
			if w.enterKey(call("GetFocus")) {
				return
			}
		case 27:
			if send(w.control[relayRounds], 0x157, 0, 0) == 0 { // The list of rounds is not open.
				w.requestClose()
				return
			}
		}
	}
	if call("IsDialogMessageW", w.window, uintptr(unsafe.Pointer(m))) == 0 {
		call("TranslateMessage", uintptr(unsafe.Pointer(m)))
		call("DispatchMessageW", uintptr(unsafe.Pointer(m)))
	}
	runtime.KeepAlive(m)
}

// enterKey presses the focused button, or the main one from other controls.
func (w *relayWindow) enterKey(focus uintptr) bool {
	switch focus {
	case w.control[relayTopic]:
		return false // A new line.
	case w.control[relayRounds]:
		if send(focus, 0x157, 0, 0) != 0 {
			return false
		}
	case w.control[relayCheck], w.control[relayStart], w.control[relayStop]:
		send(focus, 0xf5, 0, 0) // BM_CLICK
		return true
	}
	send(w.control[w.primary()], 0xf5, 0, 0)
	return true
}

func (w *relayWindow) commanded(wp uintptr) bool {
	id, code := wp&0xffff, wp>>16&0xffff
	switch {
	case id == relayCheck && code == 0:
		w.check()
	case id == relayStart && code == 0:
		w.start()
	case id == relayStop && code == 0:
		w.stop()
	case (id == relayDemo || id == relayNative) && code == 0:
		w.switchMode()
	case (id == relayGPT || id == relayClaude) && code == 0x300: // EN_CHANGE
		w.invalidate()
	default:
		return false
	}
	return true
}

func (w *relayWindow) read(id uintptr) (string, error) {
	h := w.control[id]
	n := call("GetWindowTextLengthW", h)
	b := make([]uint16, n+1)
	if call("GetWindowTextW", h, uintptr(unsafe.Pointer(&b[0])), n+1) != n {
		return "", errors.New("入力を確認してください。")
	}
	s := syscall.UTF16ToString(b)
	if !validUTF16(b[:n], s) {
		return "", errors.New("入力に使えない文字があります。")
	}
	return normalizeLines(s), nil
}

func (w *relayWindow) config() (chatrelay.Config, error) {
	gpt, err := w.read(relayGPT)
	claude, e := w.read(relayClaude)
	return chatrelay.Config{Native: checked(w.control[relayNative]), ChatGPT: strings.TrimSpace(gpt), Claude: strings.TrimSpace(claude)}, errors.Join(err, e)
}

// switchMode keeps the samples out of a check against the real apps.
func (w *relayWindow) switchMode() {
	real := checked(w.control[relayNative])
	w.filling = true
	for id, sample := range map[uintptr]string{relayGPT: sampleGPT, relayClaude: sampleClaude} {
		text, err := w.read(id)
		if real && err == nil && text == sample {
			setText(w.control[id], "")
		} else if !real && err == nil && text == "" {
			setText(w.control[id], sample)
		}
	}
	w.filling = false
	w.invalidate()
}

func (w *relayWindow) invalidate() {
	if w.filling {
		return
	}
	if w.checked != nil && w.phase == relayIdle {
		w.tell("条件が変わりました。もう一度、接続を確認してください。")
	}
	w.checked = nil
	w.refreshControls()
}

func (w *relayWindow) startable() bool {
	return w.phase == relayIdle && w.checked != nil && !w.checked.Native
}

func (w *relayWindow) primary() uintptr {
	switch {
	case w.phase == relayRunning:
		return relayStop
	case w.startable():
		return relayStart
	}
	return relayCheck
}

// refreshControls enables what can be done now and marks one main button. The
// focus moves on when its button can no longer be pressed.
func (w *relayWindow) refreshControls() {
	focus, main := call("GetFocus"), w.primary()
	idle := w.phase == relayIdle
	on := map[uintptr]bool{relayCheck: idle, relayStart: w.startable(), relayStop: w.phase == relayRunning && !w.closing,
		relayDemo: idle, relayNative: idle, relayGPT: idle, relayClaude: idle, relayTopic: idle, relayRounds: idle,
		relayAgree: idle && checked(w.control[relayNative])}
	lost := false
	for id, enable := range on {
		var flag uintptr
		if enable {
			flag = 1
		}
		call("EnableWindow", w.control[id], flag)
		lost = lost || !enable && focus != 0 && focus == w.control[id]
	}
	for _, id := range []uintptr{relayCheck, relayStart, relayStop} {
		var style uintptr
		if id == main {
			style = 1
		}
		send(w.control[id], 0xf4, style, 1) // BM_SETSTYLE
	}
	if lost || focus == w.control[relayLog] && idle && main == relayStart {
		if on[main] {
			call("SetFocus", w.control[main])
		} else {
			call("SetFocus", w.control[relayLog])
		}
	}
}

func (w *relayWindow) tell(text string) { setText(w.status, text) }

func (w *relayWindow) record(text string) {
	h := w.control[relayLog]
	end := call("GetWindowTextLengthW", h)
	send(h, 0xb1, end, end)
	p := wide(strings.ReplaceAll(normalizeLines(text), "\n", "\r\n") + "\r\n\r\n")
	send(h, 0xc2, 0, uintptr(unsafe.Pointer(p))) // EM_REPLACESEL
	runtime.KeepAlive(p)
}

func (w *relayWindow) post(e relayEvent) {
	w.lock.Lock()
	w.events = append(w.events, e)
	w.lock.Unlock()
}

// launch runs work outside the window thread and reports its end once.
func (w *relayWindow) launch(phase relayPhase, work func(context.Context) error) {
	ctx, cancel := context.WithCancel(context.Background())
	w.phase, w.cancel = phase, cancel
	w.refreshControls()
	w.work.Add(1)
	go func() {
		defer w.work.Done()
		defer cancel()
		err := work(ctx)
		w.post(relayEvent{done: &phase, err: err})
	}()
}

func (w *relayWindow) check() {
	if w.phase != relayIdle {
		return
	}
	c, err := w.config()
	if err != nil {
		w.tell(err.Error())
		return
	}
	w.checked, w.asked = nil, c
	w.tell("接続を確認しています。メッセージは送信しません。")
	w.launch(relayChecking, c.Check)
}

func (w *relayWindow) start() {
	c, err := w.config()
	if !w.startable() || err != nil || c != *w.checked {
		return
	}
	topic, err := w.read(relayTopic)
	if err != nil {
		w.tell(err.Error())
		return
	}
	s, err := w.runner.Begin(c, topic, int(int32(send(w.control[relayRounds], 0x147, 0, 0)))+1)
	if err != nil {
		w.tell(err.Error())
		return
	}
	w.tell("模擬中継を開始しました。")
	w.launch(relayRunning, func(ctx context.Context) error {
		err := s.Run(ctx, func(line string) { w.post(relayEvent{text: line}) })
		w.post(relayEvent{text: "記録の保存先: " + s.Log})
		return err
	})
}

func (w *relayWindow) stop() {
	if w.phase != relayRunning {
		return
	}
	w.cancel()
	text := "停止を要求しました。実行中の処理が終わるのを待っています。"
	if w.runner.Stop() != nil {
		text = "停止を要求しました。停止の記録は保存できませんでした。"
	}
	w.tell(text)
}

func (w *relayWindow) requestClose() {
	if w.phase == relayRunning {
		w.closing = true
		w.stop()
		w.tell("中継の停止を待っています。終わると画面を閉じます。")
		w.refreshControls()
		return
	}
	call("DestroyWindow", w.window)
}

func (w *relayWindow) drain() {
	w.lock.Lock()
	events := w.events
	w.events = nil
	w.lock.Unlock()
	for _, e := range events {
		if e.done == nil {
			w.record(e.text)
			if w.phase == relayRunning && !w.closing {
				w.tell(strings.SplitN(e.text, "\n", 2)[0])
			}
			continue
		}
		w.finish(*e.done, e.err)
	}
}

func (w *relayWindow) finish(phase relayPhase, err error) {
	w.phase = relayIdle
	if w.closing {
		call("DestroyWindow", w.window)
		return
	}
	switch {
	case err != nil:
		w.tell(err.Error())
		w.record(err.Error())
	case phase == relayRunning:
		w.tell("完了しました。指定した往復数で停止しています。")
	case w.asked.Native:
		w.checked = &w.asked
		w.tell("読み取りを確認できました。実アプリへの送信は検証待ちのため使えません。")
	default:
		w.checked = &w.asked
		w.tell("接続を確認できました。開始すると、指定した回数だけ模擬中継します。")
	}
	if phase == relayRunning {
		w.checked = nil
	}
	w.refreshControls()
}
