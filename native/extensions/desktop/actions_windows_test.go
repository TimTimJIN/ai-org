package desktop

import (
	"ai-org/native/internal/catalog"
	"ai-org/native/internal/editing"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

const (
	actCase = "case-0123456789abcdef0123456789abcdef"
	oldCopy = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	newCopy = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

// put writes a file of the synthetic case.
func put(t *testing.T, root, name, text string) string {
	t.Helper()
	path := filepath.Join(root, actCase, filepath.FromSlash(name))
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(path, []byte(text), 0600); e != nil {
		t.Fatal(e)
	}
	return path
}
func putPlan(t *testing.T, root, plan, implementer, reviewer string) {
	t.Helper()
	put(t, root, "ROLES.json", `{"schema_version":1,"case_id":"`+actCase+`","plan":"`+plan+`","implementer":"`+implementer+`","reviewer":"`+reviewer+`","alternate":true}`)
}

// openCase shows a window with one selected case.
func openCase(t *testing.T) (*view, string, func()) {
	t.Helper()
	root := t.TempDir()
	put(t, root, "TASK.json", `{"schema_version":1,"title":"例：操作","objective":"確認","acceptance":"確認","created_at":"1","id":"`+actCase+`"}`)
	put(t, root, "STATUS.md", "状態: 進行中")
	v := &view{catalog: catalog.Catalog{Cases: root}}
	v.actions.copy, v.actions.show = v.setClipboard, v.exploreFolder
	if e := v.open(); e != nil {
		t.Fatal(e)
	}
	wait := func() {
		t.Helper()
		end := time.Now().Add(5 * time.Second)
		for v.pending != nil || v.details.pending != nil || v.pause.pending != nil {
			if time.Now().After(end) {
				t.Fatal("refresh timeout")
			}
			send(v.window, 0x113, boardTimer, 0)
			time.Sleep(time.Millisecond)
		}
	}
	wait()
	return v, root, wait
}
func choose(t *testing.T, v *view, wait func()) {
	t.Helper()
	for i, r := range v.data {
		if r.Key == actCase {
			send(v.list, 0x186, uintptr(i), 0)
			send(v.window, 0x111, 102|(1<<16), v.list)
			wait()
			return
		}
	}
	t.Fatal("case not listed", v.data)
}
func textOf(h uintptr) string {
	var b [512]uint16
	call("GetWindowTextW", h, uintptr(unsafe.Pointer(&b[0])), 512)
	return syscall.UTF16ToString(b[:])
}

func TestActionTexts(t *testing.T) {
	// Recorded from hub/case_guide.py start_instruction.
	p := editing.Assignment{Implementer: "Claude Code", Reviewer: "Codex"}
	folder := `C:\例\` + actCase
	want := "あなたはこの案件の実装担当（Claude Code）です。\n案件フォルダー: " + folder + "\n案件ID: " + actCase + "\nAGENTS.md（Claude Code は CLAUDE.md）と TASK.json・STATUS.md・feedback を読み、claim で編集権を取得してから作業してください。work-state で停止要求を確認し、区切りで snapshot を作成して Codex のレビューに回してください。成果物は outputs、進捗は STATUS.md へ。"
	if got := implementerText(p, folder, actCase); got != want {
		t.Fatal(got)
	}
	want = "あなたはこの案件のレビュー担当（Codex）です。\n案件フォルダー: " + folder + "\n案件ID: " + actCase + "\nレビューID: " + newCopy + "\nAGENTS.md と TASK.json を読み、reviews\\" + newCopy + ".zip だけを案件外へ展開して確認してください。他のZIPや元の案件ファイルは対象外で、編集しません。結果は review-note --case " + actCase + " --review " + newCopy + " で記録してください。"
	if got := reviewerText(p, folder, actCase, newCopy); got != want {
		t.Fatal(got)
	}
}

func TestActions(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	v, root, wait := openCase(t)
	defer v.close()
	var copied, shown string
	var copyFails, showFails error
	v.actions.copy = func(s string) error { copied = s; return copyFails }
	v.actions.show = func(s string) error { shown = s; return showFails }
	enabled := func() bool { return call("IsWindowEnabled", v.actions.button) != 0 }
	visible := func() bool { return call("GetWindowLongPtrW", v.actions.button, ^uintptr(15))&0x10000000 != 0 }
	if enabled() || !visible() {
		t.Fatal("button without a case")
	}
	v.openActions() // Nothing is selected, so no menu may open and block.
	choose(t, v, wait)
	if !enabled() || !strings.Contains(v.details.text, "担当予定　実装 Codex → レビュー Claude Code\r\n") {
		t.Fatal("selected", v.details.text)
	}
	menu := func() caseMenu {
		t.Helper()
		m, e := readMenu(root, actCase)
		if e != nil {
			t.Fatal(e)
		}
		return m
	}
	labels := func(m caseMenu) string {
		var b strings.Builder
		for _, i := range m.items() {
			b.WriteString(i.text)
			if i.id == 0 && i.sub == nil {
				b.WriteString("[不可]")
			}
			b.WriteString("\n")
		}
		return b.String()
	}
	expect := func(what, notice string, want ...string) {
		t.Helper()
		if !strings.Contains(textOf(v.notice), notice) {
			t.Fatal(what, textOf(v.notice))
		}
		for _, w := range want {
			if !strings.Contains(copied, w) {
				t.Fatal(what, w, copied)
			}
		}
		copied, shown = "", ""
	}

	m := menu()
	if l := labels(m); !strings.Contains(l, "実装の開始指示をコピー（Codex 用）\nレビュー用コピーがありません（Codex に作成を依頼）[不可]\n") {
		t.Fatal(l)
	}
	folder := filepath.Join(root, actCase)
	v.act(m, actionImplementer)
	expect("implementer", "Codex 用の開始指示をコピーしました。", "実装担当（Codex）", folder, "Claude Code のレビュー")
	v.act(m, actionPath)
	if copied != folder {
		t.Fatal(copied)
	}
	expect("path", "場所をコピーしました")
	v.act(m, actionFolder)
	if shown != folder || copied != "" {
		t.Fatal(shown, copied)
	}
	expect("folder", "開きました")
	v.act(m, actionOutputs)
	if shown != "" {
		t.Fatal("missing outputs", shown)
	}
	expect("outputs", "ありません")
	put(t, root, "outputs", "a file, not a folder")
	v.act(m, actionOutputs)
	if shown != "" {
		t.Fatal("file outputs", shown)
	}
	if e := os.Remove(filepath.Join(folder, "outputs")); e != nil {
		t.Fatal(e)
	}
	put(t, root, "outputs/a.txt", "a")
	v.act(m, actionOutputs)
	if shown != filepath.Join(folder, "outputs") {
		t.Fatal(shown)
	}
	showFails = errors.New("denied")
	v.act(m, actionFolder)
	if copied != folder {
		t.Fatal(copied)
	}
	expect("fallback", "場所をコピーしました")
	copyFails = errors.New("busy")
	v.act(m, actionImplementer)
	expect("copy failure", "コピーできません")
	v.act(m, actionFolder)
	expect("both fail", "コピーできません")
	copyFails, showFails = nil, nil

	// The newest copy comes first, and other files are not offered.
	past := time.Now().Add(-time.Hour)
	if e := os.Chtimes(put(t, root, "reviews/"+oldCopy+".zip", "old"), past, past); e != nil {
		t.Fatal(e)
	}
	put(t, root, "reviews/"+newCopy+".zip", "new")
	put(t, root, "reviews/other.zip", "x")
	put(t, root, "reviews/"+oldCopy+".txt", "x")
	m = menu()
	if len(m.reviews) != 2 || m.reviews[0].id != newCopy || m.reviews[1].id != oldCopy {
		t.Fatal(m.reviews)
	}
	if sub := m.items()[1].sub; len(sub) != 2 || !strings.HasSuffix(sub[0].text, newCopy) {
		t.Fatal(m.items())
	}
	v.act(m, actionReview+1)
	expect("review", "Claude Code 用の開始指示をコピーしました。", "レビューID: "+oldCopy, "レビュー担当（Claude Code）")
	v.act(m, actionReview+2)
	if copied != "" {
		t.Fatal("out of range", copied)
	}
	if e := os.Remove(filepath.Join(folder, "reviews", oldCopy+".zip")); e != nil {
		t.Fatal(e)
	}
	v.act(m, actionReview+1)
	if copied != "" {
		t.Fatal("removed copy", copied)
	}
	expect("removed", "見つかりません")

	// The plan changed while the menu was open.
	putPlan(t, root, "claude-implements", "Claude Code", "Codex")
	for _, id := range []uintptr{actionImplementer, actionReview} {
		v.act(m, id)
		if copied != "" {
			t.Fatal("stale plan", copied)
		}
		expect("stale", "担当予定が変わりました")
	}
	v.act(menu(), actionImplementer)
	expect("new plan", "Claude Code 用", "実装担当（Claude Code）")
	v.refreshBoard(true)
	wait()
	if !strings.Contains(v.details.text, "実装 Claude Code → レビュー Codex（交互）") {
		t.Fatal(v.details.text)
	}

	// An unreadable plan must not look like the default one.
	put(t, root, "ROLES.json", "{")
	m = menu()
	if l := labels(m); !strings.Contains(l, "開始指示はコピーできません") || strings.Contains(l, "開始指示をコピー") {
		t.Fatal(l)
	}
	v.act(m, actionImplementer)
	if copied != "" {
		t.Fatal("unreadable plan", copied)
	}
	expect("unreadable", "担当を確認")
	v.act(m, actionFolder)
	if shown != folder {
		t.Fatal(shown)
	}

	v.beginComment()
	if visible() || enabled() {
		t.Fatal("shown while writing")
	}
	v.back(true)
	wait()
	if !visible() || !enabled() {
		t.Fatal("hidden after writing")
	}
	held := make(chan error)
	v.pause.pending = held
	v.showPause()
	if enabled() {
		t.Fatal("enabled while pausing")
	}
	v.pause.pending = nil
}

// TestActionMenu uses the real menu, keyboard and clipboard in a window station of its
// own, so the screen and the clipboard of the person at this PC are not touched.
func TestActionMenu(t *testing.T) {
	const flag = "AI_ORG_TEST_STATION"
	if os.Getenv(flag) == "" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestActionMenu$", "-test.v", "-test.timeout=30s")
		cmd.Env = append(os.Environ(), flag+"=1")
		out, e := cmd.CombinedOutput()
		if e != nil || !strings.Contains(string(out), "--- PASS: TestActionMenu") {
			t.Fatalf("%v\n%s", e, out)
		}
		return
	}
	runtime.LockOSThread() // The thread keeps the separate desktop until the process ends.
	station := call("CreateWindowStationW", 0, 0, 0x37f, 0)
	if station == 0 || call("SetProcessWindowStation", station) == 0 {
		t.Fatal("window station")
	}
	name := wide("test")
	desk := call("CreateDesktopW", uintptr(unsafe.Pointer(name)), 0, 0, 0, 0x1ff, 0)
	runtime.KeepAlive(name)
	if desk == 0 || call("SetThreadDesktop", desk) == 0 {
		t.Fatal("desktop")
	}
	v, root, wait := openCase(t)
	defer v.close()
	put(t, root, "reviews/"+newCopy+".zip", "new")
	choose(t, v, wait)
	call("ShowWindow", v.window, 5)
	press := func(keys ...uintptr) string {
		t.Helper()
		setText(v.notice, "")
		for _, k := range keys {
			call("PostMessageW", v.window, 0x100, k, 0)
		}
		stop := time.AfterFunc(5*time.Second, func() { call("PostMessageW", v.window, 0x1f, 0, 0) }) // WM_CANCELMODE
		defer stop.Stop()
		v.enter(&message{Window: v.actions.button, ID: 0x100, W: 13})
		return textOf(v.notice)
	}
	read := func() string {
		t.Helper()
		if call("OpenClipboard", v.window) == 0 {
			t.Fatal("clipboard")
		}
		defer call("CloseClipboard")
		h := call("GetClipboardData", 13)
		from, _, _ := kernel.NewProc("GlobalLock").Call(h)
		if from == 0 {
			t.Fatal("no text")
		}
		defer kernel.NewProc("GlobalUnlock").Call(h)
		var b [2048]uint16
		kernel.NewProc("lstrcpynW").Call(uintptr(unsafe.Pointer(&b[0])), from, 2048)
		return syscall.UTF16ToString(b[:])
	}
	folder := filepath.Join(root, actCase)
	p := editing.Assignment{Implementer: "Codex", Reviewer: "Claude Code"}
	crlf := func(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }
	const down, right, enter, esc = 0x28, 0x27, 13, 27
	if n := press(down, enter); !strings.Contains(n, "Codex 用") || read() != crlf(implementerText(p, folder, actCase)) {
		t.Fatal(n, read())
	}
	if n := press(down, down, right, enter); !strings.Contains(n, "Claude Code 用") || read() != crlf(reviewerText(p, folder, actCase, newCopy)) {
		t.Fatal(n, read())
	}
	// The saved plan carries a real check mark, and a choice by keyboard is saved.
	m, e := readMenu(root, actCase)
	if e != nil {
		t.Fatal(e)
	}
	if n := press(down, down, down, right, down, enter); !strings.Contains(n, "担当予定を保存しました") {
		t.Fatal(n)
	}
	wait()
	was := m.revision
	if m, e = readMenu(root, actCase); e != nil || m.revision == was || m.plan.Implementer != "Claude Code" {
		t.Fatal(m, e)
	}
	menu := popup(m.planItem().sub)
	for i, want := range []uintptr{0, 8, 0} {
		if got := call("GetMenuState", menu, uintptr(i), 0x400) & 8; got != want {
			t.Fatal("check mark", i, got)
		}
	}
	call("DestroyMenu", menu)
	before := read()
	if n := press(esc); n != "" || read() != before {
		t.Fatal("cancelled", n)
	}
	// Another window holds the clipboard: report it and keep the old text.
	if call("OpenClipboard", v.list) == 0 {
		t.Fatal("hold")
	}
	e = v.setClipboard("x")
	call("CloseClipboard")
	if e == nil || read() != before {
		t.Fatal("busy clipboard", e)
	}
}

func TestChangePlan(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	v, root, wait := openCase(t)
	defer v.close()
	choose(t, v, wait)
	menu := func() (caseMenu, menuItem) {
		t.Helper()
		m, e := readMenu(root, actCase)
		if e != nil {
			t.Fatal(e)
		}
		return m, m.planItem()
	}
	checks := func(i menuItem) string {
		var out string
		for _, s := range i.sub {
			if s.check {
				out += "x"
			} else {
				out += "-"
			}
		}
		return out
	}
	act := func(m caseMenu, id uintptr, notice, detail string) {
		t.Helper()
		v.act(m, id)
		wait()
		if !strings.Contains(textOf(v.notice), notice) || !strings.Contains(v.details.text, detail) {
			t.Fatal(id, textOf(v.notice), v.details.text)
		}
	}
	const saved, stale = "担当予定を保存しました", "担当予定が変わりました"
	first, item := menu()
	if item.text != "担当予定を変更（今は既定値）" || checks(item) != "---" ||
		item.sub[0].text != "実装 Codex → レビュー Claude Code" || item.sub[1].text != "実装 Claude Code → レビュー Codex" {
		t.Fatal(item)
	}
	// The default can be saved as it is.
	act(first, actionPlan, saved, "実装 Codex → レビュー Claude Code\r\n")
	m, item := menu()
	if item.text != "担当予定を変更" || checks(item) != "x--" {
		t.Fatal(item)
	}
	act(first, actionPlan+1, stale, "実装 Codex → レビュー Claude Code\r\n") // The first menu showed no saved plan.
	act(m, actionAlternate, saved, "実装 Codex → レビュー Claude Code（交互）")
	m, item = menu()
	if checks(item) != "x-x" {
		t.Fatal(item)
	}
	act(m, actionPlan+1, saved, "実装 Claude Code → レビュー Codex（交互）")
	m, item = menu()
	if checks(item) != "-xx" {
		t.Fatal(item)
	}
	act(m, actionAlternate, saved, "実装 Claude Code → レビュー Codex\r\n")
	m, _ = menu()
	act(m, actionPlan+2, saved, "実装 Claude Code → レビュー Codex\r\n") // No such choice: the notice stays.
	if now, _ := menu(); now.revision != m.revision {
		t.Fatal("unknown choice saved")
	}

	// A record that cannot be read may be replaced, but its setting is not guessed.
	put(t, root, "ROLES.json", "{")
	m, item = menu()
	if !strings.Contains(item.text, "読み取れません") || checks(item) != "--" {
		t.Fatal(item)
	}
	act(m, actionPlan+1, saved, "実装 Claude Code → レビュー Codex\r\n")

	// Nothing is offered when the record itself cannot be opened.
	path := filepath.Join(root, actCase, "ROLES.json")
	if e := os.Remove(path); e != nil {
		t.Fatal(e)
	}
	if e := os.Mkdir(path, 0700); e != nil {
		t.Fatal(e)
	}
	m, item = menu()
	if item.id != 0 || item.sub != nil || !strings.Contains(item.text, "変更できません") {
		t.Fatal(item)
	}
	act(m, actionPlan, "保存できません", "担当予定を確認できません")
}
