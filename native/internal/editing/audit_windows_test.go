//go:build windows

package editing

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// All tests use temporary cases. They never touch real case data.

func caseDir(base string) string { return filepath.Join(base, testID) }

func writeRoles(t *testing.T, base, plan string, alternate bool) {
	t.Helper()
	pair := rolePlans[plan]
	b, _ := json.Marshal(object{"case_id": testID, "plan": plan, "implementer": pair[0], "reviewer": pair[1],
		"alternate": alternate, "updated_at": "t", "schema_version": 1})
	must(os.WriteFile(filepath.Join(caseDir(base), rolesFile), b, 0600))
}

func readJSON(t *testing.T, path string) object {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var v object
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(path, err)
	}
	return v
}

func ownerClaim(t *testing.T, base string) string {
	t.Helper()
	return readJSON(t, filepath.Join(caseDir(base), ".editing", ownerFile))["claim_id"].(string)
}

func wantValue(t *testing.T, err error, part string) {
	t.Helper()
	var f *failure
	if !errors.As(err, &f) || !strings.Contains(f.Error(), part) {
		t.Fatalf("want %q, got %v", part, err)
	}
}

func TestRecoverRejectsStaleClaimAndRecordsReason(t *testing.T) {
	m, base := fixture(t)
	writeRoles(t, base, "claude-implements", true)
	rolesBefore, _ := os.ReadFile(filepath.Join(caseDir(base), rolesFile))
	old, err := m.Acquire("Claude Code 旧会話")
	must(err)
	oldClaim := ownerClaim(t, base)
	_, err = m.Recover(oldClaim, "利用者", "  ")
	wantValue(t, err, "確認内容")
	_, err = m.Recover("0123456789abcdef0123456789abcdef", "利用者", "停止を確認")
	wantValue(t, err, "一致しません")
	name, err := m.Recover(oldClaim, " 利用者 ", " 旧担当のプロセス停止を確認\x00 ")
	must(err)
	record := readJSON(t, filepath.Join(caseDir(base), ".editing", name))
	for key, want := range map[string]string{"claim_id": oldClaim, "previous_agent": "Claude Code 旧会話",
		"operator": "利用者", "reason": "旧担当のプロセス停止を確認\x00"} {
		if record[key] != want {
			t.Errorf("%s = %q", key, record[key])
		}
	}
	if m.Verify(old) == nil {
		t.Fatal("the recovered token still works")
	}
	// A screen that still shows the recovered claim cannot recover the next owner.
	_, err = m.Acquire("Codex 新会話")
	must(err)
	_, err = m.Recover(oldClaim, "利用者", "古い画面から")
	wantValue(t, err, "一致しません")
	if rolesAfter, _ := os.ReadFile(filepath.Join(caseDir(base), rolesFile)); !bytes.Equal(rolesBefore, rolesAfter) {
		t.Fatal("recover rotated the role plan")
	}
}

// A recovery that ended after publishing its record but before removing the claim.
func TestRecoverInterruptedIsVisibleAndFinishable(t *testing.T) {
	m, base := fixture(t)
	_, err := m.Acquire("Codex 落ちた会話")
	must(err)
	claim := ownerClaim(t, base)
	interrupted, _ := json.Marshal(object{"claim_id": claim, "previous_agent": "Codex 落ちた会話", "since": "t",
		"operator": "利用者", "reason": "1回目", "created_at": "2026-12-22T00:00:00.000000+00:00"})
	must(os.WriteFile(filepath.Join(caseDir(base), ".editing", "recovery-"+strings.Repeat("a", 32)+".json"), interrupted, 0600))
	h, err := m.History()
	must(err)
	if len(h.Recoveries) != 1 || !h.Recoveries[0].Unfinished {
		t.Fatalf("interrupted recovery not shown: %+v", h.Recoveries)
	}
	_, err = m.Recover(claim, "利用者", "2回目")
	must(err)
	h, err = m.History()
	must(err)
	if len(h.Recoveries) != 2 || h.Recoveries[0].Unfinished || h.Recoveries[1].Unfinished || h.Recoveries[1].Reason != "2回目" {
		t.Fatalf("history after finishing: %+v", h.Recoveries)
	}
}

