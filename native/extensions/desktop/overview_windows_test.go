package desktop

import (
	"ai-org/native/internal/catalog"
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

func TestOverview(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	root := t.TempDir()
	id := "case-" + strings.Repeat("0", 32)
	if err := os.Mkdir(filepath.Join(root, id), 0700); err != nil {
		t.Fatal(err)
	}
	task := fmt.Sprintf(`{"schema_version":1,"title":"例","objective":"目的の文","acceptance":"a","created_at":"1","id":%q}`, id)
	if err := os.WriteFile(filepath.Join(root, id, "TASK.json"), []byte(task), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, id, "STATUS.md"), []byte("状態: 進行中"), 0600); err != nil {
		t.Fatal(err)
	}
	reads := 0
	report := strings.Repeat("行\n", 200)
	v := view{catalog: catalog.Catalog{Cases: root}, overview: overviewState{read: func() string { reads++; return fmt.Sprint(report, reads) }}}
	defer v.close()
	if err := v.open(); err != nil {
		t.Fatal(err)
	}
	text := func(h uintptr) string {
		b := make([]uint16, 4096)
		call("GetWindowTextW", h, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
		return syscall.UTF16ToString(b)
	}
	until := func(what string, done func() bool) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); !done(); time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal(what, text(v.detail))
			}
			send(v.window, 0x113, boardTimer, 0)
		}
	}
	idle := func() bool { return v.pending == nil && v.details.pending == nil }
	if !strings.Contains(text(v.detail), "集計しています") || !strings.Contains(text(v.detailLabel), "全体の進捗") {
		t.Fatal(text(v.detail), text(v.detailLabel))
	}
	until("first", func() bool { return idle() && strings.HasSuffix(text(v.detail), "\r\n1") })
	send(v.detail, 0xb6, 0, 50) // The reader scrolls down.
	line := send(v.detail, 0xce, 0, 0)
	v.overview.next = time.Time{}
	until("second", func() bool { return strings.HasSuffix(text(v.detail), "\r\n2") })
	if line == 0 || send(v.detail, 0xce, 0, 0) != line {
		t.Fatal("scroll position lost", line)
	}
	send(v.list, 0x186, 1, 0)
	v.selectDetail()
	until("case", func() bool { return idle() && strings.Contains(text(v.detail), "目的の文") })
	if text(v.detailLabel) != "案件の詳細" {
		t.Fatal(text(v.detailLabel))
	}
	v.overview.next = time.Time{}
	send(v.window, 0x113, boardTimer, 0)
	if v.overview.pending != nil || reads != 2 {
		t.Fatal("read while a case is shown")
	}
	send(v.list, 0x186, 0, 0)
	v.selectDetail()
	if !strings.Contains(text(v.detail), "行\r\n") || !strings.Contains(text(v.detailLabel), "全体の進捗") {
		t.Fatal("overview did not return", text(v.detail))
	}
}
