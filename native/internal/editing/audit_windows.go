//go:build windows

package editing

// Recovery, role rotation, review copies and the audit history (P1-48). These follow
// hub/case_editing.py (recover, release with complete_turn, review, review_note) and
// hub/workspace_hub.py (roles, rotate_roles, role_record) so that the Python client and
// this package can work on the same case.

import (
	"ai-org/native/internal/policy"
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"sort"
	"strings"
	"unicode/utf8"

	"ai-org/native/internal/casestore"
)

const (
	rolesFile    = "ROLES.json"
	manifestName = "REVIEW-MANIFEST.json"
	codex        = "Codex"
	claude       = "Claude Code"
	// turnClaimKey is written into ROLES.json by ReleaseTurn: the claim whose turn-done
	// already rotated the plan. The Python hub ignores unknown keys when it reads the plan
	// and drops them when it saves the plan.
	turnClaimKey = "turn_claim_id"
)

// rolePlans mirrors case_guide.ROLE_PLANS: plan -> (implementer, reviewer).
var rolePlans = map[string][2]string{
	"codex-implements":  {codex, claude},
	"claude-implements": {claude, codex},
}

// agentSide mirrors case_guide.agent_side: only the start of the name counts.
func agentSide(agent string) string {
	name := strings.ToLower(strip(agent))
	switch {
	case strings.HasPrefix(name, "codex"):
		return codex
	case strings.HasPrefix(name, "claude"):
		return claude
	}
	return ""
}

// ---- recovery ---------------------------------------------------------------------------

// Recover returns the claim of a writer that ended abnormally, as CaseEditing.recover
// does. claimID is the claim the operator saw on the screen: a claim that changed since
// then (a stale screen, or a new owner) is refused. The reason is kept in an immutable
// recovery record (.editing\recovery-<id>.json) that is published before the claim is
// removed. Recovery never rotates the role plan. It returns the record name.
//
// The record name is derived from its content (claim_id, previous_agent, since, operator
// and reason), so the same recovery always has the same name. If the process ends after
// the record was published but before the claim was removed, the claim is still held and
// History shows the record as unfinished. Running the same recovery again finds that
// record, checks every field (and that created_at is a string) and reuses it: the history
// keeps one record. A record under that name that is broken or does not match is refused
// and the claim is kept. A recovery with a different reason (or operator) is a different
// decision and gets its own record. Records that the Python client wrote (random names)
// are never reused or changed.
func (m *Manager) Recover(claimID, agent, reason string) (string, error) {
	if !utf8.ValidString(agent) || !utf8.ValidString(reason) {
		return "", &failure{"unicode", "復旧者または確認内容の文字コードが不正です。"}
	}
	agent, reason = strip(protectText(agent)), strip(protectText(reason))
	if agent == "" || textLength(agent) > 100 || reason == "" || textLength(reason) > 12000 {
		return "", valueErr("復旧者と、旧担当が停止した確認内容を指定してください。")
	}
	var name string
	err := m.store.WithLock(func() error {
		c, err := m.snapshot()
		if err != nil {
			return err
		}
		owner, f := c.current()
		if f != nil {
			return f
		}
		if current, _ := str(owner, "claim_id"); !policy.CanRecover(current, claimID) {
			return valueErr("画面で確認した編集権と現在の記録が一致しません。")
		}
		decision := object{"claim_id": owner["claim_id"], "previous_agent": owner["agent"], "since": owner["since"],
			"operator": agent, "reason": reason}
		name = recoveryRecordName(decision)
		record := copyObj(decision)
		record["created_at"] = stamp()
		raw, f := encodeRecord(record)
		if f != nil {
			return f
		}
		err = m.store.Create(name, raw)
		if errors.Is(err, fs.ErrExist) {
			// The same recovery was published before the claim was removed: reuse it only
			// if it is exactly that decision.
			err = m.sameRecovery(name, decision)
		}
		if err != nil {
			return err
		}
		return m.store.Remove(ownerFile)
	})
	if err != nil {
		return "", err
	}
	return name, nil
}

