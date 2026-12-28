package desktop

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	actionButton      = 114
	actionImplementer = 1
	actionFolder      = 2
	actionOutputs     = 3
	actionPath        = 4
	actionPlan        = 10 // Followed by one number for each of implementers.
	actionAlternate   = 20
	actionReview      = 100 // The first review copy. The rest follow in the shown order.
)

// caseActions holds what the menu of the selected case needs. copy and show replace
// the clipboard and Explorer in tests.
type caseActions struct {
	button     uintptr
	copy, show func(string) error
}

// implementers are the choices for the plan. The other one reviews.
var implementers = [2]string{"Codex", "Claude Code"}

type reviewCopy struct {
	id   string
	when time.Time
}

// caseMenu is what one opened menu showed. A choice is carried out only against this.
type caseMenu struct {
	key      string
	plan     editing.Assignment
	revision string // Of the saved plan. Empty: it cannot be changed here.
	reviews  []reviewCopy
}

func readMenu(root, key string) (caseMenu, error) {
	m := caseMenu{key: key}
	s, err := casestore.Open(root, key)
	if err != nil {
		return m, err
	}
	defer s.Close()
	// The revision is read first. If the plan changes in between, saving is refused.
	if p, err := editing.New(s).Plan(); err == nil {
		m.revision = p.Revision
	}
	m.plan = editing.New(s).Assignment()
	names, err := s.List("reviews")
	if err != nil {
		return m, err
	}
	for _, name := range names {
		id, zip := strings.CutSuffix(strings.TrimPrefix(name, "reviews/"), ".zip")
		if !zip {
			continue
		}
		info, err := os.Lstat(filepath.Join(root, key, filepath.FromSlash(name)))
		if err != nil {
			return m, err
		}
		if info.Mode().IsRegular() {
			m.reviews = append(m.reviews, reviewCopy{id, info.ModTime()})
		}
	}
	slices.SortStableFunc(m.reviews, func(a, b reviewCopy) int { return cmp.Compare(b.when.UnixNano(), a.when.UnixNano()) })
	return m, nil
}

// planText names who is to implement and who is to review, for the case details.
func planText(root, key string) string {
	s, err := casestore.Open(root, key)
	if err != nil {
		return "担当予定を確認できません。"
	}
	defer s.Close()
	p := editing.New(s).Assignment()
	if p.Warning != "" {
		return "担当予定を確認できません。ROLES.json を確認してください。"
	}
	text := "担当予定　実装 " + p.Implementer + " → レビュー " + p.Reviewer
	if p.Alternate {
		text += "（交互）"
	}
	return text
}

// The two texts are the same as case_guide.start_instruction.
func implementerText(p editing.Assignment, folder, key string) string {
	return fmt.Sprintf("あなたはこの案件の実装担当（%s）です。\n案件フォルダー: %s\n案件ID: %s\n"+
		"AGENTS.md（Claude Code は CLAUDE.md）と TASK.json・STATUS.md・feedback を読み、"+
		"claim で編集権を取得してから作業してください。work-state で停止要求を確認し、"+
		"区切りで snapshot を作成して %s のレビューに回してください。"+
		"成果物は outputs、進捗は STATUS.md へ。", p.Implementer, folder, key, p.Reviewer)
}
func reviewerText(p editing.Assignment, folder, key, id string) string {
	return fmt.Sprintf("あなたはこの案件のレビュー担当（%s）です。\n案件フォルダー: %s\n案件ID: %s\nレビューID: %s\n"+
		"AGENTS.md と TASK.json を読み、reviews\\%s.zip だけを案件外へ展開して確認してください。"+
		"他のZIPや元の案件ファイルは対象外で、編集しません。"+
		"結果は review-note --case %s --review %s で記録してください。", p.Reviewer, folder, key, id, id, key, id)
}

func (v *view) actionKey() string {
	if v.pause.pending != nil || v.writing() {
		return ""
	}
	i := send(v.list, 0x188, 0, 0)
	if i >= uintptr(len(v.data)) || v.data[i].Parent == "" || v.data[i].Key != v.details.key {
		return ""
	}
	return v.data[i].Key
}
func (v *view) showActions() {
	var visible, enabled uintptr = 5, 0
	if v.writing() {
		visible = 0
	}
	if v.actionKey() != "" {
		enabled = 1
	}
	call("ShowWindow", v.actions.button, visible)
	call("EnableWindow", v.actions.button, enabled)
}

type menuItem struct {
	id    uintptr // 0 shows the text only.
	text  string
	sub   []menuItem
	check bool
}