func TestReleaseTurnRotatesOnce(t *testing.T) {
	m, base := fixture(t)
	writeRoles(t, base, "claude-implements", true)
	token, err := m.Acquire("Claude Code ai-org 1234")
	must(err)
	claim := ownerClaim(t, base)
	note, err := m.ReleaseTurn(token)
	must(err)
	if note != "交互：次の実装担当は Codex、レビュー担当は Claude Code になりました。" {
		t.Fatal(note)
	}
	roles := readJSON(t, filepath.Join(caseDir(base), rolesFile))
	if roles["plan"] != "codex-implements" || roles["implementer"] != "Codex" || roles[turnClaimKey] != claim ||
		roles["alternate"] != true || roles["schema_version"] != float64(1) {
		t.Fatalf("roles: %v", roles)
	}
	// The same token cannot finish the turn again.
	if _, err := m.ReleaseTurn(token); err == nil {
		t.Fatal("released twice")
	}
	if again := readJSON(t, filepath.Join(caseDir(base), rolesFile)); again["plan"] != "codex-implements" {
		t.Fatal("rotated twice")
	}
	// The reviewer finishing (not the implementer) does not rotate.
	token, err = m.Acquire("Claude Code レビュー")
	must(err)
	note, err = m.ReleaseTurn(token)
	must(err)
	if !strings.Contains(note, "実装担当（Codex）ではない") {
		t.Fatal(note)
	}
	if again := readJSON(t, filepath.Join(caseDir(base), rolesFile)); again["plan"] != "codex-implements" {
		t.Fatal("reviewer rotated the plan")
	}
}

// The process ends after the plan was rotated but before the claim was removed. Here the
// removal fails because another handle holds owner.json without delete sharing.
func TestReleaseTurnInterruptedNeverRotatesTwice(t *testing.T) {
	m, base := fixture(t)
	writeRoles(t, base, "codex-implements", true)
	token, err := m.Acquire("Codex 会話")
	must(err)
	held, err := os.Open(filepath.Join(caseDir(base), ".editing", ownerFile))
	must(err)
	if _, err := m.ReleaseTurn(token); err == nil {
		t.Fatal("removal should fail while held")
	}
	held.Close()
	if roles := readJSON(t, filepath.Join(caseDir(base), rolesFile)); roles["plan"] != "claude-implements" {
		t.Fatalf("rotation lost: %v", roles)
	}
	must(m.Verify(token)) // the claim is still held: consistent, retry possible
	note, err := m.ReleaseTurn(token)
	must(err)
	if !strings.Contains(note, "入れ替え済み") {
		t.Fatal(note)
	}
	if roles := readJSON(t, filepath.Join(caseDir(base), rolesFile)); roles["plan"] != "claude-implements" {
		t.Fatalf("rotated twice: %v", roles)
	}
	if m.Verify(token) == nil {
		t.Fatal("claim not returned")
	}
}

func TestReleaseTurnKeepsPlanWhenNotRotating(t *testing.T) {
	m, base := fixture(t)
	path := filepath.Join(caseDir(base), rolesFile)
	cases := map[string]func(){
		"missing":       func() { os.Remove(path) },
		"not alternate": func() { writeRoles(t, base, "codex-implements", false) },
		"broken":        func() { must(os.WriteFile(path, []byte(`{"plan": "x"}`), 0600)) },
		"other case": func() {
			must(os.WriteFile(path, []byte(`{"case_id": "case-ffffffffffffffffffffffffffffffff", "plan": "codex-implements", "implementer": "Codex", "reviewer": "Claude Code", "alternate": true, "schema_version": 1}`), 0600))
		},
	}
	for why, prepare := range cases {
		prepare()
		before, _ := os.ReadFile(path)
		token, err := m.Acquire("Codex " + why)
		must(err)
		note, err := m.ReleaseTurn(token)
		must(err)
		after, _ := os.ReadFile(path)
		if !bytes.Equal(before, after) {
			t.Errorf("%s: plan changed", why)
		}
		broken := why == "broken" || why == "other case"
		if broken != strings.Contains(note, "入れ替えていません") || (!broken && note != "") {
			t.Errorf("%s: note %q", why, note)
		}
		if m.Verify(token) == nil {
			t.Errorf("%s: claim kept", why)
		}
	}
	// A pending pause blocks the release and the rotation.
	writeRoles(t, base, "codex-implements", true)
	token, err := m.Acquire("Codex 会話")
	must(err)
	_, err = m.RequestPause()
	must(err)
	_, err = m.ReleaseTurn(token)
	wantValue(t, err, "停止を報告")
	if roles := readJSON(t, path); roles["plan"] != "codex-implements" {
		t.Fatal("rotated during a pending pause")
	}
}

