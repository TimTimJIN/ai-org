package desktop

import (
	"ai-org/native/internal/catalog"
	"ai-org/native/internal/editing"
	"fmt"
	"strings"
	"unsafe"
)

const chooseCase = "一覧から案件を選ぶと、ここに詳細が表示されます。"

type detailResult struct {
	key, text, request string
	owner              *editing.RecoveryTarget
}
type detailState struct {
	key, text, request string
	owner              *editing.RecoveryTarget
	pending            <-chan detailResult
	repeat             bool
}

func detailText(c catalog.Catalog, key string) string {
	d, err := c.Details(key)
	if err != nil {
		return "詳細を取得できません。案件の記録を確認して更新してください。"
	}
	t := d["task"].(catalog.Record)
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\n進捗\n%s\n\n目的\n%s\n\n完了条件\n%s", t["title"], d["status"], t["objective"], t["acceptance"])
	for _, r := range d["comments"].([]catalog.Record) {
		fmt.Fprintf(&b, "\n\nコメント（%s）\n%s", r["application"], r["message"])
	}
	if len(d["warnings"].([]string)) > 0 {
		b.WriteString("\n\n反映状況を確認できないコメントがあります。")
	}
	return strings.ReplaceAll(strings.ReplaceAll(b.String(), "\r\n", "\n"), "\n", "\r\n")
}

// Keep a single outstanding read. On a new selection hide the previous
// case immediately and never apply a response for a different case.
func (v *view) selectDetail() {
	defer v.showPause()
	var key string
	if i := send(v.list, 0x188, 0, 0); i < uintptr(len(v.data)) && v.data[i].Parent != "" {
		key = v.data[i].Key
	}
	d := &v.details
	if d.key != key {
		d.owner = nil
		d.key = key
		d.text = ""
		d.request = ""
		if key == "" {
			setText(v.detail, v.unselected())
		} else {
			setText(v.detail, "詳細を読み込んでいます…")
		}
		v.nameDetail()
	}
	if d.pending != nil {
		d.repeat = true
		return
	}
	if key == "" {
		return
	}
	ch := make(chan detailResult, 1)
	d.pending = ch
	go func(c catalog.Catalog, stopped bool) {
		result := detailResult{key: key, text: detailText(c, key)}
		summary, owner := ownerDetails(c.Cases, key)
		result.owner = owner
		result.text += "\r\n\r\n担当の詳細\r\n" + planText(c.Cases, key) + "\r\n" + summary
		if stopped {
			result.request = resumable(c.Cases, key)
		}
		ch <- result
	}(v.catalog, v.stoppedSelection())
}
func (v *view) finishDetail() {
	d := &v.details
	select {
	case result := <-d.pending:
		d.pending = nil
		if result.key == d.key {
			d.owner = result.owner
			d.request = result.request
			v.showPause()
		}
		if result.key == d.key && result.text != d.text {
			v.updateDetail(result.text, d.text != "")
			d.text = result.text
		}
		if d.repeat {
			d.repeat = false
			v.selectDetail()
		}
	default:
	}
}
func (v *view) updateDetail(text string, preserve bool) {
	if !preserve {
		setText(v.detail, text)
		return
	}
	var a, b uint32
	send(v.detail, 0xb0, uintptr(unsafe.Pointer(&a)), uintptr(unsafe.Pointer(&b)))
	line := send(v.detail, 0xce, 0, 0)
	send(v.detail, 0xb, 0, 0)
	setText(v.detail, text)
	send(v.detail, 0xb1, uintptr(a), uintptr(b))
	send(v.detail, 0xb6, 0, line-send(v.detail, 0xce, 0, 0))
	send(v.detail, 0xb, 1, 0)
	call("InvalidateRect", v.detail, 0, 1)
}