// planItem offers the change of the plan. A choice is saved at once, so nothing is left unsaved.
func (m caseMenu) planItem() menuItem {
	if m.revision == "" {
		return menuItem{text: "担当予定は変更できません（ROLES.json を確認してください）"}
	}
	out := menuItem{text: "担当予定を変更"}
	saved := m.plan.Warning == "" && m.revision != "default"
	if m.plan.Warning != "" {
		out.text = "担当予定を選び直す（今の記録を読み取れません）"
	} else if !saved {
		out.text = "担当予定を変更（今は既定値）"
	}
	for i, name := range implementers {
		out.sub = append(out.sub, menuItem{id: actionPlan + uintptr(i), text: "実装 " + name + " → レビュー " + implementers[1-i],
			check: saved && name == m.plan.Implementer})
	}
	if m.plan.Warning == "" {
		out.sub = append(out.sub, menuItem{id: actionAlternate, text: "実装の番が終わるたびに担当を入れ替える（交互）", check: m.plan.Alternate})
	}
	return out
}

func (m caseMenu) items() []menuItem {
	var out []menuItem
	if m.plan.Warning != "" {
		out = append(out, menuItem{text: "開始指示はコピーできません（担当予定を確認してください）"})
	} else {
		out = append(out, menuItem{id: actionImplementer, text: "実装の開始指示をコピー（" + m.plan.Implementer + " 用）"})
		if len(m.reviews) == 0 {
			out = append(out, menuItem{text: "レビュー用コピーがありません（" + m.plan.Implementer + " に作成を依頼）"})
		} else {
			review := menuItem{text: "レビューの開始指示をコピー（" + m.plan.Reviewer + " 用）"}
			for i, r := range m.reviews {
				review.sub = append(review.sub, menuItem{id: actionReview + uintptr(i), text: r.when.Format("2006-01-02 15:04:05") + "　" + r.id})
			}
			out = append(out, review)
		}
	}
	return append(out, m.planItem(),
		menuItem{id: actionFolder, text: "案件フォルダーを開く"},
		menuItem{id: actionOutputs, text: "成果物フォルダーを開く"},
		menuItem{id: actionPath, text: "案件フォルダーの場所をコピー"})
}
func popup(items []menuItem) uintptr {
	menu := call("CreatePopupMenu")
	for _, item := range items {
		flags, id := uintptr(0), item.id
		if item.sub != nil {
			flags, id = 0x10, popup(item.sub) // MF_POPUP
		} else if id == 0 {
			flags = 1 // MF_GRAYED
		}
		if item.check {
			flags |= 8 // MF_CHECKED
		}
		p := wide(item.text)
		call("AppendMenuW", menu, flags, id, uintptr(unsafe.Pointer(p)))
		runtime.KeepAlive(p)
	}
	return menu
}

func (v *view) openActions() {
	key := v.actionKey()
	if key == "" {
		return
	}
	m, err := readMenu(v.catalog.Cases, key)
	if err != nil {
		v.say("案件の記録を確認できません。更新してから、もう一度選んでください。")
		return
	}
	menu := popup(m.items())
	defer call("DestroyMenu", menu)
	var r [4]int32
	call("GetWindowRect", v.actions.button, uintptr(unsafe.Pointer(&r)))
	// TPM_RETURNCMD | TPM_RIGHTALIGN: the menu opens under the button, inside the window.
	if id := call("TrackPopupMenu", menu, 0x108, uintptr(r[2]), uintptr(r[3]), 0, v.window, 0); id != 0 {
		v.act(m, id)
	}
}
func (v *view) say(text string) {
	v.result = text
	setText(v.notice, text)
}

// act carries out one choice. The files are read again, because the menu may have
// stayed open while another AI finished its turn.
func (v *view) act(shown caseMenu, id uintptr) {
	if id >= actionPlan && id <= actionAlternate {
		v.changePlan(shown, id)
		return
	}
	now, err := readMenu(v.catalog.Cases, shown.key)
	if err != nil {
		v.say("案件の記録を確認できません。更新してから、もう一度選んでください。")
		return
	}
	folder, err := filepath.Abs(filepath.Join(v.catalog.Cases, shown.key))
	if err != nil {
		v.say("案件フォルダーの場所を確認できません。")
		return
	}
	switch id {
	case actionFolder:
		v.showFolder(folder)
		return
	case actionOutputs:
		outputs := filepath.Join(folder, "outputs")
		if info, err := os.Lstat(outputs); err != nil || !info.IsDir() {
			v.say("成果物フォルダー（outputs）がありません。案件フォルダーを確認してください。")
			return
		}
		v.showFolder(outputs)
		return
	case actionPath:
		v.copyText(folder, "案件フォルダーの場所をコピーしました。")
		return
	}
	if now.plan != shown.plan || now.plan.Warning != "" {
		v.say("担当予定が変わりました。担当を確認して、もう一度選んでください。")
		return
	}
	if id == actionImplementer {
		v.copyText(implementerText(now.plan, folder, shown.key), now.plan.Implementer+" 用の開始指示をコピーしました。会話に貼り付けてください（未送信）。")
		return
	}
	if id < actionReview || id-actionReview >= uintptr(len(shown.reviews)) {
		return
	}
	review := shown.reviews[id-actionReview]
	if !slices.ContainsFunc(now.reviews, func(r reviewCopy) bool { return r.id == review.id }) {
		v.say("選んだレビュー用コピーが見つかりません。もう一度選んでください。")
		return
	}
	v.copyText(reviewerText(now.plan, folder, shown.key, review.id), now.plan.Reviewer+" 用の開始指示をコピーしました。会話に貼り付けてください（未送信）。")
}

