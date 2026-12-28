package desktop

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/catalog"
	"encoding/json"
	"errors"
	"io"
	"os"
	"runtime"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"
)

type formInput struct {
	fields   map[string]string
	id       string
	original []byte
}

func replyInput(text string) (formInput, error) {
	var draft formInput
	if !utf8.ValidString(text) || strings.TrimSpace(text) == "" {
		return draft, errors.New("Claude の回答をコピーしてから選んでください。")
	}
	if utf8.RuneCountInString(text) > 12000 {
		return draft, errors.New("回答のうち12,000文字以内を選んでコピーしてください。")
	}
	title := strings.TrimSpace(text)
	if n := strings.IndexAny(title, "\r\n\v\f\x1c\x1d\x1e\u0085\u2028\u2029"); n >= 0 {
		title = title[:n]
	}
	title = strings.TrimLeftFunc(title, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune("#>*", r) })
	runes := []rune(strings.Trim(title, "* \x60"))
	title = string(runes[:min(len(runes), 100)])
	if title == "" {
		title = "Claudeからの依頼"
	}
	b, err := json.Marshal(map[string]string{"title": title, "objective": text})
	if err != nil {
		return draft, err
	}
	draft.fields, err = catalog.ParseDraft(b)
	return draft, err
}

func loadInput(path string) (formInput, error) {
	var draft formInput
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return draft, errors.New("通常の JSON ファイルを選んでください。")
	}
	f, err := os.Open(path)
	if err != nil {
		return draft, err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !actual.Mode().IsRegular() || !os.SameFile(info, actual) {
		return draft, errors.New("ファイルを選び直してください。")
	}
	b, err := io.ReadAll(io.LimitReader(f, casestore.MaxBytes+1))
	if err != nil {
		return draft, err
	}
	draft.fields, err = catalog.ParseDraft(b)
	return draft, err
}

func inboxInput(c catalog.Catalog, id string) (formInput, error) {
	draft := formInput{id: id}
	raw, err := casestore.ReadDraft(c.Cases, id)
	if err != nil {
		return draft, err
	}
	draft.original = raw
	draft.fields, err = catalog.ParseDraft(raw)
	return draft, err
}

// OPENFILENAMEW. Keep the current directory unchanged and never create a file.
type fileChoice struct {
	size                           uint32
	owner, instance                uintptr
	filter, custom                 *uint16
	capacity, index                uint32
	file                           *uint16
	limit                          uint32
	fileTitle                      *uint16
	titleLimit                     uint32
	directory, title               *uint16
	flags                          uint32
	offset, ext                    uint16
	suffix                         *uint16
	data, hook, template, reserved uintptr
	unused, extra                  uint32
}

func chooseJSON(owner uintptr) (string, error) {
	buf := make([]uint16, 32768)
	filter := utf16.Encode([]rune("JSON\x00*.json\x00すべてのファイル\x00*.*\x00\x00"))
	o := fileChoice{owner: owner, filter: &filter[0], file: &buf[0], limit: uint32(len(buf)), title: wide("案件の下書きを選択"), flags: 0x80000 | 0x1000 | 0x800 | 8 | 4}
	o.size = uint32(unsafe.Sizeof(o))
	dll := syscall.NewLazyDLL("comdlg32.dll")
	ok, _, _ := dll.NewProc("GetOpenFileNameW").Call(uintptr(unsafe.Pointer(&o)))
	runtime.KeepAlive(o)
	if ok == 0 {
		if n, _, _ := dll.NewProc("CommDlgExtendedError").Call(); n != 0 {
			return "", errors.New("ファイルを選択できません。もう一度お試しください。")
		}
		return "", nil
	}
	return syscall.UTF16ToString(buf), nil
}

func clipboardReply(owner uintptr) (formInput, error) {
	var empty formInput
	bad := errors.New("Claude の回答を12,000文字以内でコピーしてから選んでください。")
	if call("OpenClipboard", owner) == 0 {
		return empty, bad
	}
	defer call("CloseClipboard")
	h := call("GetClipboardData", 13)
	if h == 0 {
		return empty, bad
	}
	n, _, _ := kernel.NewProc("GlobalSize").Call(h)
	if n < 2 {
		return empty, bad
	}
	src, _, _ := kernel.NewProc("GlobalLock").Call(h)
	if src == 0 {
		return empty, bad
	}
	defer kernel.NewProc("GlobalUnlock").Call(h)
	b := make([]uint16, min(n/2, 24001))
	kernel.NewProc("RtlMoveMemory").Call(uintptr(unsafe.Pointer(&b[0])), src, uintptr(len(b)*2))
	for i, v := range b {
		if v == 0 {
			s := syscall.UTF16ToString(b[:i])
			if !validUTF16(b[:i], s) {
				return empty, bad
			}
			return replyInput(s)
		}
	}
	return empty, bad
}

func validUTF16(raw []uint16, s string) bool {
	encoded := utf16.Encode([]rune(s))
	if len(encoded) != len(raw) {
		return false
	}
	for i, x := range raw {
		if encoded[i] != x {
			return false
		}
	}
	return true
}
