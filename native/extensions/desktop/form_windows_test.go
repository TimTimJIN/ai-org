package desktop

import (
	"ai-org/native/internal/catalog"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func TestFormSources(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "draft.json")
	for _, data := range []string{"{}", strings.Repeat("x", 200001), `{"title":"a","title":"b","objective":"x"}`} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := loadInput(path); err == nil {
			t.Fatal("invalid accepted")
		}
	}
	if _, err := loadInput(dir); err == nil {
		t.Fatal("folder")
	}
	if err := os.WriteFile(path, []byte("\xef\xbb\xbf"+formJSON), 0600); err != nil {
		t.Fatal(err)
	}
	if d, e := loadInput(path); e != nil || d.fields["title"] != "計画" || d.id != "" {
		t.Fatal(d, e)
	}
	for _, s := range []string{" ", "\xff", "a\x00b", strings.Repeat("字", 12001)} {
		if _, e := replyInput(s); e == nil {
			t.Fatal("invalid reply")
		}
	}
	if d, e := replyInput("## **調査**\r\n本文"); e != nil || d.fields["title"] != "調査" || d.fields["objective"] != "## **調査**\r\n本文" {
		t.Fatal(d, e)
	}
	if d, e := replyInput("###\n残す"); e != nil || d.fields["title"] != "Claudeからの依頼" {
		t.Fatal(d, e)
	}
	if d, e := replyInput(strings.Repeat("🌸", 101)); e != nil || len([]rune(d.fields["title"])) != 100 {
		t.Fatal(d, e)
	}
	if validUTF16([]uint16{0xd800}, "�") {
		t.Fatal("invalid surrogate")
	}
}

const formJSON = `{"title":"計画","objective":"調査する"}`