func reviewFixture(t *testing.T) (*Manager, string, string) {
	m, base := fixture(t)
	out := filepath.Join(caseDir(base), "outputs")
	must(os.Mkdir(out, 0700))
	must(os.WriteFile(filepath.Join(out, "a.txt"), []byte("成果A"), 0600))
	must(os.WriteFile(filepath.Join(out, "b.txt"), []byte("B"), 0600))
	token, err := m.Acquire("Codex 実装")
	must(err)
	return m, base, token
}

func TestReviewCopyAndNote(t *testing.T) {
	m, base, token := reviewFixture(t)
	if _, err := m.Review("wrong", []string{"outputs/a.txt"}); err == nil {
		t.Fatal("review without the claim")
	}
	id, err := m.Review(token, []string{`outputs\a.txt`, "outputs/./b.txt", "TASK.json"})
	must(err)
	archive, err := zip.OpenReader(filepath.Join(caseDir(base), "reviews", id+".zip"))
	must(err)
	got := map[string][]byte{}
	for _, f := range archive.File {
		r, _ := f.Open()
		b := new(bytes.Buffer)
		b.ReadFrom(r)
		r.Close()
		got[f.Name] = b.Bytes()
	}
	archive.Close()
	if string(got["outputs/a.txt"]) != "成果A" || string(got["outputs/b.txt"]) != "B" || got["TASK.json"] == nil {
		t.Fatalf("entries: %v", got)
	}
	var raw object
	must(json.Unmarshal(got[manifestName], &raw))
	sum := sha256.Sum256([]byte("成果A"))
	if raw["case_id"] != testID || raw["review_id"] != id || raw["files"].(map[string]any)["outputs/a.txt"] != hex.EncodeToString(sum[:]) {
		t.Fatalf("manifest: %v", raw)
	}
	// Unchanged files: 0. Then change one and remove another: 2.
	name, changed, err := m.ReviewNote(id, "Claude Code レビュー", "重大な指摘なし")
	must(err)
	if changed != 0 {
		t.Fatal("changed", changed)
	}
	note := readJSON(t, filepath.Join(caseDir(base), filepath.FromSlash(name)))
	if note["note"] != "重大な指摘なし" || note["changed_or_unreadable_at_report"] != float64(0) {
		t.Fatalf("note: %v", note)
	}
	must(os.WriteFile(filepath.Join(caseDir(base), "outputs", "a.txt"), []byte("変更"), 0600))
	must(os.Remove(filepath.Join(caseDir(base), "outputs", "b.txt")))
	_, changed, err = m.ReviewNote(id, "Claude Code レビュー", "再確認")
	must(err)
	if changed != 2 {
		t.Fatal("changed", changed)
	}
	h, err := m.History()
	must(err)
	if len(h.Copies) != 1 || h.Copies[0] != id || len(h.Notes) != 2 || len(h.Warnings) != 0 {
		t.Fatalf("history: %+v", h)
	}
	for _, bad := range []string{"0123", strings.Repeat("A", 32)} {
		_, _, err := m.ReviewNote(bad, "Claude Code", "x")
		wantValue(t, err, "レビューID")
	}
	_, _, err = m.ReviewNote(strings.Repeat("0", 32), "Claude Code", "x")
	wantValue(t, err, "見つかりません")
	_, _, err = m.ReviewNote(id, "", "x")
	wantValue(t, err, "必須")
}

