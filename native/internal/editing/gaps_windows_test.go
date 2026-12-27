//go:build windows

package editing

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"unsafe"

	"ai-org/native/internal/casestore"
)

// These close gaps that changing one decision at a time had shown.

// tight has no spare capacity, so a read past the end is a panic and not old memory.
func tight(s string) []byte { return slices.Clip([]byte(s)) }

func TestLegacyText(t *testing.T) {
	for in, want := range map[string]string{
		`"\"0000"`:             `"\"0000"`, // A quote, not an escaped NUL.
		`"\u0000"`:             `"\u0000z"`,
		`"\ue000"`:             `"\ue000"`,
		`"\ud800\udc00"`:       `"\ud800\udc00"`,
		`"\ud800\ue000"`:       `"\u0000sd800\ue000"`,
		`"\ud800xudc00"`:       `"\u0000sd800xudc00"`,
		`"\ud800\ud83d\ude00"`: `"\u0000sd800\ud83d\ude00"`, // The second half may start a pair.
		`"\\ud800"`:            `"\\ud800"`,                 // An escaped backslash.
		`"\udc00\udc00"`:       `"\u0000sdc00\u0000sdc00"`,
		`"\uzzzz"`:             `"\uzzzz"`,
		`"\u12`:                `"\u12`,
		`"\`:                   `"\`,
		`\u0000`:               `\u0000`, // Outside a string.
		`[NaN,-Infinity]`:      `["\u0000fNaN","\u0000f-Infinity"]`,
		`["NaN",-1]`:           `["NaN",-1]`,
	} {
		if got := string(protect(tight(in))); got != want {
			t.Errorf("protect %s: %s", in, got)
		}
	}
	for _, bad := range []string{`"\uzzzz"`, `"\u12`, `"\`, `\u0000`, `NaN2`} {
		if _, f := decodeRecord(tight(bad)); f == nil {
			t.Error("accepted", bad)
		}
	}
	for in, want := range map[string]string{
		`"\u0000fNaN"`: `NaN`, `"\u0000f-Infinity"`: `-Infinity`,
		`"\u0000fother"`: `"\u0000fother"`, `"\u0000fNaN`: `"\u0000fNaN`,
		`"\u0000z"`: `"\u0000"`, `"\u0000s"`: `"\u0000s"`, `"\`: `"\`, `"a\nb"`: `"a\nb"`,
	} {
		if got, lone := restore(tight(in)); lone || string(got) != want {
			t.Errorf("restore %s: %s %v", in, got, lone)
		}
	}
	for in, want := range map[string]string{
		`"\u0000sd800"`: `"\ud800"`, `"\u0000sdfff"`: `"\udfff"`, `"\u0000sd7ff"`: "", `"\u0000se000"`: "", `"\u0000szzzz"`: "",
	} {
		if got, lone := restore(tight(in)); !lone || string(got) != want {
			t.Errorf("restore %s: %s %v", in, got, lone)
		}
	}
	// Numbers as Python writes them.
	for in, want := range map[string]string{
		"1e999": "Infinity", "-1e999": "-Infinity", "NaN": "NaN", "1e16": "1e+16", "1e15": "1000000000000000.0", "-1e16": "-1e+16",
		"0.0001": "0.0001", "0.00001": "1e-05", "0.0": "0.0", "-0": "0", "1.50": "1.5", "12345678901234567890": "12345678901234567890",
	} {
		v, f := decodeRecord([]byte(in))
		if f != nil {
			t.Error(in, f)
			continue
		}
		raw, err := json.Marshal(v)
		if got, lone := restore(raw); err != nil || lone || string(got) != want {
			t.Errorf("%s: %s %v", in, got, err)
		}
	}
}

func TestAcquireSaved(t *testing.T) {
	m, _ := fixture(t)
	failed, saved := errors.New("not saved"), ""
	if token, err := m.AcquireSaved("Codex", func(string) error { return failed }); !errors.Is(err, failed) || token != "" {
		t.Error("claimed without saving", err)
	}
	if target, err := m.InspectOwner(); target != nil || err != nil {
		t.Error("a claim was left", target, err)
	}
	token, err := m.AcquireSaved("Codex", func(s string) error { saved = s; return nil })
	if err != nil || token == "" || token != saved {
		t.Fatal(err, token == saved)
	}
	must(m.Verify(saved))
}

func TestReadOnlyStatus(t *testing.T) {
	m, base := fixture(t)
	token, err := m.Acquire("holder")
	if err != nil {
		t.Fatal(err)
	}
	want, err := m.Status(token)
	if err != nil {
		t.Fatal(err)
	}
	gate := filepath.Join(base, testID, ".editing", "gate")
	must(os.Chmod(gate, 0400)) // Opening it for writing is now denied.
	defer os.Chmod(gate, 0600)
	if _, err = m.Status(token); !errors.Is(err, fs.ErrPermission) {
		t.Fatal("gate still writable", err)
	}
	if s, err := m.ReadOnlyStatus(token); err != nil || !reflect.DeepEqual(s, want) || !s.Mine {
		t.Error("view", s, err)
	}
	if s, err := m.ReadOnlyStatus("other"); err != nil || s.Mine || s.Owner == nil {
		t.Error("other", s, err)
	}
	if _, err = m.Acquire("second"); err == nil {
		t.Error("a claim passed without the gate")
	}
	if err = m.WithWrite(token, func() error { t.Error("wrote without the gate"); return nil }); err == nil {
		t.Error("guard passed without the gate")
	}
	put(t, base, controlFile, "{")
	if s, err := m.ReadOnlyStatus(token); err == nil {
		t.Error("damaged", s)
	}
}

func TestGateAppearsDuringObservation(t *testing.T) {
	m, _ := fixture(t)
	count := 0
	var token string
	view, err := m.sharedStatus("", func(s *Status, tok string) error {
		count++
		if err := m.fillStatus(s, tok); err != nil {
			return err
		}
		if count == 2 {
			var e error
			token, e = m.Acquire("new holder")
			return e
		}
		return nil
	})
	if err != nil || count != 4 || view.Owner == nil || *view.Owner != "new holder" || view.Mine {
		t.Fatal(view, count, err)
	}
	must(m.Release(token))
}

func TestSharedStatusLifecycle(t *testing.T) {
	m, base := fixture(t)
	gate := filepath.Join(base, testID, ".editing", "gate")
	if s, err := m.sharedStatus("", m.fillStatus); err != nil || s.Owner != nil {
		t.Fatal(s, err)
	}
	if _, err := os.Stat(gate); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("created gate", err)
	}
	token, err := m.Acquire("holder")
	if err != nil {
		t.Fatal(err)
	}
	// Interrupt a synthetic two-file update. Neither a contested nor
	// a damaged snapshot may expose the previous holder as current.
	owner, err := m.store.Read(ownerFile)
	must(err)
	must(m.store.WithLock(func() error {
		must(m.store.Create(controlFile, []byte("{")))
		if s, e := m.sharedStatus(token, m.fillStatus); !errors.Is(e, casestore.ErrBusy) || s != (Status{Case: testID}) {
			t.Fatal(s, e)
		}
		return m.store.Remove(ownerFile)
	}))
	must(os.Chmod(gate, 0400))
	defer os.Chmod(gate, 0600)
	if s, e := m.ReadOnlyStatus(token); e == nil || s != (Status{Case: testID}) {
		t.Fatal("damaged", s, e)
	}
	must(os.Chmod(gate, 0600))
	must(m.store.WithLock(func() error {
		must(m.store.Remove(controlFile))
		return m.store.Create(ownerFile, owner)
	}))
	must(os.Chmod(gate, 0400))
	if s, e := m.ReadOnlyStatus(token); e != nil || !s.Mine {
		t.Fatal(s, e)
	}
	if e := m.Release(token); e == nil {
		t.Fatal("released without write access")
	}
	must(os.Chmod(gate, 0600))
	if e := m.Release(token); e != nil {
		t.Fatal(e)
	}
	if s, e := m.ReadOnlyStatus(token); e != nil || s.Owner != nil || s.Mine {
		t.Fatal(s, e)
	}
}

func TestStatusRecords(t *testing.T) {
	m, base := fixture(t)
	if s, err := m.Status(""); err != nil || s.RequestID != nil {
		t.Error("untouched", s, err)
	}
	put(t, base, controlFile, active)
	if s, err := m.Status(""); err != nil || s.RequestID == nil || *s.RequestID != reqA {
		t.Error("request", s, err)
	}
	for _, x := range []struct{ name, control, owner string }{{"control", "{", ""}, {"owner", active, "{"}} {
		put(t, base, controlFile, x.control)
		drop(base, ownerFile)
		if x.owner != "" {
			put(t, base, ownerFile, x.owner)
		}
		if s, err := m.Status("k"); err == nil {
			t.Error("damaged", x.name, s)
		}
		if s, err := m.Observe(); err == nil {
			t.Error("damaged", x.name, s)
		}
	}
	put(t, base, controlFile, active)
	drop(base, ownerFile)
	// The plan is a hint: when it cannot be read, the reason is shown and the rest stays.
	for why, text := range map[string]string{
		"200KB": strings.Repeat(" ", maxBytes+1), "JSONとして": "{", "形式・案件ID": roleText("other", "", "", "true"),
	} {
		put(t, base, rolesFile, text)
		if s, err := m.Status(""); err != nil || !strings.Contains(s.Turn, why) || s.State != "active" {
			t.Error(why, s.Turn, err)
		}
	}
	drop(base, rolesFile)
	must(os.Mkdir(recordPath(base, rolesFile), 0700))
	if s, err := m.Status(""); err != nil || !strings.Contains(s.Turn, "読み取れません") || strings.Contains(s.Turn, "JSONとして") {
		t.Error("a folder", s.Turn, err)
	}
}

func TestReasonsOfRefusal(t *testing.T) {
	m, base := fixture(t)
	put(t, base, controlFile, paused)
	put(t, base, ownerFile, holderOf("k", "c1"))
	wantValue(t, m.WithWrite("k", func() error { t.Error("wrote"); return nil }), "停止中")
	if _, err := m.Resume(reqA, "\xff"); err == nil || err.Error() != "unicode" && !strings.Contains(err.Error(), "文字コード") {
		t.Error("direction", err)
	}
	if got := readJSON(t, recordPath(base, controlFile)); got["state"] != "paused" || got["request_id"] != reqA || got["direction"] != "d" {
		t.Error("resumed", got)
	}
	put(t, base, controlFile, "{")
	if err := m.WithIdle(func(string) error { t.Error("not idle"); return nil }); err == nil || strings.Contains(err.Error(), "作業中") {
		t.Error("idle", err)
	}
	put(t, base, controlFile, active)
	put(t, base, ownerFile, "{")
	if _, err := m.Recover("", "a", "r"); err == nil || strings.Contains(err.Error(), "一致しません") {
		t.Error("recover", err)
	}
	put(t, base, ownerFile, holderOf("k", "c1"))
	_, err := m.Review("k", []string{"missing.txt"})
	wantValue(t, err, "案件内の通常ファイル")
}

// A recovery that would not fit in a record keeps the claim.
func TestRecoverTooLarge(t *testing.T) {
	m, base := fixture(t)
	put(t, base, ownerFile, strings.Replace(holderOf("k", "c1"), `"A"`, `"`+strings.Repeat("a", maxBytes-1000)+`"`, 1))
	_, err := m.Recover("c1", "a", strings.Repeat("r", 12000))
	wantValue(t, err, "200KB")
	must(m.Verify("k"))
	if files := recoveryFiles(t, base); len(files) != 0 {
		t.Error(files)
	}
}

// Another program holds the record open: nothing is reported as done.
func TestControlInUse(t *testing.T) {
	m, base := fixture(t)
	put(t, base, controlFile, active)
	path := recordPath(base, controlFile)
	name, err := syscall.UTF16PtrFromString(path)
	must(err)
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, 0, 0)
	must(err)
	view, err := m.RequestPause()
	must(syscall.CloseHandle(h))
	if err == nil || view != nil {
		t.Error("reported a pause that was not saved", string(view), err)
	}
	if got := readJSON(t, path); got["state"] != "active" {
		t.Error(got)
	}
	if _, err = m.RequestPause(); err != nil {
		t.Error("not repeatable", err)
	}
}

func TestReviewCopyUnreadable(t *testing.T) {
	m, base := fixture(t)
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	w, err := z.CreateRaw(&zip.FileHeader{Name: manifestName, Method: 99, CompressedSize64: 2, UncompressedSize64: 2})
	must(err)
	_, err = w.Write([]byte("{}"))
	must(err)
	must(z.Close())
	put(t, base, "reviews/"+reqA+".zip", b.String())
	_, _, err = m.ReviewNote(reqA, "a", "n")
	wantValue(t, err, "読み取れません")
}

func TestHistoryUnreadable(t *testing.T) {
	m, base := fixture(t)
	put(t, base, ".editing/recovery-"+reqA+".json", strings.Repeat(" ", maxBytes+1))
	put(t, base, ".editing/recovery-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb.json", `{"claim_id":"c1","previous_agent":"A","since":"s","operator":"o","reason":"r","created_at":"t"}`)
	h, err := m.History()
	if err != nil || len(h.Recoveries) != 1 || h.Recoveries[0].ClaimID != "c1" || len(h.Warnings) != 1 || strings.Contains(h.Warnings[0], "JSONとして") {
		t.Error("large record", h, err)
	}
	before := frozenFiles(t, base)
	must(os.WriteFile(filepath.Join(caseDir(base), "reviews"), []byte("x"), 0600))
	if h, err := m.History(); err == nil || h != nil {
		t.Error("a file in place of the folder", h, err)
	}
	must(os.Remove(filepath.Join(caseDir(base), "reviews")))
	if !maps.Equal(before, frozenFiles(t, base)) {
		t.Error("reading changed the case")
	}
}

// A saved recovery is reused only if every field is text, even where the claim's own field is empty.
func TestRecoveryFieldType(t *testing.T) {
	for _, value := range []any{nil, 5, "", "missing"} {
		m, base := fixture(t)
		put(t, base, ownerFile, strings.Replace(holderOf("k", "c1"), `"since":"s"`, `"since":""`, 1))
		decision := object{"claim_id": "c1", "previous_agent": "A", "since": "", "operator": "a", "reason": "r"}
		name := recoveryRecordName(decision)
		record := copyObj(decision)
		record["created_at"], record["since"] = "t", value
		if value == "missing" {
			delete(record, "since")
			record["other"] = "x"
		}
		raw, err := json.Marshal(record)
		must(err)
		put(t, base, ".editing/"+name, string(raw))
		_, err = m.Recover("c1", "a", "r")
		if value == "" {
			must(err)
			continue
		}
		wantValue(t, err, "一致しません")
		must(m.Verify("k"))
	}
}

// Another program holds a range of the file locked: it opens, but cannot be read.
func lockRange(t *testing.T, path string) func() {
	t.Helper()
	f, err := os.OpenFile(path, os.O_RDONLY, 0)
	must(err)
	var o syscall.Overlapped
	r, _, e := syscall.NewLazyDLL("kernel32.dll").NewProc("LockFileEx").Call(f.Fd(), 3, 0, 1, 0, uintptr(unsafe.Pointer(&o)))
	if r == 0 {
		t.Fatal(e)
	}
	return func() { must(f.Close()) }
}

func TestSourceUnreadable(t *testing.T) {
	m, base := fixture(t)
	put(t, base, ownerFile, holderOf("k", "c1"))
	put(t, base, "a.txt", "")
	id, err := m.Review("k", []string{"a.txt"})
	must(err)
	put(t, base, "b.txt", "text")
	free := lockRange(t, filepath.Join(caseDir(base), "b.txt"))
	if id, err := m.Review("k", []string{"b.txt"}); err == nil || id != "" || strings.Contains(err.Error(), "コピー中に") {
		t.Error("copied", id, err)
	}
	free()
	h, err := m.History()
	if err != nil || len(h.Copies) != 1 {
		t.Error("a partial copy was left", h, err)
	}
	free = lockRange(t, filepath.Join(caseDir(base), "a.txt"))
	_, changed, err := m.ReviewNote(id, "a", "n")
	free()
	if err != nil || changed != 1 {
		t.Error("unreadable file counted as unchanged", changed, err)
	}
}

func TestStableStatus(t *testing.T) {
	// The initial zero value must not count as a successful read.
	calls := 0
	got, err := stableStatus("", "", func(*Status, string) error { calls++; return nil })
	if err != nil || calls != 2 || got != (Status{}) {
		t.Fatalf("empty: %d %+v %v", calls, got, err)
	}

	for _, tc := range []struct {
		name, reads, want string
		err               error
	}{
		{"immediate", "aa", "a", nil},
		{"change", "abb", "b", nil},
		{"last pair", "abaa", "a", nil},
		{"unstable", "abab", "", casestore.ErrBusy},
		{"read failure", "a!", "", fs.ErrNotExist},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := 0
			got, err := stableStatus("case", "test", func(s *Status, token string) error {
				if n >= len(tc.reads) || token != "test" || *s != (Status{Case: "case"}) {
					t.Fatalf("unexpected read %d: %+v", n, *s)
				}
				state := tc.reads[n : n+1]
				n++
				if state == "!" {
					return fs.ErrNotExist
				}
				s.Owner = &state
				return nil
			})
			want := Status{Case: "case"}
			if tc.want != "" {
				want.Owner = &tc.want
			}
			if n != len(tc.reads) || !errors.Is(err, tc.err) || !reflect.DeepEqual(got, want) {
				t.Fatalf("reads %d, status %+v, error %v", n, got, err)
			}
		})
	}
}

func TestGateRecheckError(t *testing.T) {
	for _, fail := range []error{casestore.ErrBusy, fs.ErrNotExist} {
		m, _ := fixture(t)
		count := 0
		got, err := m.sharedStatus("", func(s *Status, _ string) error {
			count++
			if count == 2 {
				_, e := m.Acquire("holder")
				return e
			}
			if count == 3 {
				s.Mine = true
				return fail
			}
			return nil
		})
		if count != 3 || !errors.Is(err, fail) || !reflect.DeepEqual(got, Status{Case: m.caseID()}) {
			t.Fatal(count, got, err)
		}
	}
}

// A failed read without a gate stops there and shows nothing it had read so far.
func TestUnlockedReadError(t *testing.T) {
	for _, last := range []int{1, 2} {
		m, _ := fixture(t)
		fail, count := errors.New("synthetic"), 0
		got, err := m.sharedStatus("", func(s *Status, _ string) error {
			count++
			s.Mine = true
			if count == last {
				return fail
			}
			return nil
		})
		if count != last || !errors.Is(err, fail) || !reflect.DeepEqual(got, Status{Case: m.caseID()}) {
			t.Fatal(last, count, got, err)
		}
	}
}
func TestNonfinitePrefix(t *testing.T) {
	var values []any
	if err := json.Unmarshal(protect([]byte(`[NaN,"NaN","\u0000fNaN"]`)), &values); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(normalized(values), []any{nonfinite("NaN"), "NaN", "\x00zfNaN"}) {
		t.Fatal(values)
	}
}
