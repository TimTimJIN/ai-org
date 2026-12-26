package desktop

import (
	"ai-org/native/internal/catalog"
	"time"
)

const (
	boardTimer      = 201
	pollMillis      = 75
	refreshInterval = 1500 * time.Millisecond
)

type boardResult struct {
	rows     []catalog.BoardRow
	warnings []string
	err      error
}

// The worker receives only a catalog value and a buffered result channel.
// Window handles and controls stay on the UI thread even during shutdown.
func (v *view) refreshBoard(manual bool) {
	if v.pending != nil {
		if manual {
			v.again = true
			setText(v.notice, "更新中です。読み込み後にもう一度確認します。")
		}
		return
	}
	ch := make(chan boardResult, 1)
	v.pending = ch
	v.next = time.Now().Add(refreshInterval)
	if manual {
		setText(v.notice, "一覧を更新しています…")
	}
	go func(c catalog.Catalog) {
		rows, warnings, err := c.Board()
		ch <- boardResult{rows, warnings, err}
	}(v.catalog)
}

func (v *view) tick() {
	if v.pending == nil {
		if !time.Now().Before(v.next) && call("IsIconic", v.window) == 0 {
			v.refreshBoard(false)
		}
		return
	}
	if call("GetCapture") == v.list {
		return
	}
	select {
	case r := <-v.pending:
		v.apply(r)
	default:
	}
}
func (v *view) apply(r boardResult) {
	v.pending = nil
	if v.pause.invalidate {
		v.pause.invalidate = false
		v.again = false
		v.refreshBoard(false)
		return
	}
	v.display(r.rows, r.warnings, r.err)
	if v.again {
		v.again = false
		v.refreshBoard(true)
	} else if !time.Now().Before(v.next) {
		// Keep a slow store from causing uninterrupted directory scans.
		v.next = time.Now().Add(refreshInterval)
	}
}
func (v *view) step() {
	if v.pause.pending != nil {
		v.finishPause()
		return
	}
	if v.writing() {
		v.finishSave()
		return
	}
	v.tick()
	v.finishDetail()
	v.stepOverview()
}
func (v *view) timer(w uintptr) {
	if w == boardTimer {
		v.step()
	}
}