func TestReviewRefusesUnsafeSources(t *testing.T) {
	m, base, token := reviewFixture(t)
	outside := t.TempDir()
	must(os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("外部"), 0600))
	out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(caseDir(base), "linked"), outside).CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	must(os.Link(filepath.Join(caseDir(base), "outputs", "a.txt"), filepath.Join(outside, "a-link.txt")))
	must(os.Mkdir(filepath.Join(caseDir(base), "feedback"), 0700))
	must(os.WriteFile(filepath.Join(caseDir(base), "feedback", "c.json"), []byte("{}"), 0600))
	for _, path := range []string{"", ".editing/owner.json", "../TASK.json", `C:\x`, "C:x", `\TASK.json`, "feedback/c.json",
		"Reviews/x.zip", "outputs/.hidden", "outputs/a.txt:stream", "linked/secret.txt", "outputs/a.txt",
		"outputs", "outputs/none.txt", "REVIEW-MANIFEST.json", "TASK.json."} {
		if _, err := m.Review(token, []string{path}); err == nil {
			t.Errorf("%q accepted", path)
		}
	}
	if _, err := m.Review(token, nil); err == nil {
		t.Error("empty selection accepted")
	}
	// A writer that keeps a file open makes the copy fail instead of copying a moving file.
	must(os.Remove(filepath.Join(outside, "a-link.txt")))
	writer, err := os.OpenFile(filepath.Join(caseDir(base), "outputs", "b.txt"), os.O_WRONLY, 0)
	must(err)
	if _, err := m.Review(token, []string{"outputs/b.txt"}); err == nil {
		t.Error("copied a file held open for writing")
	}
	writer.Close()
	if _, err := m.Review(token, []string{"outputs/b.txt", "OUTPUTS/B.TXT"}); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(filepath.Join(caseDir(base), "reviews")); len(entries) != 1 {
		t.Fatalf("failed copies left files: %d", len(entries))
	}
}

// Optional differential check against an explicitly selected legacy hub: records written
// by either client are read by the other.
func TestLegacyAuditInterop(t *testing.T) {
	hub := os.Getenv("AI_ORG_TEST_LEGACY_HUB")
	if hub == "" {
		t.Skip("optional legacy interop")
	}
	m, base, token := reviewFixture(t)
	writeRoles(t, base, "codex-implements", true)
	script := `
import sys,json
sys.path.insert(0,sys.argv[1])
from pathlib import Path
from workspace_hub import CaseStore
from case_editing import CaseEditing
store=CaseStore(Path(sys.argv[2])); e=CaseEditing(store,sys.argv[3])
cmd=json.load(sys.stdin)
if cmd["action"]=="note":
 path,changed=e.review_note(cmd["id"],"Python レビュー","旧版から")
 print(json.dumps({"changed":changed,"roles":store.roles(sys.argv[3])}))
elif cmd["action"]=="recover":
 token=e.acquire("Codex 旧版")
 owner=e.current()
 e.recover(owner["claim_id"],"旧版の利用者","旧版で復旧")
 print(json.dumps({}))
`
	run := func(action, id string) object {
		in, _ := json.Marshal(object{"action": action, "id": id})
		cmd := exec.Command("python", "-I", "-B", "-X", "utf8", "-c", script, hub, base, testID)
		cmd.Stdin = bytes.NewReader(in)
		out, err := cmd.Output()
		if err != nil {
			t.Fatal("legacy", action, err)
		}
		var v object
		must(json.Unmarshal(out, &v))
		return v
	}
	id, err := m.Review(token, []string{"outputs/a.txt"})
	must(err)
	_, err = m.ReleaseTurn(token)
	must(err)
	got := run("note", id)
	roles := got["roles"].(map[string]any)
	if got["changed"] != float64(0) || roles["plan"] != "claude-implements" || roles["saved"] != true || roles["warning"] != nil {
		t.Fatalf("legacy view: %v", got)
	}
	run("recover", "")
	h, err := m.History()
	must(err)
	if len(h.Recoveries) != 1 || h.Recoveries[0].Reason != "旧版で復旧" || len(h.Notes) != 1 || h.Notes[0].Agent != "Python レビュー" {
		t.Fatalf("history: %+v", h)
	}
}

// recoverInterrupted publishes the recovery record and fails before removing the claim:
// another handle holds owner.json without delete sharing, as if the process had ended.
func recoverInterrupted(t *testing.T, m *Manager, base, claim, operator, reason string) {
	t.Helper()
	held, err := os.Open(filepath.Join(caseDir(base), ".editing", ownerFile))
	must(err)
	defer held.Close()
	if _, err := m.Recover(claim, operator, reason); err == nil {
		t.Fatal("removal should fail while held")
	}
}

