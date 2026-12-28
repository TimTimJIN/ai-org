package desktop

import (
	"ai-org/native/internal/catalog"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

const newCaseButton = 160
const (
	importFile = 301 + iota
	importReply
	importInbox
	createCopy
	planClaude
	alternatePlan
)

type caseForm struct {
	smallFont                                                                        uintptr
	ask                                                                              func(string) bool
	v                                                                                *view
	hwnd, title, objective, acceptance, codex, claude, alternate, notice, copyButton uintptr
	input                                                                            formInput
	created, noticeText                                                              string
	busy                                                                             bool
}

// One callback for the lifetime of the process, not one per opened form.
var forms sync.Map
var formProc = syscall.NewCallback(dialogProc)

func formThread() uintptr { n, _, _ := kernel.NewProc("GetCurrentThreadId").Call(); return n }
func dialogProc(hwnd, msg, w, l uintptr) uintptr {
	a, ok := forms.Load(formThread())
	if !ok {
		return 0
	}
	f := a.(*caseForm)
	if msg == 0x110 {
		f.hwnd = hwnd
		if !f.controls() {
			call("EndDialog", hwnd, 3)
			return 1
		}
		call("SetFocus", f.title)
		return 0
	}
	if f.hwnd != hwnd {
		return 0
	}
	if msg == 0x10 {
		return f.handle(2)
	}
	if msg == 0x111 {
		return f.handle(w)
	}
	return 0
}

func (v *view) newCase() {
	if v.writing() || v.pause.pending != nil {
		v.say("入力や停止処理が終わってから、新規作成を選んでください。")
		return
	}
	f := &caseForm{v: v}
	key := formThread()
	if _, busy := forms.LoadOrStore(key, f); busy {
		return
	}
	defer forms.Delete(key)
	// DLGTEMPLATE with no embedded controls. The dialog manager handles Tab and Esc.
	template := &[6]uint32{0x80c80880}
	n := call("DialogBoxIndirectParamW", v.instance, uintptr(unsafe.Pointer(template)), v.window, formProc, 0)
	runtime.KeepAlive(template)
	if f.smallFont != 0 {
		gdi.NewProc("DeleteObject").Call(f.smallFont)
	}
	if f.created != "" {
		v.created = f.created
		v.say(f.noticeText)
		v.refreshAfterChange()
	} else if n != 2 {
		v.say("作成画面を開けません。画面サイズを確認してもう一度お試しください。")
	}
}

func (f *caseForm) controls() bool {
	v, h := f.v, f.hwnd
	setText(h, "案件を作る")
	var monitor struct {
		size         uint32
		bounds, work [4]int32
		flags        uint32
	}
	monitor.size = uint32(unsafe.Sizeof(monitor))
	if call("GetMonitorInfoW", call("MonitorFromWindow", v.window, 2), uintptr(unsafe.Pointer(&monitor))) == 0 {
		return false
	}
	work := monitor.work
	var r [4]int32
	if call("AdjustWindowRectExForDpi", uintptr(unsafe.Pointer(&r)), call("GetWindowLongW", h, 0xfffffff0), 0, call("GetWindowLongW", h, 0xffffffec), call("GetDpiForWindow", h)) == 0 {
		return false
	}
	dw, dh := r[2]-r[0], r[3]-r[1]
	fit := min(int32(v.dpi), (work[2]-work[0]-dw)*96/540, (work[3]-work[1]-dh)*96/448)
	if fit < 72 {
		return false
	}
	if fit < int32(v.dpi) {
		v = &view{dpi: uintptr(fit), instance: f.v.instance}
		v.makeFont()
		f.smallFont = v.font
	}
	width, height := int32(v.px(540))+dw, int32(v.px(448))+dh
	x, y := (work[2]-work[0]-width)/2, (work[3]-work[1]-height)/2
	if call("SetWindowPos", h, 0, uintptr(x+work[0]), uintptr(y+work[1]), uintptr(width), uintptr(height), 0x14) == 0 {
		return false
	}
	ok := true
	add := func(class, label string, style, id, x, y, w, height uintptr) uintptr {
		b := v.create(class, label, style, h, id)
		if b == 0 || call("MoveWindow", b, v.px(x), v.px(y), v.px(w), v.px(height), 1) == 0 {
			ok = false
		}
		return b
	}
	const btn = 0x50010000
	add("BUTTON", "JSON を開く (&J)", btn, importFile, 14, 10, 148, 32)
	add("BUTTON", "受信箱 (&I)", btn, importInbox, 172, 10, 128, 32)
	add("BUTTON", "Claude の回答を貼る (&V)", btn, importReply, 310, 10, 216, 32)
	edit := func(label string, y, height, style, id uintptr) uintptr {
		add("STATIC", label, 0x50000000, id+20, 14, y, 512, 23)
		b := add("EDIT", "", style, id, 14, y+24, 512, height)
		send(b, 0xc5, 65535, 0)
		f.v.access.name(b, label)
		return b
	}
	f.title = edit("案件名（100文字以内）", 48, 28, 0x50810084, 321)
	f.objective = edit("依頼内容（12,000文字以内）", 105, 62, 0x50a11044, 322)
	f.acceptance = edit("完成の目安（任意・12,000文字以内）", 196, 54, 0x50a11044, 323)
	f.codex = add("BUTTON", "実装 Codex", btn|0x20009, 350, 14, 280, 148, 28)
	f.claude = add("BUTTON", "実装 Claude Code", 0x50000009, planClaude, 170, 280, 190, 28)
	f.alternate = add("BUTTON", "交互に担当 (&A)", btn|0x20003, alternatePlan, 374, 280, 152, 28)
	send(f.codex, 0xf1, 1, 0)
	send(f.alternate, 0xf1, 1, 0)

	add("STATIC", "もう一方がレビューします。作成しても AI は起動しません。", 0x50000080, 324, 14, 310, 512, 25)
	f.notice = add("STATIC", "必要な内容を入力するか、下書きを取り込んでください。", 0x50000080, 325, 14, 340, 512, 56)
	add("BUTTON", "案件を作成 (&S)", btn|1, 1, 14, 401, 154, 35)
	f.copyButton = add("BUTTON", "作成して開始指示をコピー", btn, createCopy, 178, 401, 232, 35)
	call("ShowWindow", f.copyButton, 0)
	add("BUTTON", "戻る", btn, 2, 420, 401, 106, 35)
	return ok
}

func checked(h uintptr) bool       { return send(h, 0xf0, 0, 0) == 1 }
func (f *caseForm) isClaude() bool { return checked(f.claude) }
func (f *caseForm) handle(id uintptr) uintptr {
	if f.busy {
		return 1
	}
	f.busy = true
	defer func() { f.busy = false }()
	switch id {
	case 1, createCopy:
		if id == 1 || f.input.id != "" {
			f.save(id == createCopy)
		}
	case 2:
		if f.discard("入力中の内容を破棄して閉じますか？") {
			call("EndDialog", f.hwnd, 2)
		}
	case importFile, importReply, importInbox:
		f.load(id)

	default:
		return 0
	}
	return 1
}
func (f *caseForm) discard(question string) bool {
	if f.input.fields == nil && !f.isClaude() && checked(f.alternate) && call("GetWindowTextLengthW", f.title) == 0 && call("GetWindowTextLengthW", f.objective) == 0 && call("GetWindowTextLengthW", f.acceptance) == 0 {
		return true
	}
	if f.ask != nil {
		return f.ask(question)
	}
	q, title := wide(question), wide("未保存の下書き")
	yes := call("MessageBoxW", f.hwnd, uintptr(unsafe.Pointer(q)), uintptr(unsafe.Pointer(title)), 0x124) == 6
	runtime.KeepAlive(q)
	runtime.KeepAlive(title)
	return yes
}

func (f *caseForm) chooseInbox() (formInput, error) {
	var items []menuItem
	var drafts []catalog.Attention
	warnings := 0
	for _, a := range f.v.catalog.PendingDrafts() {
		if a.Rank != catalog.RankDraft {
			warnings++
			continue
		}
		drafts = append(drafts, a)
		text := strings.ReplaceAll(a.Title, "&", "&&")
		items = append(items, menuItem{id: uintptr(len(drafts)), text: fmt.Sprintf("%d　%s", len(drafts), text)})
	}
	if warnings > 0 {
		setText(f.notice, fmt.Sprintf("受信箱の%d件を読み込めません。記録を確認してください。", warnings))
	}
	if len(items) == 0 {
		if warnings == 0 {
			setText(f.notice, "新しい下書きはありません。")
		}
		return formInput{}, nil
	}
	menu := popup(items)
	defer call("DestroyMenu", menu)
	var r [4]int32
	call("GetWindowRect", call("GetDlgItem", f.hwnd, importInbox), uintptr(unsafe.Pointer(&r)))
	i := call("TrackPopupMenu", menu, 0x100, uintptr(r[0]), uintptr(r[3]), 0, f.hwnd, 0)
	if i == 0 || i > uintptr(len(drafts)) {
		return formInput{}, nil
	}
	d := drafts[i-1]
	in, err := inboxInput(f.v.catalog, d.Draft)
	if err != nil || in.fields["title"] != d.Title {
		return formInput{}, errors.New("受信箱を確認して、もう一度選んでください。")
	}
	return in, nil
}

func (f *caseForm) load(id uintptr) {
	var in formInput
	var err error
	switch id {
	case importFile:
		var path string
		path, err = chooseJSON(f.hwnd)
		if path != "" && err == nil {
			in, err = loadInput(path)
		}
	case importReply:
		in, err = clipboardReply(f.hwnd)
	case importInbox:
		in, err = f.chooseInbox()
	}
	if err != nil {
		if id == importFile {
			setText(f.notice, "案件 JSON を読み込めません。ファイルの内容と場所を確認してください。")
		} else {
			setText(f.notice, err.Error())
		}
		return
	}
	if in.fields == nil || !f.discard("入力中の内容を下書きで置き換えますか？") {
		return
	}
	f.fill(in, id == importReply)
}

func (f *caseForm) fill(in formInput, reply bool) {
	f.input = in
	setText(f.title, in.fields["title"])
	for h, s := range map[uintptr]string{f.objective: in.fields["objective"], f.acceptance: in.fields["acceptance"]} {
		setText(h, strings.ReplaceAll(normalizeLines(s), "\n", "\r\n"))
	}
	var index uintptr
	if reply {
		index = 1
	}
	send(f.claude, 0xf1, index, 0)
	send(f.codex, 0xf1, 1-index, 0)
	send(f.alternate, 0xf1, 1, 0)
	if in.id == "" {
		call("ShowWindow", f.copyButton, 0)
	} else {
		call("ShowWindow", f.copyButton, 5)
	}
	setText(f.notice, "下書きを読み込みました。内容と担当予定を確認して作成してください。")
	call("SetFocus", f.objective)
}
func normalizeLines(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}

func (f *caseForm) values() ([]byte, error) {
	fields := map[string]string{}
	for key, h := range map[string]uintptr{"title": f.title, "objective": f.objective, "acceptance": f.acceptance} {
		n := call("GetWindowTextLengthW", h)
		b := make([]uint16, n+1)
		if call("GetWindowTextW", h, uintptr(unsafe.Pointer(&b[0])), n+1) != n {
			return nil, errors.New("入力を確認してください。")
		}
		s := syscall.UTF16ToString(b)
		if !validUTF16(b[:n], s) {
			return nil, errors.New("入力に保存できない文字があります。")
		}
		fields[key] = normalizeLines(s)
	}
	return json.Marshal(fields)
}
func (f *caseForm) save(copyStart bool) {
	raw, err := f.values()
	if err == nil {
		_, err = catalog.ParseDraft(raw)
	}
	if err != nil {
		setText(f.notice, "案件名・依頼内容は必須です。文字数と制御文字を確認してください。")
		return
	}
	if checked(f.codex) == checked(f.claude) {
		setText(f.notice, "担当予定を選んでください。")
		return
	}
	plan := "codex-implements"
	if f.isClaude() {
		plan = "claude-implements"
	}
	var task catalog.Record
	if f.input.id == "" {
		task, err = f.v.catalog.Create(raw, plan, checked(f.alternate))
	} else {
		task, err = f.v.catalog.CreateFromInbox(f.input.id, f.input.original, raw, plan, checked(f.alternate))
	}
	if err != nil {
		msg := "作成できません。下書きの更新や保存先を確認してください。"
		if errors.Is(err, os.ErrExist) {
			msg = "作成済みです。一覧を更新して確認してください。"
		}
		setText(f.notice, msg)
		return
	}
	f.created = task["id"].(string)
	f.noticeText = "案件を作成しました。AI はまだ起動していません。"
	if f.input.id != "" {
		f.noticeText = "案件を作成しました。元の会話で「進めて」と伝えてください。"
	}
	if copyStart {
		f.noticeText = "作成済みです。開始指示は「案件の操作」からコピーしてください。"
		m, e := readMenu(f.v.catalog.Cases, f.created)
		folder, absErr := filepath.Abs(filepath.Join(f.v.catalog.Cases, f.created))
		if e == nil && absErr == nil && m.plan.Warning == "" && f.v.setClipboard(implementerText(m.plan, folder, f.created)) == nil {
			f.noticeText = "案件を作成し、開始指示をコピーしました。送信はしていません。"
		}
	}
	call("EndDialog", f.hwnd, 1)
}
