package desktop

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
)

// Only the request observed for the selected case can be resumed.
// The manager checks it again under the case lock at publication.
func resumable(root, key string) string {
	s, e := casestore.Open(root, key)
	if e != nil {
		return ""
	}
	defer s.Close()
	st, e := editing.New(s).Observe()
	if e != nil || st.RequestID == nil {
		return ""
	}
	if st.Phase != "acknowledged" && st.Phase != "unassigned" {
		return ""
	}
	return *st.RequestID
}
func resumeCase(root, key, request, direction string) error {
	s, e := casestore.Open(root, key)
	if e != nil {
		return e
	}
	defer s.Close()
	_, e = editing.New(s).Resume(request, direction)
	return e
}
func (v *view) stoppedSelection() bool {
	i := send(v.list, 0x188, 0, 0)
	return i < uintptr(len(v.data)) && v.data[i].Label == "停止中" && v.data[i].Key == v.details.key
}
func (v *view) beginDirection() {
	if v.writing() || v.details.request == "" || !v.stoppedSelection() {
		return
	}
	v.beginComment()
	if !v.writing() {
		return
	}
	v.writeName("再開方針")
	v.comment.request = v.details.request
	setText(v.comment.button, "保存して再開 (&S)")
	setText(v.notice, "再開方針を入力してください。空欄なら前の方針を引き継ぎます。")
}
func (v *view) resumeResult(err error) {
	if err != nil {
		setText(v.notice, "再開を確認できません。入力を控え、一覧に戻って停止状態を確認してください。")
		return
	}
	v.details.request = ""
	v.endComment("再開を記録しました。担当が次に方針を確認します。")
	v.refreshAfterChange()
}
func (v *view) refreshAfterChange() {
	if v.pending != nil {
		v.pause.invalidate = true
		return
	}
	v.refreshBoard(false)
}