func recoveryFiles(t *testing.T, base string) []string {
	t.Helper()
	found, _ := filepath.Glob(filepath.Join(caseDir(base), ".editing", "recovery-*.json"))
	return found
}

func TestRecoverRetryReusesTheSameRecord(t *testing.T) {
	m, base := fixture(t)
	token, err := m.Acquire("Codex 落ちた会話")
	must(err)
	claim := ownerClaim(t, base)
	recoverInterrupted(t, m, base, claim, "利用者", "停止を確認")
	files := recoveryFiles(t, base)
	if len(files) != 1 {
		t.Fatalf("records after the interruption: %v", files)
	}
	first, _ := os.ReadFile(files[0])
	h, err := m.History()
	must(err)
	if len(h.Recoveries) != 1 || !h.Recoveries[0].Unfinished {
		t.Fatalf("not shown as unfinished: %+v", h.Recoveries)
	}
	must(m.Verify(token))                            // the claim is kept until the recovery finishes
	name, err := m.Recover(claim, " 利用者 ", "停止を確認 ") // same decision after strip
	must(err)
	if filepath.Base(files[0]) != name {
		t.Fatalf("new record %s instead of %s", name, filepath.Base(files[0]))
	}
	if again, _ := os.ReadFile(files[0]); !bytes.Equal(first, again) {
		t.Fatal("the reused record changed (created_at must stay)")
	}
	if files := recoveryFiles(t, base); len(files) != 1 {
		t.Fatalf("history grew: %v", files)
	}
	if m.Verify(token) == nil {
		t.Fatal("claim not removed")
	}
	h, err = m.History()
	must(err)
	if len(h.Recoveries) != 1 || h.Recoveries[0].Unfinished {
		t.Fatalf("history after retry: %+v", h.Recoveries)
	}
}

func TestRecoverDifferentReasonKeepsBothRecords(t *testing.T) {
	m, base := fixture(t)
	_, err := m.Acquire("Codex 落ちた会話")
	must(err)
	claim := ownerClaim(t, base)
	recoverInterrupted(t, m, base, claim, "利用者", "1回目の確認")
	_, err = m.Recover(claim, "利用者", "2回目の確認")
	must(err)
	if files := recoveryFiles(t, base); len(files) != 2 {
		t.Fatalf("records: %v", files)
	}
	h, err := m.History()
	must(err)
	if len(h.Recoveries) != 2 || h.Recoveries[0].Unfinished || h.Recoveries[1].Unfinished {
		t.Fatalf("history: %+v", h.Recoveries)
	}
}

func TestRecoverRefusesBrokenRecordUnderTheSameName(t *testing.T) {
	for why, edit := range map[string]func(object) any{
		"broken JSON":      func(object) any { return nil },
		"created_at":       func(r object) any { r["created_at"] = 1; return r },
		"no created_at":    func(r object) any { delete(r, "created_at"); return r },
		"extra key":        func(r object) any { r["extra"] = "x"; return r },
		"other reason":     func(r object) any { r["reason"] = "書き換え"; return r },
		"other agent":      func(r object) any { r["previous_agent"] = "別"; return r },
		"array":            func(object) any { return []any{} },
		"other claim_id":   func(r object) any { r["claim_id"] = strings.Repeat("f", 32); return r },
		"operator missing": func(r object) any { delete(r, "operator"); return r },
	} {
		t.Run(why, func(t *testing.T) {
			m, base := fixture(t)
			token, err := m.Acquire("Codex 落ちた会話")
			must(err)
			claim := ownerClaim(t, base)
			recoverInterrupted(t, m, base, claim, "利用者", "停止を確認")
			path := recoveryFiles(t, base)[0]
			changed := []byte("{broken")
			if v := edit(readJSON(t, path)); v != nil {
				changed, _ = json.Marshal(v)
			}
			must(os.WriteFile(path, changed, 0600))
			_, err = m.Recover(claim, "利用者", "停止を確認")
			wantValue(t, err, "一致しません")
			must(m.Verify(token)) // ownership is kept
			if got, _ := os.ReadFile(path); !bytes.Equal(got, changed) {
				t.Fatal("the broken record was changed")
			}
		})
	}
}
