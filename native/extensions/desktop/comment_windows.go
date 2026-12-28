package desktop

import (
	"ai-org/native/internal/catalog"
	"strings"
	"syscall"
	"unicode/utf8"
	"unsafe"
)

type composer struct {
	button, field uintptr
	key, request  string
	discard       bool
	confirmedText string
	saving        <-chan error
}

func (v *view) writing() bool { return v.comment.key != "" }
func (v *view) commentText() string {
	n := call("GetWindowTextLengthW", v.comment.field)
	b := make([]uint16, n+1)
	call("GetWindowTextW", v.comment.field, uintptr(unsafe.Pointer(&b[0])), n+1)
	return syscall.UTF16ToString(b)
}
func (v *view) beginComment() {
	i := send(v.list, 0x188, 0, 0)
	if i >= uintptr(len(v.data)) || v.data[i].Parent == "" || v.data[i].Key != v.details.key {
		setText(v.notice, "コメントを残す案件を選んでください。")
		return
	}
	v.comment.key = v.data[i].Key
	v.showPause()
	send(v.list, 0x197, i, 0)
	call("EnableWindow", v.list, 0)
	call("ShowWindow", v.detailLabel, 0)
	v.writeName("コメント")
	call("ShowWindow", v.writeLabel, 5)
	call("ShowWindow", v.detail, 0)
	call("ShowWindow", v.comment.field, 5)
	setText(v.title, "入力先　"+v.data[i].Title)
	setText(v.comment.button, "保存 (&S)")
	setText(v.refresh, "戻る (&R)")
	setText(v.notice, "選択中の案件に保存します。AIには自動送信しません。")
	call("SetFocus", v.comment.field)
}
func (v *view) endComment(result string) {
	v.hideRecovery()
	c := &v.comment
	c.key = ""
	c.request = ""
	c.discard = false
	c.confirmedText = ""
	setText(c.field, "")
	call("ShowWindow", c.field, 0)
	call("ShowWindow", v.writeLabel, 0)
	call("ShowWindow", v.detailLabel, 5)
	call("ShowWindow", v.detail, 5)
	call("EnableWindow", v.list, 1)
	setText(v.title, "案件一覧　／　優先度順")
	setText(c.button, "コメントを書く (&C)")
	setText(v.refresh, "更新 (&R)")
	call("SetFocus", v.list)
	v.result = result
	setText(v.notice, result)
	v.selectDetail()
}
func (v *view) back(explicit bool) {
	c := &v.comment
	if c.saving != nil {
		return
	}
	if v.commentText() == "" {
		v.endComment("一覧に戻りました。")
		return
	}
	if explicit && c.discard && c.confirmedText == v.commentText() {
		v.endComment("入力を破棄しました。")
		return
	}
	c.discard = true
	c.confirmedText = v.commentText()
	setText(v.refresh, "破棄して戻る")
	setText(v.notice, "未保存です。破棄しない場合は入力を続けてください。")
	call("SetFocus", c.field)
}
func (v *view) closeRequest() {
	if v.pause.pending != nil {
		return
	}
	if v.writing() {
		v.back(false)
		return
	}
	call("DestroyWindow", v.window)
}
func (v *view) saveComment() {
	c := &v.comment
	if !v.writing() {
		v.beginComment()
		return
	}
	if c.saving != nil {
		return
	}
	text := strings.TrimSpace(strings.ReplaceAll(v.commentText(), "\r\n", "\n"))
	if utf8.RuneCountInString(text) > 12000 {
		setText(v.notice, "12,000文字以内で入力してください。")
		return
	}
	if v.recovery.claim != "" {
		v.saveRecovery(text)
		return
	}
	if text == "" && c.request == "" {
		setText(v.notice, "1〜12,000文字で入力してください。自動送信しません。")
		return
	}
	ch := make(chan error, 1)
	c.saving = ch
	send(c.field, 0xcf, 1, 0)
	if c.request != "" {
		setText(v.notice, "再開方針を保存しています。")
		go func(root, key, request string) { ch <- resumeCase(root, key, request, text) }(v.catalog.Cases, c.key, c.request)
		return
	}
	setText(v.notice, "保存中です。自動送信しません。")
	go func(store catalog.Catalog, id string) { _, e := store.Feedback(id, text); ch <- e }(v.catalog, c.key)
}
func (v *view) finishSave() {
	c := &v.comment
	select {
	case err := <-c.saving:
		c.saving = nil
		send(c.field, 0xcf, 0, 0)
		if v.recovery.claim != "" {
			v.recoveryResult(err)
			return
		}
		if c.request != "" {
			v.resumeResult(err)
			return
		}
		if err != nil {
			c.discard = false
			setText(v.refresh, "戻る (&R)")
			setText(v.notice, "入力を保持しました。再保存前に記録を確認してください。自動送信しません。")
			return
		}
		v.endComment("コメントを保存しました。自動送信していません。")
	default:
	}
}
func (v *view) commentCommand(w uintptr) bool {
	switch w {
	case 105:
		v.saveComment()
	case 106 | (0x300 << 16):
		if v.comment.discard {
			v.comment.discard = false
			v.comment.confirmedText = ""
			setText(v.refresh, "戻る (&R)")
		}
	default:
		return false
	}
	return true
}
func (v *view) enter(m *message) {
	if m.Window == v.createButton {
		v.newCase()
		return
	}
	if m.Window == v.recovery.open {
		v.startRecovery()
		return
	}
	if m.Window == v.recovery.identity {
		return
	}
	if m.Window == v.recovery.confirm {
		send(v.recovery.confirm, 0xf5, 0, 0)
		return
	}
	if m.Window == v.pause.button {
		v.startPause()
		return
	}
	if m.Window == v.actions.button {
		v.openActions()
		return
	}
	if m.Window == v.comment.field {
		call("TranslateMessage", uintptr(unsafe.Pointer(m)))
		call("DispatchMessageW", uintptr(unsafe.Pointer(m)))
	} else if m.Window == v.comment.button {
		v.saveComment()
	} else {
		v.command(v.window, 100, 0)
	}
}
