package desktop

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
	"fmt"
	"strings"
)

type recoveryForm struct {
	open, identity, confirm uintptr
	claim                   string
}

func (v *view) recoveryControls() {
	r := &v.recovery
	r.open = v.create("BUTTON", "復旧の確認", 0x40010000, v.window, 109)
	v.ownerLabel = v.create("STATIC", "解除対象の編集権", 0x40000000, v.window, 114)
	r.identity = v.create("EDIT", "", 0x40a10844, v.window, 110)
	r.confirm = v.create("BUTTON", "旧担当の停止を確認しました", 0x40010003, v.window, 111)
}
func (v *view) recoveryLayout(w, h, m, half uintptr) {
	r := &v.recovery
	call("MoveWindow", r.open, w-v.px(132), h-v.px(98), v.px(116), v.px(36), 1)
	call("MoveWindow", v.ownerLabel, m, v.px(54), half, v.px(26), 1)
	call("MoveWindow", r.identity, m, v.px(82), half, h-v.px(186), 1)
	call("MoveWindow", r.confirm, m, h-v.px(98), w-2*m, v.px(36), 1)
}
func (v *view) showRecovery() {
	var mode uintptr
	if v.details.owner != nil && !v.writing() && v.pause.pending == nil {
		mode = 5
	}
	call("ShowWindow", v.recovery.open, mode)
}
func (v *view) startRecovery() {
	owner := v.details.owner
	if owner == nil || len(owner.Claim) != 32 || v.writing() || v.pause.pending != nil {
		return
	}
	v.beginComment()
	if !v.writing() {
		return
	}
	r := &v.recovery
	r.claim = owner.Claim
	setText(r.identity, fmt.Sprintf("旧担当　%s\r\n取得日時　%s\r\n編集権ID　%s", strings.Join(strings.Fields(owner.Agent), " "), strings.Join(strings.Fields(owner.Since), " "), owner.Claim))
	setText(v.comment.button, "編集権を解除")
	setText(v.notice, "停止を確認した根拠を右欄に入力してください。解除しても停止状態は変わりません。")
	send(r.confirm, 0xf1, 0, 0)
	call("ShowWindow", v.list, 0)
	call("ShowWindow", v.pause.button, 0)
	call("ShowWindow", v.pause.hint, 0)
	v.writeName("停止を確認した根拠")
	call("ShowWindow", v.ownerLabel, 5)
	call("ShowWindow", r.identity, 5)
	call("ShowWindow", r.confirm, 5)
}
func (v *view) hideRecovery() {
	if v.recovery.claim == "" {
		return
	}
	v.recovery.claim = ""
	call("ShowWindow", v.ownerLabel, 0)
	call("ShowWindow", v.recovery.identity, 0)
	call("ShowWindow", v.recovery.confirm, 0)
	call("ShowWindow", v.list, 5)
	call("ShowWindow", v.pause.button, 5)
	call("ShowWindow", v.pause.hint, 5)
}
func recoverConfirmed(root, key, claim, reason string) error {
	s, e := casestore.Open(root, key)
	if e != nil {
		return e
	}
	defer s.Close()
	_, e = editing.New(s).Recover(claim, "Windows 案件画面の利用者", reason)
	return e
}
func (v *view) saveRecovery(text string) {
	if text == "" || send(v.recovery.confirm, 0xf0, 0, 0) != 1 {
		setText(v.notice, "旧担当の停止を確認し、確認内容を入力してチェックを付けてください。")
		return
	}
	ch := make(chan error, 1)
	v.comment.saving = ch
	send(v.comment.field, 0xcf, 1, 0)
	call("EnableWindow", v.recovery.confirm, 0)
	setText(v.notice, "確認した編集権と現在の記録を照合しています。")
	go func(root, key, claim string) { ch <- recoverConfirmed(root, key, claim, text) }(v.catalog.Cases, v.comment.key, v.recovery.claim)
}
func (v *view) recoveryResult(err error) {
	call("EnableWindow", v.recovery.confirm, 1)
	send(v.recovery.confirm, 0xf1, 0, 0)
	if err != nil {
		setText(v.notice, "解除を確認できません。入力を控え、一覧に戻って現在の担当を確認してください。")
		return
	}
	v.details.owner = nil
	v.endComment("確認した編集権を解除しました。案件の停止状態は変更していません。")
	v.refreshAfterChange()
}