var recoveryKeys = []string{"claim_id", "previous_agent", "since", "operator", "reason"}

// recoveryRecordName is recovery-<first 16 bytes of SHA-256 in hex>.json over the
// decision fields in a fixed order (a JSON array of the stored strings).
func recoveryRecordName(decision object) string {
	values := make([]string, len(recoveryKeys))
	for i, key := range recoveryKeys {
		values[i], _ = str(decision, key)
	}
	canonical, _ := json.Marshal(values)
	sum := sha256.Sum256(canonical)
	return "recovery-" + hex.EncodeToString(sum[:16]) + ".json"
}

// sameRecovery checks an existing record under the derived name: a JSON object with
// exactly the decision fields, all equal, and a string created_at.
func (m *Manager) sameRecovery(name string, decision object) error {
	refuse := valueErr("同じ名前の復旧記録が今回の復旧と一致しません。編集権は返していません。記録を確認してください: " + name)
	raw, err := m.store.Read(name)
	if err != nil {
		return refuse
	}
	v, f := decodeRecord(raw)
	existing, ok := v.(object)
	if f != nil || !ok || len(existing) != len(recoveryKeys)+1 {
		return refuse
	}
	if _, ok := str(existing, "created_at"); !ok {
		return refuse
	}
	for _, key := range recoveryKeys {
		want, _ := str(decision, key)
		if got, ok := str(existing, key); !ok || got != want {
			return refuse
		}
	}
	return nil
}

// ---- turn rotation ----------------------------------------------------------------------

// ReleaseTurn returns the claim like Release and, when the case alternates and the owner
// is the planned implementer, swaps implementer and reviewer (finish --turn-done). It
// returns a note for the finishing AI, or "".
//
// Unlike the Python client, the plan is rotated before the claim is removed, and the
// rotation records the claim (turn_claim_id). If the process ends in between, the claim
// is still held; calling ReleaseTurn again with the same token sees that this claim has
// already rotated the plan and only removes the claim. A turn is therefore neither lost
// nor rotated twice. If the plan cannot be saved, the claim is still returned and the note
// says so, as in the Python client.
func (m *Manager) ReleaseTurn(token string) (string, error) {
	var note string
	err := m.store.WithLock(func() error {
		c, err := m.snapshot()
		if err != nil {
			return err
		}
		owner, f := c.requireOwner(token)
		if f != nil {
			return f
		}
		if _, f := c.run("release", map[string]string{"token": token}); f != nil {
			return f
		}
		agent, _ := str(owner, "agent")
		claim, _ := str(owner, "claim_id")
		note, _ = m.rotate(agent, claim)
		return m.store.Remove(ownerFile)
	})
	if err != nil {
		return "", err
	}
	return note, nil
}

// Plan is the planned split of the work. Revision names the saved content, so a change
// made in the meantime can be told from the plan that was read.
type Plan struct {
	Implementer, Reviewer, Revision, Warning string
}

// Plan reads the planned split. It changes nothing.
func (m *Manager) Plan() (Plan, error) {
	r, revision, err := m.planSnapshot(m.store.Read)
	if err != nil {
		return Plan{}, err
	}
	pair := rolePlans[r.plan]
	return Plan{pair[0], pair[1], revision, r.warning}, nil
}

// Use the same read for the revision and the turn marker. A transient
// second read failure must not turn an existing marker into a default.
func (m *Manager) planSnapshot(read func(string) ([]byte, error)) (roles, string, error) {
	raw, err := read(rolesFile)
	if errors.Is(err, fs.ErrNotExist) {
		return m.decodeRoles(nil, err), "default", nil
	}
	if err != nil {
		return roles{}, "", err
	}
	sum := sha256.Sum256(raw)
	return m.decodeRoles(raw, nil), hex.EncodeToString(sum[:]), nil
}