// changePlan saves the chosen plan, unless it is no longer the one the menu showed.
func (v *view) changePlan(shown caseMenu, id uintptr) {
	implementer, alternate := shown.plan.Implementer, shown.plan.Alternate
	if id == actionAlternate {
		alternate = !alternate
	} else if i := id - actionPlan; i < uintptr(len(implementers)) {
		implementer = implementers[i]
	} else {
		return
	}
	err := savePlan(v.catalog.Cases, shown.key, implementer, alternate, shown.revision)
	switch {
	case errors.Is(err, editing.ErrPlanChanged):
		v.say("担当予定が変わりました。担当を確認して、もう一度選んでください。")
	case err != nil:
		v.say("担当予定を保存できません。少し待ってから、もう一度選んでください。")
	default:
		v.say("担当予定を保存しました。作業中のAIには通知しません。")
	}
	v.refreshAfterChange()
}
func savePlan(root, key, implementer string, alternate bool, revision string) error {
	s, err := casestore.Open(root, key)
	if err != nil {
		return err
	}
	defer s.Close()
	return editing.New(s).SetPlan(implementer, alternate, revision)
}
func (v *view) copyText(text, done string) {
	if v.actions.copy(text) != nil {
		done = "コピーできません。少し待ってから、もう一度選んでください。"
	}
	v.say(done)
}
func (v *view) showFolder(path string) {
	if v.actions.show(path) == nil {
		v.say("フォルダーを開きました。")
		return
	}
	v.copyText(path, "フォルダーを開けないため、場所をコピーしました。エクスプローラーに貼り付けてください。")
}

// exploreFolder uses the "explore" verb, which opens folders only and runs nothing.
func (v *view) exploreFolder(path string) error {
	verb, p := wide("explore"), wide(path)
	r, _, _ := syscall.NewLazyDLL("shell32.dll").NewProc("ShellExecuteW").Call(v.window, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(p)), 0, 0, 5)
	runtime.KeepAlive(verb)
	runtime.KeepAlive(p)
	if r <= 32 {
		return fmt.Errorf("ShellExecute %d", r)
	}
	return nil
}

// setClipboard replaces the clipboard text. Another program may hold the clipboard for a
// moment, so opening is tried for up to 0.2 seconds.
func (v *view) setClipboard(text string) error {
	data, err := syscall.UTF16FromString(strings.ReplaceAll(text, "\n", "\r\n"))
	if err != nil {
		return err
	}
	for n := 0; call("OpenClipboard", v.window) == 0; n++ {
		if n == 10 {
			return errors.New("clipboard is busy")
		}
		time.Sleep(20 * time.Millisecond)
	}
	defer call("CloseClipboard")
	size := uintptr(len(data)) * 2
	block, _, _ := kernel.NewProc("GlobalAlloc").Call(2, size) // GMEM_MOVEABLE
	if block == 0 {
		return errors.New("no memory")
	}
	free := func(why string) error {
		kernel.NewProc("GlobalFree").Call(block)
		return errors.New(why)
	}
	to, _, _ := kernel.NewProc("GlobalLock").Call(block)
	if to == 0 {
		return free("no memory")
	}
	kernel.NewProc("RtlMoveMemory").Call(to, uintptr(unsafe.Pointer(&data[0])), size)
	kernel.NewProc("GlobalUnlock").Call(block)
	if call("EmptyClipboard") == 0 {
		return free("clipboard was not emptied")
	}
	if call("SetClipboardData", 13, block) == 0 { // CF_UNICODETEXT. The system owns block after success.
		return free("clipboard was not set")
	}
	return nil
}
