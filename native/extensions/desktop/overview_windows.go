package desktop

import (
	"strings"
	"time"
)

const (
	overviewInterval = 15 * time.Second
	overviewHint     = "一覧で案件を選ぶと詳細に変わり、■の行を選ぶとこの進捗に戻ります。\r\n\r\n"
)

// overviewState is the report shown while no case is selected.
type overviewState struct {
	read    func() string
	text    string
	pending <-chan string
	next    time.Time
}

func (v *view) unselected() string {
	switch {
	case v.overview.read == nil:
		return chooseCase
	case v.overview.text == "":
		return overviewHint + "進捗を集計しています…"
	}
	return v.overview.text
}

func (v *view) nameDetail() {
	name := "案件の詳細"
	if v.details.key == "" && v.overview.read != nil {
		name = "全体の進捗（自動で更新）"
	}
	setText(v.detailLabel, name)
	v.access.name(v.detail, name)
}

// stepOverview keeps one outstanding read and only while the report is in view.
func (v *view) stepOverview() {
	o := &v.overview
	if o.read == nil {
		return
	}
	if o.pending == nil {
		if v.details.key == "" && !time.Now().Before(o.next) && call("IsIconic", v.window) == 0 {
			ch := make(chan string, 1)
			o.pending = ch
			go func(read func() string) { ch <- read() }(o.read)
		}
		return
	}
	select {
	case text := <-o.pending:
		o.pending = nil
		o.next = time.Now().Add(overviewInterval)
		text = overviewHint + strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\n", "\r\n")
		if text != o.text {
			o.text = text
			if v.details.key == "" {
				v.updateDetail(text, true)
			}
		}
	default:
	}
}
