package desktop

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
)

type pauseAction struct {
	button, hint uintptr
	pending      <-chan error
	invalidate   bool
}

func requestPause(root, key string) error {
	s, e := casestore.Open(root, key)
	if e != nil {
		return e
	}
	defer s.Close()
	_, e = editing.New(s).RequestPause()
	return e
}
func (v *view) pauseState() (string, string) {
	if v.pause.pending != nil {
		return "", "停止要求を保存中です。"
	}
	if v.writing() {
		return "", "入力を保存するか、一覧に戻ってください。"
	}
	i := send(v.list, 0x188, 0, 0)
	if i >= uintptr(len(v.data)) || v.data[i].Parent == "" || v.data[i].Key != v.details.key {
		return "", "停止を要求する案件を選んでください。"
	}
	r := v.data[i]
	switch r.Label {
	case "停止要求中":
		return "", "停止報告を待っています。強制停止はしません。"
	case "停止中":
		return v.directionState(r.Key)
	}
	return r.Key, "即時通知・強制停止はしません。"
}
func (v *view) directionState(key string) (string, string) {
	if v.details.request == "" {
		return "", "停止状態を確認中です。必要に応じて更新してください。"
	}
	return key, "方針を確認するまで再開しません。"
}
func (v *view) showPause() {
	if v.writing() || v.pause.pending != nil {
		call("EnableWindow", v.createButton, 0)
	} else {
		call("EnableWindow", v.createButton, 1)
	}
	v.showActions()
	v.showRecovery()
	if v.stoppedSelection() {
		setText(v.pause.button, "再開方針 (&P)")
	} else {
		setText(v.pause.button, "停止を要求 (&P)")
	}
	key, hint := v.pauseState()
	var enabled uintptr
	if key != "" {
		enabled = 1
	}
	setText(v.pause.hint, hint)
	call("EnableWindow", v.pause.button, enabled)
}
func (v *view) startPause() {
	key, _ := v.pauseState()
	if key == "" {
		return
	}
	if v.stoppedSelection() {
		v.beginDirection()
		return
	}
	ch := make(chan error, 1)
	v.pause.pending = ch
	v.showPause()
	call("EnableWindow", v.list, 0)
	call("EnableWindow", v.comment.button, 0)
	call("EnableWindow", v.refresh, 0)
	setText(v.notice, "停止要求の保存結果を確認しています。")
	go func(root string) { ch <- requestPause(root, key) }(v.catalog.Cases)
}
func (v *view) finishPause() {
	select {
	case err := <-v.pause.pending:
		v.pause.pending = nil
		for _, h := range []uintptr{v.list, v.comment.button, v.refresh} {
			call("EnableWindow", h, 1)
		}
		call("SetFocus", v.list)
		v.result = "停止要求を保存しました。状態は一覧で確認してください。"
		if err != nil {
			v.result = "保存を確認できません。再操作の前に一覧を更新してください。"
		}
		setText(v.notice, v.result)
		v.showPause()
		// Discard a read started before the request. It cannot represent the result.
		v.refreshAfterChange()
	default:
	}
}
func (v *view) pauseCommand(w uintptr) bool {
	if v.pause.pending != nil {
		return true
	}
	if w == 109 {
		v.startRecovery()
		return true
	}
	if w == 107 {
		v.startPause()
		return true
	}
	return false
}
