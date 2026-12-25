//go:build windows

package editing

import (
	"archive/zip"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

func put(t *testing.T, base, name, text string) {
	t.Helper()
	path := recordPath(base, name)
	must(os.MkdirAll(filepath.Dir(path), 0700))
	must(os.WriteFile(path, []byte(text), 0600))
}

func drop(base, name string) {
	must(os.RemoveAll(recordPath(base, name)))
}

func recordPath(base, name string) string {
	if name == ownerFile || name == controlFile {
		name = ".editing/" + name
	}
	return filepath.Join(caseDir(base), filepath.FromSlash(name))
}

// One case, looked at by everything that decides from its state.
func TestGateStates(t *testing.T) {
	m, base := fixture(t)
	mine := holderOf("k", "c1")
	resumed := with(active, `"resumed_at":"t"`)
	for _, x := range []struct {
		name, control, owner string
		idle, write, turn    bool
		text                 string // Of each refusal.
	}{
		{"free", active, "", true, false, true, ""},
		{"held", active, mine, false, true, false, ""},
		{"paused", paused, "", false, false, true, ""},
		{"paused and held", paused, mine, false, false, false, ""},
		{"not confirmed", resumed, mine, false, false, false, ""},
		{"damaged owner", active, "{", false, false, false, "json"},
		{"paused, damaged owner", paused, "{", false, false, false, "json"},
		{"damaged control", "{", mine, false, false, false, ""},
		{"large owner", active, strings.Repeat(" ", maxBytes+1), false, false, false, "200KB"},
		{"large control", strings.Repeat(" ", maxBytes+1), "", false, false, true, ""},
	} {
		put(t, base, controlFile, x.control)
		drop(base, ownerFile)
		if x.owner != "" {
			put(t, base, ownerFile, x.owner)
		}
		calls, got := 0, ""
		err := m.WithIdle(func(id string) error { calls++; got = id; return nil })
		if (err == nil) != x.idle || calls != map[bool]int{true: 1}[x.idle] || x.idle && got != reqA || err != nil && !strings.Contains(err.Error(), x.text) {
			t.Error(x.name, "idle", err, calls, got)
		}
		calls = 0
		err = m.WithWrite("k", func() error { calls++; return nil })
		if (err == nil) != x.write || calls != map[bool]int{true: 1}[x.write] || err != nil && !strings.Contains(err.Error(), x.text) {
			t.Error(x.name, "write", err, calls)
		}
		if m.WithWrite("x", func() error { calls++; return nil }) == nil || m.WithWrite("", func() error { calls++; return nil }) == nil || calls > 1 {
			t.Error(x.name, "wrote as another")
		}
		readable := x.owner != "{" && len(x.owner) <= maxBytes
		if err = m.Verify("k"); (err == nil) != (readable && x.owner != "") {
			t.Error(x.name, "verify", err)
		}
		if m.Verify("x") == nil {
			t.Error(x.name, "verified another")
		}
		target, err := m.InspectOwner()
		if (err == nil) != readable || (target != nil) != (readable && x.owner != "") || target != nil && *target != (RecoveryTarget{"A", "s", "c1"}) {
			t.Error(x.name, "inspect", target, err)
		}
		// The end of a turn does not depend on a pause, only on the holder.
		put(t, base, rolesFile, roleText("codex-implements", "Codex", "Claude Code", "true"))
		plan, err := m.Plan()
		must(err)
		note, err := m.CompleteTurn("Codex relay 1", plan.Revision)
		after, _ := m.Plan()
		if (err == nil) != x.turn || (after.Implementer == "Claude Code") != x.turn || x.turn && !strings.Contains(note, "次の実装担当は Claude Code") {
			t.Error(x.name, "turn", note, err, after)
		}
	}
	failed := errors.New("callback")
	put(t, base, controlFile, active)
	drop(base, ownerFile)
	if err := m.WithIdle(func(string) error { return failed }); !errors.Is(err, failed) {
		t.Error("lost the error of the callback", err)
	}
	drop(base, controlFile)
	if err := m.WithIdle(func(id string) error {
		if id != "" {
			t.Error("an untouched case has a request", id)
		}
		return nil
	}); err != nil {
		t.Error(err)
	}
}

func roleText(plan, implementer, reviewer, alternate string) string {
	return `{"case_id":"` + testID + `","schema_version":1,"plan":"` + plan + `","implementer":"` + implementer + `","reviewer":"` + reviewer + `","alternate":` + alternate + `}`
}

func TestPlannedTurns(t *testing.T) {
	m, base := fixture(t)
	good := roleText("claude-implements", "Claude Code", "Codex", "true")
	plan, err := m.Plan()
	if err != nil || plan != (Plan{"Codex", "Claude Code", "default", ""}) {
		t.Fatal(plan, err)
	}
	put(t, base, rolesFile, good)
	if plan, err = m.Plan(); err != nil || plan.Implementer != "Claude Code" || plan.Reviewer != "Codex" || plan.Warning != "" || len(plan.Revision) != 64 {
		t.Fatal(plan, err)
	}
	for _, same := range []string{"1.0", "true", "1e0"} {
		put(t, base, rolesFile, strings.Replace(good, `"schema_version":1`, `"schema_version":`+same, 1))
		if p, _ := m.Plan(); p.Warning != "" || p.Implementer != "Claude Code" {
			t.Error("Python reads", same, "as 1", p)
		}
	}
	for _, bad := range []string{"{", "[]", "null", strings.Replace(good, testID, testID[:36]+"0", 1), strings.Replace(good, `"schema_version":1`, `"schema_version":2`, 1),
		strings.Replace(good, `"schema_version":1`, `"schema_version":"1"`, 1), strings.Replace(good, `"schema_version":1`, `"schema_version":1e999`, 1), strings.Replace(good, `"schema_version":1`, `"schema_version":false`, 1),
		roleText("other", "Claude Code", "Codex", "true"), roleText("claude-implements", "Codex", "Codex", "true"), roleText("claude-implements", "Claude Code", "Claude Code", "true"),
		roleText("claude-implements", "Claude Code", "Codex", "1"), roleText("claude-implements", "Claude Code", "Codex", "null"), strings.Repeat(" ", maxBytes+1)} {
		put(t, base, rolesFile, bad)
		p, err := m.Plan()
		if strings.HasPrefix(bad, "  ") {
			if err == nil {
				t.Error("a plan too large to read has a revision")
			}
			if _, err = m.CompleteTurn("Claude Code", ""); err == nil {
				t.Error("swapped a plan too large to read")
			}
		} else if err != nil || p.Warning == "" || p.Implementer != "Codex" {
			t.Error(bad, p, err)
		}
		s, err := m.Observe()
		if err != nil || !strings.HasPrefix(s.Turn, "ROLES.json を読み取れません") {
			t.Error(bad, s.Turn, err)
		}
		if strings.HasPrefix(bad, "  ") {
			continue
		}
		if note, err := m.CompleteTurn("Claude Code", p.Revision); err != nil || !strings.Contains(note, "入れ替えていません") {
			t.Error("swapped", bad, note, err)
		}
		if b, _ := os.ReadFile(filepath.Join(caseDir(base), rolesFile)); string(b) != bad {
			t.Error("rewrote", bad)
		}
	}
	for _, x := range []struct{ roles, agent, revision, note, fail string }{
		{good, "Claude Code x", "", "次の実装担当は Codex、レビュー担当は Claude Code", ""},
		{good, "Codex x", "", "終えた担当（Codex x）", ""},
		{strings.Replace(good, "true", "false", 1), "Claude Code x", "", "", ""},
		{strings.Replace(good, `,"alternate":true`, "", 1), "Claude Code x", "", "", ""}, // Older plans.
		{good, "Claude Code x", "default", "", "変更されたため"},
	} {
		put(t, base, rolesFile, x.roles)
		p, err := m.Plan()
		must(err)
		if p.Warning != "" || p.Implementer != "Claude Code" {
			t.Error("not read", x.roles, p)
		}
		if x.revision == "" {
			x.revision = p.Revision
		}
		note, err := m.CompleteTurn(x.agent, x.revision)
		if (err == nil) != (x.fail == "") || err != nil && !strings.Contains(err.Error(), x.fail) || x.note == "" && note != "" || !strings.Contains(note, x.note) {
			t.Error(x, note, err)
		}
		after, _ := m.Plan()
		swapped := after.Implementer == "Codex"
		if swapped != strings.HasPrefix(x.note, "次の") {
			t.Error(x, "plan", after)
		}
		if _, named := readJSON(t, recordPath(base, rolesFile))[turnClaimKey]; named {
			t.Error(x, "names a claim that never was")
		}
	}
	// A swap without a claim keeps the claim that swapped before.
	put(t, base, rolesFile, with(good, `"`+turnClaimKey+`":"c9"`))
	p, _ := m.Plan()
	if _, err = m.CompleteTurn("Claude Code", p.Revision); err != nil {
		t.Fatal(err)
	}
	if saved := readJSON(t, filepath.Join(caseDir(base), rolesFile)); saved[turnClaimKey] != "c9" || saved["alternate"] != true {
		t.Error(saved)
	}
	for _, x := range []struct{ alternate, agent, want string }{
		{"true", "", "担当予定：実装 Claude Code → レビュー Codex（交互）"}, {"false", "", "担当予定：実装 Claude Code → レビュー Codex"},
		{"false", "Claude Code x", "担当予定：実装 Claude Code → レビュー Codex"},
		{"true", "Codex x", "担当予定：実装 Claude Code → レビュー Codex（交互）。レビュー担当です。実装前に利用者に確認してください。"},
	} {
		put(t, base, rolesFile, roleText("claude-implements", "Claude Code", "Codex", x.alternate))
		drop(base, ownerFile)
		if x.agent != "" {
			put(t, base, ownerFile, strings.Replace(holderOf("k", "c1"), `"A"`, `"`+x.agent+`"`, 1))
		}
		s, err := m.Status("k")
		if err != nil || s.Turn != x.want || s.Mine != (x.agent != "") || (s.Owner != nil) != (x.agent != "") || s.Owner != nil && (*s.Owner != x.agent || *s.Since != "s") {
			t.Error(x, s, err)
		}
		if o, err := m.Status("x"); err != nil || o.Mine {
			t.Error("another token is mine", err)
		}
	}
}

// What a person or an agent writes is checked before anything is read.
func TestRecordLimits(t *testing.T) {
	m, base := fixture(t)
	put(t, base, ownerFile, holderOf("k", "c1"))
	long, most := strings.Repeat("あ", 12001), strings.Repeat("あ", 12000)
	name, top := strings.Repeat("名", 101), strings.Repeat("名", 100)
	for _, x := range [][2]string{{"", "r"}, {" \t", "r"}, {"a", ""}, {"a", "\u3000"}, {name, "r"}, {"a", long}, {"\xff", "r"}, {"a", "\xff"}} {
		if _, err := m.Recover("c1", x[0], x[1]); err == nil {
			t.Error("recovered", len(x[0]), len(x[1]))
		}
		if _, _, err := m.ReviewNote(reqA, x[0], x[1]); err == nil || strings.Contains(err.Error(), "見つかりません") {
			t.Error("noted", len(x[0]), len(x[1]), err)
		}
	}
	if _, err := os.Stat(recordPath(base, ownerFile)); err != nil || len(recoveryFiles(t, base)) != 0 {
		t.Fatal("a refused recovery changed the claim", err)
	}
	for _, id := range []string{"", "c0"} {
		if _, err := m.Recover(id, "a", "r"); err == nil {
			t.Error("recovered claim", id)
		}
	}
	if _, err := m.Recover("c1", top, most); err != nil {
		t.Error("largest recovery", err)
	}
	if _, err := m.Recover("", "a", "r"); err == nil {
		t.Error("recovered nothing")
	}
	put(t, base, ownerFile, "{")
	if _, err := m.Recover("c1", "a", "r"); err == nil {
		t.Error("recovered from a damaged record")
	}
	drop(base, ownerFile)
	if _, _, err := m.ReviewNote("../"+reqA, "a", "r"); err == nil || !strings.Contains(err.Error(), "レビューIDが不正") {
		t.Error(err)
	}
	if _, err := m.AcquireSaved("Codex", func(string) error { return errors.New("not saved") }); err == nil || err.Error() != "not saved" {
		t.Error(err)
	}
	if s, _ := m.Observe(); s.Owner != nil {
		t.Error("claimed without a saved token")
	}

	// Copies that do not belong to this review of this case are refused.
	copyOf := func(entries ...string) {
		path := filepath.Join(caseDir(base), "reviews", reqA+".zip")
		must(os.MkdirAll(filepath.Dir(path), 0700))
		f, err := os.Create(path)
		must(err)
		z := zip.NewWriter(f)
		for i := 0; i < len(entries); i += 2 {
			w, err := z.Create(entries[i])
			must(err)
			_, err = w.Write([]byte(entries[i+1]))
			must(err)
		}
		must(errors.Join(z.Close(), f.Close()))
	}
	manifest := `{"case_id":"` + testID + `","review_id":"` + reqA + `","files":{"a.txt":"0","gone":1}}`
	for text, entries := range map[string][]string{
		"読み取れません": {"other", manifest},
		"大きすぎます":  {manifestName, strings.Repeat(" ", maxBytes+1)},
		"json":    {manifestName, "{"},
		"一致しません":  {manifestName, "[]"},
	} {
		copyOf(entries...)
		if _, _, err := m.ReviewNote(reqA, "a", "r"); err == nil || !strings.Contains(err.Error(), text) {
			t.Error(text, err)
		}
	}
	for _, bad := range []string{strings.Replace(manifest, testID, "case-x", 1), strings.Replace(manifest, reqA, reqA[1:]+"b", 1), strings.Replace(manifest, `{"a.txt":"0","gone":1}`, "[]", 1)} {
		copyOf(manifestName, bad)
		if _, _, err := m.ReviewNote(reqA, "a", "r"); err == nil || !strings.Contains(err.Error(), "一致しません") {
			t.Error(bad, err)
		}
	}
	put(t, base, "reviews/"+reqA+".zip", "no zip")
	if _, _, err := m.ReviewNote(reqA, "a", "r"); err == nil || !strings.Contains(err.Error(), "読み取れません") {
		t.Error(err)
	}
	damaged := func() {
		f, err := os.Create(recordPath(base, "reviews/"+reqA+".zip"))
		must(err)
		z := zip.NewWriter(f)
		w, err := z.CreateRaw(&zip.FileHeader{Name: manifestName, CRC32: 1, CompressedSize64: uint64(len(manifest)), UncompressedSize64: uint64(len(manifest))})
		must(err)
		_, err = w.Write([]byte(manifest))
		must(errors.Join(err, z.Close(), f.Close()))
	}
	damaged()
	if _, _, err := m.ReviewNote(reqA, "a", "r"); err == nil || !strings.Contains(err.Error(), "読み取れません") {
		t.Error("a list with another checksum", err)
	}
	copyOf("../outside", "x", manifestName, "{", manifestName, manifest) // The last one counts.
	put(t, base, "a.txt", "a")
	if _, n, err := m.ReviewNote(reqA, top, most); err != nil || n != 2 {
		t.Error("largest note", n, err)
	}

	// Damaged history is listed, not hidden and not fatal.
	put(t, base, ownerFile, holderOf("k", "c1"))
	put(t, base, "reviews/00000000000000000000000000000000-"+reqA[1:]+"1.json", "{")
	put(t, base, "reviews/00000000000000000000000000000000-"+reqA[1:]+"2.json", "[]")
	put(t, base, "reviews/00000000000000000000000000000000-"+reqA[1:]+"3.json", `{"case_id":"case-x","review_id":"r","agent":"a","note":"n","created_at":"t"}`)
	put(t, base, "reviews/00000000000000000000000000000000-"+reqA[1:]+"4.json", `{"case_id":"`+testID+`","review_id":"r","agent":"a","created_at":"t"}`)
	h, err := m.History()
	if err != nil || len(h.Warnings) != 4 || len(h.Notes) != 1 || h.Notes[0].Changed != 2 || len(h.Copies) != 1 || len(h.Recoveries) != 1 || !h.Recoveries[0].Unfinished {
		t.Fatalf("%+v %v", h, err)
	}
	for i, text := range []string{"JSON", "形式が不正", "案件ID", "note がありません"} {
		if !strings.Contains(h.Warnings[i], text) {
			t.Error(h.Warnings[i], text)
		}
	}
	for _, owner := range []string{"", "{", "[]", holderOf("k", "c2")} {
		drop(base, ownerFile)
		if owner != "" {
			put(t, base, ownerFile, owner)
		}
		if h, err = m.History(); err != nil || h.Recoveries[0].Unfinished {
			t.Error("unfinished with", owner, err)
		}
	}
	for s, want := range map[string]int{"": 0, "12": 12, "3x": 3, "-1": 0, "1:": 1, "1/": 1} {
		if atoi(s) != want {
			t.Error(s, atoi(s))
		}
	}
	for s, want := range map[string]string{"a\x00z": "a\x00", "\x00sd800b": "\ufffdb", "\x00": "\x00", "\x00sd8": "\x00sd8", "\x00q": "\x00q"} {
		if plain(s) != want {
			t.Errorf("%q %q", s, plain(s))
		}
	}
}

func TestReviewSelection(t *testing.T) {
	m, base, token := reviewFixture(t)
	put(t, base, strings.ToLower(manifestName), "x")
	if _, err := m.Review(token, []string{strings.ToLower(manifestName)}); err == nil || !strings.Contains(err.Error(), "予約名") {
		t.Error(err)
	}
	if _, err := m.Review(token, []string{"ROLES.json/../../x"}); err == nil || !strings.Contains(err.Error(), "指定できない場所") {
		t.Error(err)
	}
	id, err := m.Review(token, []string{"outputs/a.txt", "outputs/b.txt", "OUTPUTS/A.TXT"})
	if err != nil {
		t.Fatal(err)
	}
	z, err := zip.OpenReader(recordPath(base, "reviews/"+id+".zip"))
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	if len(z.File) != 3 {
		t.Error("a file was copied twice", len(z.File))
	}
	put(t, base, ".editing/recovery-"+reqA+".json", "{")
	if h, err := m.History(); err != nil || len(h.Warnings) != 1 || len(h.Recoveries) != 0 {
		t.Error(h, err)
	}
}

// Every operation stops at a record that is there but empty, and leaves the case
// as it was. An empty record is what a crash or a full disk leaves behind.
func TestEmptyRecords(t *testing.T) {
	m, base := fixture(t)
	put(t, base, rolesFile, roleText("codex-implements", "Codex", "Claude Code", "true"))
	put(t, base, "a.txt", "a")
	plan, err := m.Plan()
	must(err)
	operations := map[string]func() error{
		"acquire": func() error { _, err := m.Acquire("Codex"); return err },
		"verify":  func() error { return m.Verify("k") },
		"write":   func() error { return m.WithWrite("k", func() error { t.Error("wrote"); return nil }) },
		"idle":    func() error { return m.WithIdle(func(string) error { t.Error("not idle"); return nil }) },
		"release": func() error { return m.Release("k") },
		"turn":    func() error { _, err := m.ReleaseTurn("k"); return err },
		"done":    func() error { _, err := m.CompleteTurn("Codex", plan.Revision); return err },
		"recover": func() error { _, err := m.Recover("c1", "a", "r"); return err },
		"review":  func() error { _, err := m.Review("k", []string{"a.txt"}); return err },
		"view":    func() error { _, err := m.View(); return err },
		"pause":   func() error { _, err := m.RequestPause(); return err },
		"resume":  func() error { _, err := m.Resume(reqA, "d"); return err },
		"status":  func() error { _, err := m.Status("k"); return err },
		"observe": func() error { _, err := m.Observe(); return err },
		"inspect": func() error { _, err := m.InspectOwner(); return err },
	}
	for _, x := range []struct{ control, owner string }{{"", holderOf("k", "c1")}, {active, ""}} {
		put(t, base, controlFile, x.control)
		put(t, base, ownerFile, x.owner)
		before := frozenFiles(t, base)
		for name, run := range operations {
			if name == "inspect" && x.owner != "" {
				continue // It reads the owner only.
			}
			if err := run(); err == nil || !strings.Contains(err.Error(), "空の記録") {
				t.Error(name, err)
			}
		}
		after := frozenFiles(t, base)
		delete(before, testID+"/.editing/gate") // Made by the first look.
		delete(after, testID+"/.editing/gate")
		if !maps.Equal(before, after) {
			t.Error("a refused operation changed the case", slices.Sorted(maps.Keys(before)), slices.Sorted(maps.Keys(after)))
		}
	}
}

// Text that cannot be saved must not cost the claim or the plan.
func TestUnsavableText(t *testing.T) {
	m, base := fixture(t)
	put(t, base, controlFile, active)
	put(t, base, ownerFile, strings.Replace(holderOf("k", "c1"), `"A"`, `"\ud800"`, 1))
	if _, err := m.Recover("c1", "a", "r"); err == nil || len(recoveryFiles(t, base)) != 0 {
		t.Error("recovered", err)
	}
	if m.Verify("k") != nil {
		t.Error("the claim is gone")
	}
	drop(base, ownerFile)
	good := roleText("codex-implements", "Codex", "Claude Code", "true")
	put(t, base, rolesFile, good)
	plan, err := m.Plan()
	must(err)
	if _, err = m.CompleteTurn("Codex\x00sd800", plan.Revision); err == nil || !strings.Contains(err.Error(), "入れ替えられませんでした") {
		t.Error(err)
	}
	if b, _ := os.ReadFile(recordPath(base, rolesFile)); string(b) != good {
		t.Error("the plan changed")
	}
}

// A plan that another program keeps open can be read but not replaced.
func TestPlanInUse(t *testing.T) {
	m, base := fixture(t)
	put(t, base, rolesFile, roleText("codex-implements", "Codex", "Claude Code", "true"))
	plan, err := m.Plan()
	must(err)
	name, err := syscall.UTF16PtrFromString(recordPath(base, rolesFile))
	must(err)
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil, syscall.OPEN_EXISTING, 0, 0)
	must(err)
	_, err = m.CompleteTurn("Codex", plan.Revision)
	must(syscall.CloseHandle(h))
	if err == nil || !strings.Contains(err.Error(), "入れ替えられませんでした") {
		t.Error("reported a swap that was not saved", err)
	}
	if after, err := m.Plan(); err != nil || after != plan {
		t.Error(after, err)
	}
}