// CompleteTurn swaps implementer and reviewer after a relay's review approved the work of
// agent. The implementer has already returned its claim, so instead of a claim the
// revision read at the start of the round shows that this turn was not counted before.
func (m *Manager) CompleteTurn(agent, revision string) (string, error) {
	var note string
	err := m.store.WithLock(func() error {
		c, err := m.snapshot()
		if err != nil {
			return err
		}
		owner, f := c.current()
		if f != nil {
			return f
		}
		if owner != nil {
			holder, _ := str(owner, "agent")
			return valueErr("承認されましたが、編集権を " + plain(holder) + " が持ったままです。担当予定は入れ替えていません。")
		}
		_, now, err := m.planSnapshot(m.store.Read)
		if err != nil {
			return err
		}
		if now != revision {
			return valueErr("ラウンド開始後に担当予定が変更されたため、入れ替えていません。")
		}
		var ok bool
		if note, ok = m.rotate(agent, ""); !ok {
			return valueErr(note)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return note, nil
}

// ErrPlanChanged means that the plan is no longer the one the person chose from.
var ErrPlanChanged = errors.New("担当予定が別の画面で変更されました。表示を更新してから選び直してください。")

// SetPlan saves the split a person chose, as CaseStore.set_roles does. revision is that of
// the plan they saw. The claim, if any, stays as it is.
func (m *Manager) SetPlan(implementer string, alternate bool, revision string) error {
	plan := ""
	for name, pair := range rolePlans {
		if pair[0] == implementer {
			plan = name
		}
	}
	if plan == "" {
		return valueErr("担当予定が不正です。")
	}
	return m.store.WithLock(func() error {
		prior, now, err := m.planSnapshot(m.store.Read)
		if err != nil {
			return err
		}
		if now != revision {
			return ErrPlanChanged
		}
		record := m.planRecord(plan, alternate)
		if claim := prior.turnClaim; claim != "" {
			record[turnClaimKey] = claim // Otherwise the same claim could swap the plan twice.
		}
		raw, f := encodeRecord(record)
		if f != nil {
			return f
		}
		return m.store.Replace(rolesFile, raw)
	})
}

// planRecord mirrors CaseStore.role_record.
func (m *Manager) planRecord(plan string, alternate bool) object {
	pair, note := rolePlans[plan], "担当予定です。編集権（.editing）とは別に管理します。"
	if alternate {
		note += "交互：実装担当が番を終えて（--turn-done）編集権を返すと、基盤が実装とレビューを入れ替えます。"
	}
	return object{
		"case_id": m.caseID(), "plan": plan, "implementer": pair[0], "reviewer": pair[1],
		"alternate": alternate, "updated_at": stamp(), "schema_version": json.Number("1"), "note": note,
	}
}

type roles struct {
	plan      string
	alternate bool
	saved     bool
	turnClaim string
	warning   string
}

// readRoles mirrors CaseStore.roles. A missing file is the unsaved default.
func (m *Manager) readRoles() roles {
	return m.decodeRoles(m.store.Read(rolesFile))
}

func (m *Manager) decodeRoles(raw []byte, err error) roles {
	def := roles{plan: "codex-implements"}
	if errors.Is(err, fs.ErrNotExist) {
		return def
	}
	warn := func(why string) roles {
		def.warning = "ROLES.json を読み取れません（" + why + "）。既定値を表示しています。"
		return def
	}
	if errors.Is(err, casestore.ErrTooLarge) {
		return warn("200KBを超えています")
	}
	if err != nil {
		return warn(err.Error())
	}
	v, f := decodeRecord(raw)
	if f != nil {
		return warn("JSONとして読み取れません")
	}
	data, ok := v.(object)
	plan, _ := str(data, "plan")
	pair, known := rolePlans[plan]
	alternate, altOK := false, true
	if a, present := data["alternate"]; present {
		alternate, altOK = a.(bool)
	}
	if !ok || data["case_id"] != m.caseID() || !isOne(data["schema_version"]) || !known ||
		data["implementer"] != pair[0] || data["reviewer"] != pair[1] || !altOK {
		return warn("形式・案件IDが一致しません")
	}
	turn, _ := str(data, turnClaimKey)
	return roles{plan: plan, alternate: alternate, saved: true, turnClaim: turn}
}

// Assignment is the planned split of the work. A case without a saved plan has the default.
type Assignment struct {
	Implementer, Reviewer string
	Alternate             bool
	Warning               string // Not empty: the plan could not be read, and the names are the default.
}

// Assignment reads the plan without changing it.
func (m *Manager) Assignment() Assignment {
	return assignment(m.readRoles())
}

// AssignmentSnapshot pairs the displayed choices with their revision.
// An empty revision disables changes when the file cannot be read.
func (m *Manager) AssignmentSnapshot() (Assignment, string) {
	return m.assignmentSnapshot(m.store.Read)
}

func (m *Manager) assignmentSnapshot(read func(string) ([]byte, error)) (Assignment, string) {
	r, revision, err := m.planSnapshot(read)
	if err != nil {
		return assignment(m.decodeRoles(nil, err)), ""
	}
	return assignment(r), revision
}

func assignment(r roles) Assignment {
	pair := rolePlans[r.plan]
	return Assignment{Implementer: pair[0], Reviewer: pair[1], Alternate: r.alternate, Warning: r.warning}
}

// isOne mirrors Python's value == 1 for JSON values: 1, 1.0 and true.
func isOne(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case json.Number:
		f, _ := x.Float64() // Out of range is infinite, so never 1.
		return f == 1
	}
	return false
}

// rotate mirrors CaseStore.rotate_roles, keyed by the finishing claim. Without a claim the
// caller has compared the revision. ok is false only if a due swap could not be saved.
func (m *Manager) rotate(agent, claim string) (note string, ok bool) {
	r := m.readRoles()
	if r.warning != "" {
		return "交互：" + r.warning + "担当予定は入れ替えていません。", true
	}
	if !r.alternate || !r.saved {
		return "", true
	}
	pair := rolePlans[r.plan]
	if claim != "" && r.turnClaim == claim {
		// This claim already rotated the plan (a release that ended before removing the
		// claim). The plan now names the next implementer.
		return fmt.Sprintf("交互：この編集権の番の終了で入れ替え済みです（次の実装担当は %s）。", pair[0]), true
	}
	due := agentSide(agent) == pair[0]
	if claim != "" {
		due = policy.CanRotate(claim, r.turnClaim, agentSide(agent), pair[0])
	}
	if !due {
		return fmt.Sprintf("交互：終えた担当（%s）が今回の実装担当（%s）ではないため、担当予定は入れ替えていません。",
			plain(agent), pair[0]), true
	}
	next := "codex-implements"
	if r.plan == "codex-implements" {
		next = "claude-implements"
	}
	record := m.planRecord(next, true)
	record["changed_by"] = "交互（" + agent + " の作業終了）"
	if claim == "" {
		claim = r.turnClaim
	}
	if claim != "" {
		record[turnClaimKey] = claim
	}
	raw, f := encodeRecord(record)
	if f == nil {
		if err := m.store.Replace(rolesFile, raw); err != nil {
			f = valueErr(err.Error())
		}
	}
	if f != nil {
		return "交互：担当予定を入れ替えられませんでした（" + f.Error() + "）。案件画面で確認してください。", false
	}
	return fmt.Sprintf("交互：次の実装担当は %s、レビュー担当は %s になりました。", pair[1], pair[0]), true
}

// ---- review copies ----------------------------------------------------------------------

// Review copies the selected case files into reviews\<id>.zip while the owner holds the
// gate, as CaseEditing.review does, and returns the review id. The files are held open
// without write sharing from the first check until the copy is published, so a file that
// a writer still has open is refused and no file can change during the copy.
func (m *Manager) Review(token string, paths []string) (string, error) {
	var id string
	err := m.store.WithLock(func() error {
		c, err := m.snapshot()
		if err != nil {
			return err
		}
		if _, f := c.requireOwner(token); f != nil {
			return f
		}
		type source struct {
			name string
			file io.ReadSeeker
			size int64
		}
		selected := map[string]int{}
		var sources []source
		defer func() {
			for _, s := range sources {
				s.file.(io.Closer).Close()
			}
		}()
		for _, rel := range paths {
			name, file, err := m.store.OpenSource(rel)
			if errors.Is(err, casestore.ErrName) {
				return valueErr("レビュー用コピーに指定できない場所です: " + rel)
			}
			if err != nil {
				return valueErr("案件内の通常ファイルを指定してください（書き込み中なら止めて再試行してください）: " + rel)
			}
			if strings.EqualFold(name, manifestName) {
				file.Close()
				return valueErr("REVIEW-MANIFEST.json は予約名です。")
			}
			info, err := file.Stat()
			if err != nil {
				file.Close()
				return err
			}
			key := strings.ToLower(name)
			if i, dup := selected[key]; dup {
				// The later spelling wins, as in the Python dictionary.
				sources[i].file.(io.Closer).Close()
				sources[i] = source{name, file, info.Size()}
				continue
			}
			selected[key] = len(sources)
			sources = append(sources, source{name, file, info.Size()})
		}
		if len(sources) == 0 {
			return valueErr("レビュー対象を1件以上指定してください。")
		}
		id = newID()
		return m.store.CreateStream("reviews/"+id+".zip", func(w io.Writer) error {
			archive := zip.NewWriter(w)
			hashes := map[string]string{}
			for _, s := range sources {
				entry, err := archive.CreateHeader(&zip.FileHeader{Name: s.name, Method: zip.Deflate})
				if err != nil {
					return err
				}
				digest := sha256.New()
				n, err := io.Copy(io.MultiWriter(entry, digest), s.file)
				if err != nil {
					return err
				}
				if n != s.size {
					return valueErr("コピー中に対象が変更されました。書き込みを止めて再試行してください: " + s.name)
				}
				hashes[s.name] = hex.EncodeToString(digest.Sum(nil))
			}
			manifest, err := json.MarshalIndent(struct {
				CaseID    string            `json:"case_id"`
				ReviewID  string            `json:"review_id"`
				CreatedAt string            `json:"created_at"`
				Files     map[string]string `json:"files"`
			}{m.caseID(), id, stamp(), hashes}, "", "  ")
			if err != nil {
				return err
			}
			if len(manifest) > maxBytes {
				return valueErr("レビュー対象を分けてください。マニフェストが大きすぎます。")
			}
			entry, err := archive.Create(manifestName)
			if err != nil {
				return err
			}
			if _, err := entry.Write(manifest); err != nil {
				return err
			}
			return archive.Close()
		})
	})
	if err != nil {
		return "", err
	}
	return id, nil
}

// ReviewNote records a reviewer's result for a review copy, as CaseEditing.review_note
// does: no claim is needed, and the note counts the files that changed (or became
// unreadable) since the copy. It returns the note name and that count.
func (m *Manager) ReviewNote(reviewID, agent, note string) (string, int, error) {
	if !recordID.MatchString(reviewID) {
		return "", 0, valueErr("レビューIDが不正です。")
	}
	if !utf8.ValidString(agent) || !utf8.ValidString(note) {
		return "", 0, &failure{"unicode", "担当名またはレビュー内容の文字コードが不正です。"}
	}
	agent, note = strip(protectText(agent)), strip(protectText(note))
	if agent == "" || textLength(agent) > 100 || note == "" || textLength(note) > 12000 {
		return "", 0, valueErr("担当名（100文字以内）とレビュー内容（12,000文字以内）は必須です。")
	}
	files, f := m.manifest(reviewID)
	if f != nil {
		return "", 0, f
	}
	changed := 0
	for name, digest := range files {
		if live, err := m.sourceDigest(plain(name)); err != nil || live != digest {
			changed++
		}
	}
	target := "reviews/" + reviewID + "-" + newID() + ".json"
	raw, f := encodeRecord(object{
		"case_id": m.caseID(), "review_id": reviewID, "agent": agent, "note": note,
		"created_at": stamp(), "changed_or_unreadable_at_report": json.Number(fmt.Sprint(changed)),
	})
	if f != nil {
		return "", 0, f
	}
	if err := m.store.Create(target, raw); err != nil {
		return "", 0, err
	}
	return target, changed, nil
}

// manifest reads REVIEW-MANIFEST.json of a review copy. Digests that are not strings are
// kept as "" so that they count as changed, as in Python.
func (m *Manager) manifest(reviewID string) (map[string]string, *failure) {
	file, err := m.store.OpenRecord("reviews/" + reviewID + ".zip")
	if err != nil {
		return nil, valueErr("対象のレビュー用コピーが見つかりません。")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, valueErr("レビュー用コピーを読み取れません。")
	}
	archive, err := zip.NewReader(file, info.Size())
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return nil, valueErr("レビュー用コピーを読み取れません。")
	}
	var entry *zip.File
	for _, item := range archive.File {
		if item.Name == manifestName {
			entry = item // the last entry wins, as in zipfile
		}
	}
	if entry == nil {
		return nil, valueErr("レビュー用コピーを読み取れません。")
	}
	stream, err := entry.Open()
	if err != nil {
		return nil, valueErr("レビュー用コピーを読み取れません。")
	}
	defer stream.Close()
	raw, err := io.ReadAll(io.LimitReader(stream, maxBytes+1))
	if err != nil {
		return nil, valueErr("レビュー用コピーを読み取れません。")
	}
	if len(raw) > maxBytes {
		return nil, valueErr("レビューのマニフェストが大きすぎます。")
	}
	v, f := decodeRecord(raw)
	if f != nil {
		return nil, f
	}
	data, ok := v.(object)
	listed, isObj := data["files"].(object)
	if !ok || data["case_id"] != m.caseID() || data["review_id"] != reviewID || !isObj {
		return nil, valueErr("レビューのマニフェストが一致しません。")
	}
	files := make(map[string]string, len(listed))
	for name, digest := range listed {
		files[name], _ = digest.(string)
	}
	return files, nil
}

func (m *Manager) sourceDigest(rel string) (string, error) {
	_, file, err := m.store.OpenSource(rel)
	if err != nil {
		return "", err
	}
	defer file.Close()
	digest := sha256.New()
	if _, err := io.Copy(digest, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

// ---- history ----------------------------------------------------------------------------

// Recovery is one recovery record. Unfinished is true while the recovered claim is still
// the current owner (the recovery ended before it removed the claim).
type Recovery struct {
	Name, ClaimID, PreviousAgent, Since, Operator, Reason, CreatedAt string
	Unfinished                                                       bool
}

// ReviewEntry is one review note.
type ReviewEntry struct {
	Name, ReviewID, Agent, Note, CreatedAt string
	Changed                                int
}

// History is the audit history of a case: recoveries, review copies and review notes,
// oldest first. Records the Python client wrote are read the same way. A record that
// cannot be read is listed in Warnings and left unchanged.
type History struct {
	Recoveries []Recovery
	Copies     []string // review ids
	Notes      []ReviewEntry
	Warnings   []string
}

// History reads the audit history under the gate, so that it sees a consistent claim.
func (m *Manager) History() (*History, error) {
	h := &History{}
	err := m.store.WithLock(func() error {
		// An unreadable owner record only hides the "unfinished" mark.
		ownerClaim := ""
		if raw, err := m.store.Read(ownerFile); err == nil {
			if v, f := decodeRecord(raw); f == nil {
				if o, ok := v.(object); ok {
					ownerClaim, _ = str(o, "claim_id")
				}
			}
		}
		names, err := m.store.List(".editing")
		if err != nil {
			return err
		}
		for _, name := range names {
			fields, problem := m.readHistoryRecord(name, "claim_id", "previous_agent", "since", "operator", "reason", "created_at")
			if problem != "" {
				h.Warnings = append(h.Warnings, name+": "+problem)
				continue
			}
			r := Recovery{Name: name, ClaimID: fields["claim_id"], PreviousAgent: plain(fields["previous_agent"]),
				Since: fields["since"], Operator: plain(fields["operator"]), Reason: plain(fields["reason"]),
				CreatedAt: fields["created_at"]}
			r.Unfinished = ownerClaim != "" && ownerClaim == r.ClaimID
			h.Recoveries = append(h.Recoveries, r)
		}
		if names, err = m.store.List("reviews"); err != nil {
			return err
		}
		for _, name := range names {
			if strings.HasSuffix(name, ".zip") {
				h.Copies = append(h.Copies, strings.TrimSuffix(strings.TrimPrefix(name, "reviews/"), ".zip"))
				continue
			}
			fields, problem := m.readHistoryRecord(name, "case_id", "review_id", "agent", "note", "created_at")
			if problem == "" && fields["case_id"] != m.caseID() {
				problem = "案件IDが一致しません"
			}
			if problem != "" {
				h.Warnings = append(h.Warnings, name+": "+problem)
				continue
			}
			h.Notes = append(h.Notes, ReviewEntry{Name: name, ReviewID: fields["review_id"], Agent: plain(fields["agent"]),
				Note: plain(fields["note"]), CreatedAt: fields["created_at"], Changed: atoi(fields["changed_or_unreadable_at_report"])})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(h.Recoveries, func(i, j int) bool { return h.Recoveries[i].CreatedAt < h.Recoveries[j].CreatedAt })
	sort.SliceStable(h.Notes, func(i, j int) bool { return h.Notes[i].CreatedAt < h.Notes[j].CreatedAt })
	return h, nil
}

// readHistoryRecord reads a JSON object whose listed keys are strings. The count of a
// review note is read too, when present.
func (m *Manager) readHistoryRecord(name string, keys ...string) (map[string]string, string) {
	raw, err := m.store.Read(name)
	if err != nil {
		return nil, err.Error()
	}
	v, f := decodeRecord(raw)
	if f != nil {
		return nil, "JSONとして読み取れません"
	}
	data, ok := v.(object)
	if !ok {
		return nil, "形式が不正です"
	}
	fields := map[string]string{}
	for _, key := range keys {
		s, isStr := str(data, key)
		if !isStr {
			return nil, key + " がありません"
		}
		fields[key] = s
	}
	if n, isNum := data["changed_or_unreadable_at_report"].(json.Number); isNum {
		fields["changed_or_unreadable_at_report"] = n.String()
	}
	return fields, ""
}

// ---- helpers ----------------------------------------------------------------------------

func (m *Manager) caseID() string { return m.store.CaseID() }

// encodeRecord writes a record like write_new_json (UTF-8, indented). Text in protected
// form (see legacy_windows.go) is restored; lone surrogates cannot be saved.
func encodeRecord(value object) ([]byte, *failure) {
	raw, f := savedJSON(value)
	if f != nil {
		return nil, f
	}
	raw, lone := restore(raw)
	if lone {
		return nil, &failure{"unicode", "UTF-8で保存できない文字が含まれています。"}
	}
	if len(raw) > maxBytes {
		return nil, valueErr("保存する記録が200KBを超えています。内容を分けてください。")
	}
	return raw, nil
}

// plain turns protected text back into Go text for callers. A lone surrogate becomes U+FFFD.
func plain(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == 0 && i+1 < len(s) {
			switch s[i+1] {
			case 'z':
				b.WriteByte(0)
				i += 2
				continue
			case 's':
				if i+6 <= len(s) {
					b.WriteRune(utf8.RuneError)
					i += 6
					continue
				}
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func atoi(s string) int {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return n
		}
		n = n*10 + int(r-'0')
	}
	return n
}
