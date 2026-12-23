package desktop

import (
	"ai-org/native/internal/editing"
	"testing"
	"time"
)

func checkRecovery(t *testing.T, v *view, m *editing.Manager, token string, wait func()) {
	t.Helper()
	save := func() {
		v.saveComment()
		end := time.Now().Add(5 * time.Second)
		for v.comment.saving != nil {
			if time.Now().After(end) {
				t.Fatal("timeout")
			}
			v.step()
			time.Sleep(time.Millisecond)
		}
	}
	v.startRecovery()
	if v.recovery.claim == "" {
		t.Fatal("missing target")
	}
	send(v.recovery.confirm, 0xf1, 1, 0)
	save()
	if !v.writing() {
		t.Fatal("empty reason")
	}
	send(v.recovery.confirm, 0xf1, 0, 0)
	setText(v.comment.field, "確認済み")
	save()
	if !v.writing() {
		t.Fatal("unchecked")
	}
	if e := m.Release(token); e != nil {
		t.Fatal(e)
	}
	if _, e := m.Acquire("Codex replacement"); e != nil {
		t.Fatal(e)
	}
	send(v.recovery.confirm, 0xf1, 1, 0)
	save()
	if !v.writing() || send(v.recovery.confirm, 0xf0, 0, 0) != 0 {
		t.Fatal("stale")
	}
	o, e := m.InspectOwner()
	if e != nil || o == nil || o.Agent != "Codex replacement" {
		t.Fatal("wrong target")
	}
	v.back(true)
	v.back(true)
	wait()
	if _, e = m.RequestPause(); e != nil {
		t.Fatal(e)
	}
	v.refreshBoard(false)
	wait()
	send(v.window, 0x111, 109, v.recovery.open)
	if v.recovery.claim != o.Claim {
		t.Fatal("wrong owner")
	}
	setText(v.comment.field, "合成試験の担当停止を確認")
	send(v.recovery.confirm, 0xf1, 1, 0)
	save()
	wait()
	st, e := m.Observe()
	if e != nil || st.Owner != nil || st.Phase != "unassigned" || v.writing() {
		t.Fatal("recovery")
	}
	h, e := m.History()
	if e != nil || len(h.Recoveries) != 1 {
		t.Fatal("audit")
	}
}