// A copy whose list could not be read again is not made.
func TestReviewTooMany(t *testing.T) {
	m, base, token := reviewFixture(t)
	var names []string
	for i := range 1100 {
		name := fmt.Sprintf("many/%04d%s", i, strings.Repeat("x", 120))
		put(t, base, name, "")
		names = append(names, name)
	}
	if _, err := m.Review(token, names); err == nil || !strings.Contains(err.Error(), "対象を分けて") {
		t.Error(err)
	}
	if left, _ := os.ReadDir(recordPath(base, "reviews")); len(left) != 0 {
		t.Error("left a copy", left)
	}
	if id, err := m.Review(token, names[:900]); err != nil {
		t.Error(err)
	} else if _, n, err := m.ReviewNote(id, "a", "r"); err != nil || n != 0 {
		t.Error("cannot read its own list", n, err)
	}
}

// A record without a claim is not the unfinished recovery of a case without one.
func TestHistoryWithoutClaim(t *testing.T) {
	m, base := fixture(t)
	put(t, base, ".editing/recovery-"+reqA+".json", `{"claim_id":"","previous_agent":"a","since":"s","operator":"o","reason":"r","created_at":"t"}`)
	if h, err := m.History(); err != nil || len(h.Recoveries) != 1 || h.Recoveries[0].Unfinished {
		t.Error(h, err)
	}
}