func TestFormBounds(t *testing.T) {
	for _, n := range []int{100, 101} {
		if _, e := catalog.ParseDraft([]byte(`{"title":"` + strings.Repeat("界", n) + `","objective":"確認"}`)); (e == nil) != (n == 100) {
			t.Fatal(n, e)
		}
	}
	for _, n := range []int{12000, 12001} {
		_, e := replyInput(strings.Repeat("界", n))
		if (e == nil) != (n == 12000) {
			t.Fatal(n, e)
		}
	}
	for _, n := range []int{200000, 200001} {
		_, e := catalog.ParseDraft([]byte(formJSON + strings.Repeat(" ", n-len(formJSON))))
		if (e == nil) != (n == 200000) {
			t.Fatal(n, e)
		}
	}
}
func TestFormInbox(t *testing.T) {
	root := t.TempDir()
	c := catalog.Catalog{Cases: filepath.Join(root, "cases")}
	if e := os.Mkdir(c.Cases, 0700); e != nil {
		t.Fatal(e)
	}
	id, err := c.Queue([]byte(formJSON))
	if err != nil {
		t.Fatal(err)
	}
	d, e := inboxInput(c, id)
	if e != nil || d.fields["title"] != "計画" {
		t.Fatal(e)
	}
	create := func(raw []byte) error {
		_, e := c.CreateFromInbox(id, raw, []byte(`{"title":"修正後","objective":"確認"}`), "claude-implements", false)
		return e
	}
	if e = create([]byte("different")); e == nil {
		t.Fatal("stale")
	}
	if e = create(d.original); e != nil {
		t.Fatal(e)
	}
	if e = create(d.original); !errors.Is(e, os.ErrExist) {
		t.Fatal("duplicate", e)
	}
	m, e := readMenu(c.Cases, "case-"+id)
	if e != nil || m.plan.Alternate || m.plan.Implementer != "Claude Code" {
		t.Fatal(m, e)
	}
	if len(c.PendingDrafts()) != 0 {
		t.Fatal("confirmed remains")
	}
}
func TestNewForm(t *testing.T) {
	const flag = "AI_ORG_FORM_STATION"
	if os.Getenv(flag) == "" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestNewForm$", "-test.v", "-test.timeout=30s")
		cmd.Env = append(os.Environ(), flag+"=1")
		out, e := cmd.CombinedOutput()
		if e != nil || !strings.Contains(string(out), "--- PASS: TestNewForm") {
			t.Fatalf("%v\n%s", e, out)
		}
		return
	}
	runtime.LockOSThread()
	station := call("CreateWindowStationW", 0, 0, 0x37f, 0)
	if station == 0 || call("SetProcessWindowStation", station) == 0 {
		t.Fatal("station")
	}
	name := wide("form")
	desk := call("CreateDesktopW", uintptr(unsafe.Pointer(name)), 0, 0, 0, 0x1ff, 0)
	runtime.KeepAlive(name)
	if desk == 0 || call("SetThreadDesktop", desk) == 0 {
		t.Fatal("desktop")
	}
	v, root, wait := openCase(t)
	defer v.close()
	id, e := v.catalog.Queue([]byte(formJSON))
	if e != nil {
		t.Fatal(e)
	}
	in, e := inboxInput(v.catalog, id)
	if e != nil {
		t.Fatal(e)
	}
	if err := v.setClipboard("## 受け取った回答\r\n確認"); err != nil {
		t.Fatal(err)
	}

	for n := 0; n < 3; n++ {
		var problem string
		cb := syscall.NewCallback(func(hwnd, msg, timer, tick uintptr) uintptr {
			call("KillTimer", hwnd, timer)
			value, ok := forms.Load(formThread())
			if !ok {
				problem = "missing form"
				return 0
			}
			f := value.(*caseForm)
			switch n {
			case 0:
				send(f.hwnd, 0x111, 2, 0)
				return 0
			case 1:
				f.handle(1)
				if f.created != "" {
					problem = "empty saved"
				}
				f.handle(importReply)
				if !f.isClaude() || textOf(f.title) != "受け取った回答" {
					problem = "clipboard"
				}
				f.handle(1)
			case 2:
				for _, k := range []uintptr{0x28, 13} {
					call("PostMessageW", f.hwnd, 0x100, k, 0)
				}
				stop := time.AfterFunc(3*time.Second, func() { call("PostMessageW", f.hwnd, 0x1f, 0, 0) })
				f.handle(importInbox)
				stop.Stop()
				if f.input.id != in.id {
					problem = "inbox selection failed"
					call("EndDialog", f.hwnd, 3)
					return 0
				}
				f.ask = func(string) bool { return false }
				f.handle(importReply)
				if f.input.id != id || textOf(f.title) != "計画" || f.isClaude() {
					problem = "cancelled replacement lost fields"
				}
				f.handle(2)
				if call("IsWindow", f.hwnd) == 0 {
					problem = "closed despite cancellation"
					return 0
				}
				setText(f.title, "編集した計画")
				send(f.alternate, 0xf1, 0, 0)
				f.handle(createCopy)
			}
			if f.created == "" {
				problem = "not saved: " + textOf(f.notice)
				call("EndDialog", f.hwnd, 3)
			}
			return 0
		})
		call("SetTimer", v.window, 853, 180, cb)
		v.newCase()
		if problem != "" {
			t.Fatal(n, problem)
		}
		wait()
		if matches, err := filepath.Glob(filepath.Join(root, "case-*")); err != nil || len(matches) != n+1 {
			t.Fatal(n, len(v.data), textOf(v.notice))
		}
	}
	key := "case-" + id
	v.created = "missing"
	v.replaceRows(v.data)
	if v.actionKey() != key || v.created != "" {
		t.Fatal("lost selection")
	}
	v.created = "pending"
	v.command(v.window, 102|(1<<16), v.list)
	if v.created != "" {
		t.Fatal("overrides manual selection")
	}
	m, e := readMenu(root, key)
	if e != nil || m.plan.Alternate || m.plan.Implementer != "Codex" || v.actionKey() != key {
		t.Fatal(m, e, v.actionKey())
	}
	d, e := clipboardReply(v.window)
	if e != nil || !strings.Contains(d.fields["objective"], key) {
		t.Fatal("instruction", e)
	}
}
