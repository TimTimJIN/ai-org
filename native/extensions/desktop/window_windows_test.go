package desktop

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/catalog"
	"ai-org/native/internal/editing"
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
	wait := func() {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for v.pending != nil || v.details.pending != nil || v.pause.pending != nil {
			if time.Now().After(deadline) {
				t.Fatal("refresh timeout")
			}
			send(v.window, 0x113, boardTimer, 0)
			time.Sleep(time.Millisecond)
		}
	}
	wait()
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
		task := fmt.Sprintf(`{"schema_version":1,"title":"例：試験%d","objective":"一覧表示の確認","acceptance":"選択を維持","created_at":"%03d","id":"%s"}`, i, i, id)
		if i == 24 {
			task = strings.Replace(task, "一覧表示の確認", "個別の目的", 1)
		}
		if e := os.WriteFile(filepath.Join(dir, "TASK.json"), []byte(task), 0600); e != nil {
			t.Fatal(e)
		}
		status := "状態: 進行中"
		if i == 24 {
			status += "\n詳細の切替"
		}
		if e := os.WriteFile(filepath.Join(dir, "STATUS.md"), []byte(status), 0600); e != nil {
			t.Fatal(e)
		}
	}
	send(v.window, 0x111, 100, v.refresh)
	wait()
	if send(v.list, 0x18b, 0, 0) != 41 {
		t.Fatal(read(), len(v.data))
	}
	send(v.list, 0x186, 15, 0)
	send(v.list, 0x197, 5, 0)
	v.next = time.Time{}
	send(v.window, 0x113, boardTimer, 0)
	if v.pending == nil {
		t.Fatal("timer")
	}
	wait()
	if send(v.list, 0x188, 0, 0) != 15 || send(v.list, 0x18e, 0, 0) != 5 {
		t.Fatal("lost position")
	}
	if !strings.Contains(v.details.text, "試験25") || !strings.Contains(v.details.text, "選択を維持") {
		t.Fatal(v.details.text)
	}
	if _, e := v.catalog.Feedback(v.data[16].Key, "確認用コメント"); e != nil {
		t.Fatal(e)
	}
	delayed := make(chan detailResult, 1)
	v.details.pending = delayed
	send(v.list, 0x186, 16, 0)
	send(v.window, 0x111, 102|(1<<16), v.list)
	delayed <- detailResult{key: v.data[15].Key, text: "stale"}
	v.finishDetail()
	if v.details.text != "" {
		t.Fatal("stale response")
	}
	wait()
	for _, word := range []string{"試験24", "個別の目的", "詳細の切替", "確認用コメント"} {
		if !strings.Contains(v.details.text, word) {
			t.Fatal("fresh response", word, v.details.text)
		}
	}
	send(v.list, 0x186, 15, 0)
	v.selectDetail()
	wait()
	if strings.Contains(v.details.text, "確認用コメント") {
		t.Fatal("previous comment")
	}
	send(v.detail, 0xb1, 1, 3)
	v.updateDetail(v.details.text+"追加", true)
	if send(v.detail, 0xb0, 0, 0) != 0x30001 {
		t.Fatal("selection")
	}
	v.updateDetail(v.details.text, false)
	send(v.detail, 0xb1, 0, 0)
	dir := os.Getenv("AI_ORG_DESKTOP_CAPTURE")
	var releaseDemo func()
	if dir != "" && os.Getenv("AI_ORG_CAPTURE_OWNER") == "1" {
		store, e := casestore.Open(root, v.data[15].Key)
		if e != nil {
			t.Fatal(e)
		}
		token, e := editing.New(store).Acquire("Codex 合成試験")
		if e != nil {
			t.Fatal(e)
		}
		defer store.Close()
		releaseDemo = func() {
			if e := editing.New(store).Release(token); e != nil {
				t.Fatal(e)
			}
		}
		v.refreshBoard(false)
		wait()
		if v.details.owner == nil {
			t.Fatal("missing owner")
		}
		v.startRecovery()
		setText(v.comment.field, "旧担当の終了を確認しました。")
	}
	demoResume := dir != "" && os.Getenv("AI_ORG_CAPTURE_RESUME") == "1"
	if demoResume {
		v.startPause()
		wait()
		v.startPause()
		if v.comment.request == "" {
			t.Fatal("unassigned direction")
		}
		setText(v.comment.field, "確認後に進めてください。")
	}
	for _, dpi := range []uintptr{96, 144} {
		old := v.font
		v.dpi = dpi
		v.makeFont()
		for _, hw := range []uintptr{v.title, v.refresh, v.list, v.notice, v.detail, v.comment.field, v.comment.button, v.pause.button, v.pause.hint, v.recovery.open, v.recovery.identity, v.recovery.confirm, v.actions.button, v.detailLabel, v.writeLabel, v.ownerLabel} {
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
		v.replaceRows(v.data)
		if demoResume {
			send(v.list, 0x197, send(v.list, 0x188, 0, 0), 0)
		} else {
			send(v.list, 0x197, 12, 0)
		}
		call("RedrawWindow", v.window, 0, 0, 0x185)
		if dir != "" && os.Getenv("AI_ORG_CAPTURE_DRAFT") == "1" && !v.writing() {
			v.beginComment()
			setText(v.comment.field, "確認したい点があります。")
		}
		if dir != "" {
			if v.details.owner != nil {
				send(v.detail, 0xb6, 0, 100)
			}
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
	if releaseDemo != nil {
		v.back(true)
		v.back(true)
		releaseDemo()
		v.refreshBoard(false)
		wait()
	}
	if demoResume {
		resumeID := v.comment.key
		v.saveComment()
		end := time.Now().Add(5 * time.Second)
		for v.comment.saving != nil {
			if time.Now().After(end) {
				t.Fatal("demo timeout")
			}
			v.step()
			time.Sleep(time.Millisecond)
		}
		store, err := casestore.Open(root, resumeID)
		if err != nil {
			t.Fatal(err)
		}
		observed, err := editing.New(store).Observe()
		store.Close()
		if err != nil || observed.State != "active" || observed.Direction != "確認後に進めてください。" {
			t.Fatal("unassigned direction missing")
		}
	}
	if v.writing() {
		v.back(true)
		v.back(true)
	}
	wait()
	if dir != "" {
		call("SetFocus", v.list)
	}
	key := func(k uintptr) { v.dispatch(&message{Window: call("GetFocus"), ID: 0x100, W: k}) }
	if dir != "" {
		key(9)
		if call("GetFocus") != v.detail {
			t.Fatal("details tab")
		}
		key(9)
		if call("GetFocus") != v.actions.button {
			t.Fatal("actions tab")
		}
		key(9)
		if call("GetFocus") != v.comment.button {
			t.Fatal("comment tab")
		}
		key(9)
		if call("GetFocus") != v.pause.button {
			t.Fatal("pause tab")
		}
		key(9)
		if call("GetFocus") != v.refresh {
			t.Fatal("tab", call("GetFocus"), v.refresh, v.list, v.detail)
		}
		key(9)
		if call("GetFocus") != v.list {
			t.Fatal("tab back")
		}
	}
	v.catalog.Cases = filepath.Join(root, "missing")
	key(13)
	wait()
	if !strings.Contains(read(), "確認して再度更新") || send(v.list, 0x18b, 0, 0) != 41 {
		t.Fatal(read())
	}

	selected := v.data[15].Key
	v.catalog.Cases = root
	if e := os.WriteFile(filepath.Join(root, v.data[1].Key, "STATUS.md"), []byte("状態: 完了"), 0600); e != nil {
		t.Fatal(e)
	}
	key(13)
	wait()
	if !strings.Contains(read(), "更新しました") || send(v.list, 0x188, 0, 0) != 14 || v.data[14].Key != selected {
		t.Fatal("recovery", read())
	}
	// Pump the real Windows timer without injecting a refresh command.
	focus := call("GetFocus")
	stamp := time.Now()
	v.next = stamp.Add(refreshInterval)
	if e := os.WriteFile(filepath.Join(root, selected, "STATUS.md"), []byte("状態: 未着手"), 0600); e != nil {
		t.Fatal(e)
	}
	for {
		if time.Since(stamp) > 6*time.Second {
			t.Fatal("no automatic update")
		}
		var msg message
		if call("PeekMessageW", uintptr(unsafe.Pointer(&msg)), v.window, 0x113, 0x113, 1) != 0 {
			v.dispatch(&msg)
		}
		pos := send(v.list, 0x188, 0, 0)
		if pos >= uintptr(len(v.data)) || v.data[pos].Key != selected {
			t.Fatal("selection")
		}
		if v.data[pos].Label == "開始待ち" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if time.Since(stamp) < refreshInterval || call("GetFocus") != focus {
		t.Fatal("early timer or focus moved")
	}
	t.Log("automatic refresh", time.Since(stamp))
	slow := make(chan boardResult, 1)
	v.pending = slow
	for range 12 {
		send(v.window, 0x113, boardTimer, 0)
	}
	if v.pending != slow || v.again {
		t.Fatal("overlap")
	}
	for range 3 {
		key(13)
	}
	if v.pending != slow || !v.again {
		t.Fatal("manual retry")
	}
	send(v.list, 0x186, 12, 0)
	send(v.list, 0x197, 9, 0)
	topKey, selectedKey := v.data[9].Key, v.data[12].Key
	slow <- boardResult{rows: append([]catalog.BoardRow{{Key: "new", Title: "追加"}}, v.data...)}
	v.tick()
	if v.pending == nil || v.again || send(v.list, 0x188, 0, 0) != 13 || send(v.list, 0x18e, 0, 0) != 10 {
		t.Fatal("apply during wait")
	}
	wait()
	if v.data[send(v.list, 0x188, 0, 0)].Key != selectedKey || v.data[send(v.list, 0x18e, 0, 0)].Key != topKey {
		t.Fatal("anchor")
	}
	if dir == "" {
		send(v.window, 0x111, 105, 0)
		id := v.comment.key
		if id == "" {
			t.Fatal("missing key")
		}
		v.startPause()
		if v.pause.pending != nil {
			t.Fatal("draft pause")
		}
		setText(v.comment.field, "日本語😀\r\nコメント")
		key(27)
		send(v.window, 0x10, 0, 0)
		if !v.writing() || v.commentText() == "" {
			t.Fatal("draft lost")
		}
		setText(v.comment.field, "訂正したコメント")
		send(v.window, 0x111, 106|(0x300<<16), v.comment.field)
		if v.comment.discard {
			t.Fatal("discard armed")
		}
		v.catalog.Cases = filepath.Join(root, "missing")
		save := func() {
			send(v.window, 0x111, 105, 0)
			send(v.window, 0x111, 105, 0)
			key(27)
			deadline := time.Now().Add(5 * time.Second)
			for v.comment.saving != nil {
				if time.Now().After(deadline) {
					t.Fatal("save timeout")
				}
				v.step()
				time.Sleep(time.Millisecond)
			}
		}
		save()
		if !v.writing() || v.commentText() != "訂正したコメント" {
			t.Fatal("retry")
		}
		v.catalog.Cases = root
		save()
		wait()
		if v.writing() || strings.Count(v.details.text, "訂正したコメント") != 1 || v.details.key != id {
			t.Fatal("wrong target", v.details.text)
		}
		v.beginComment()
		setText(v.comment.field, "未保存")
		v.back(true)
		v.back(true)
		if v.writing() || v.commentText() != "" {
			t.Fatal("discard")
		}
		wait()
	}
	if dir == "" {
		i := send(v.list, 0x188, 0, 0)
		id := v.data[i].Key
		s, e := casestore.Open(root, id)
		if e != nil {
			t.Fatal(e)
		}
		defer s.Close()
		manager := editing.New(s)
		token, e := manager.Acquire("Codex synthetic")
		if e != nil {
			t.Fatal(e)
		}
		stale := make(chan boardResult, 1)
		stale <- boardResult{}
		v.pending = stale
		send(v.window, 0x111, 107, v.pause.button)
		pending := v.pause.pending
		send(v.window, 0x111, 107, v.pause.button)
		key(27)
		if pending == nil || v.pause.pending != pending || call("IsWindow", v.window) == 0 {
			t.Fatal("pause guard")
		}
		wait()
		st, e := manager.Observe()
		if e != nil || st.Phase != "pending" || st.RequestID == nil || st.Owner == nil {
			t.Fatal("pending", e)
		}
		if v.data[send(v.list, 0x188, 0, 0)].Label != "停止要求中" {
			t.Fatal("pause label")
		}
		v.startPause()
		if v.writing() {
			t.Fatal("early resume")
		}
		if _, e = manager.AcknowledgePause(token, *st.RequestID); e != nil {
			t.Fatal(e)
		}
		v.refreshBoard(false)
		wait()
		if v.data[send(v.list, 0x188, 0, 0)].Label != "停止中" {
			t.Fatal("ack label")
		}
		v.startPause()
		if !v.writing() || v.comment.request != *st.RequestID {
			t.Fatal("request not captured")
		}
		checkResume(t, &v, manager, token, *st.RequestID, wait)
		checkRecovery(t, &v, manager, token, wait)
		send(v.list, 0x186, 0, 0)
		v.selectDetail()
		v.startPause()
		if v.pause.pending != nil {
			t.Fatal("group")
		}
	}
	v.pending = make(chan boardResult, 1)
	key(27)
	if call("IsWindow", v.window) != 0 {
		t.Fatal("escape")
	}
}
func checkResume(t *testing.T, v *view, m *editing.Manager, token, first string, wait func()) {
	t.Helper()
	save := func() {
		v.saveComment()
		end := time.Now().Add(5 * time.Second)
		for v.comment.saving != nil {
			if time.Now().After(end) {
				t.Fatal("resume timeout")
			}
			v.step()
			time.Sleep(time.Millisecond)
		}
	}
	setText(v.comment.field, "古い方針")
	if _, e := m.Resume(first, "元の方針"); e != nil {
		t.Fatal(e)
	}
	if _, e := m.RequestPause(); e != nil {
		t.Fatal(e)
	}
	next, e := m.Observe()
	if e != nil || next.RequestID == nil {
		t.Fatal(e)
	}
	if _, e = m.AcknowledgePause(token, *next.RequestID); e != nil {
		t.Fatal(e)
	}
	save()
	st, e := m.Observe()
	if e != nil || st.Phase != "acknowledged" || st.Direction != "元の方針" || v.commentText() != "古い方針" {
		t.Fatal("stale request")
	}
	v.back(true)
	v.back(true)
	v.refreshBoard(false)
	wait()
	v.startPause()
	if v.comment.request != *next.RequestID {
		t.Fatal("new request")
	}
	save()
	wait()
	st, e = m.Observe()
	if e != nil || st.State != "active" || !st.Needs || st.Direction != "元の方針" {
		t.Fatal("inherit")
	}
	if _, e = m.RequestPause(); e != nil {
		t.Fatal(e)
	}
	current, e := m.Observe()
	if e != nil || current.RequestID == nil {
		t.Fatal(e)
	}
	if _, e = m.AcknowledgePause(token, *current.RequestID); e != nil {
		t.Fatal(e)
	}
	v.refreshBoard(false)
	wait()
	v.startPause()
	setText(v.comment.field, "新しい方針")
	save()
	wait()
	st, e = m.Observe()
	if e != nil || st.State != "active" || !st.Needs || st.Direction != "新しい方針" {
		t.Fatal("direction")
	}
}
