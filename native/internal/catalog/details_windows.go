package catalog

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

func object(raw []byte) (Record, error) {
	var r Record
	if !utf8.Valid(raw) || !ValidJSONEscapes(raw) || json.Unmarshal(raw, &r) != nil || r == nil {
		return nil, errors.New("記録の形式が不正です。")
	}
	return r, nil
}

func task(s *casestore.Store) (Record, error) {
	b, e := s.SourceText("TASK.json")
	if e != nil {
		return nil, e
	}
	r, e := object(b)
	if e != nil {
		return nil, e
	}
	if r["id"] != s.CaseID() || r["schema_version"] != float64(1) {
		return nil, casestore.ErrCase
	}
	for _, key := range []string{"title", "objective", "acceptance", "created_at"} {
		if _, ok := r[key].(string); !ok {
			return nil, casestore.ErrCase
		}
	}
	return r, nil
}
func (c Catalog) Read(id string) (Record, error) {
	s, e := casestore.Open(c.Cases, id)
	if e != nil {
		return nil, e
	}
	defer s.Close()
	return task(s)
}
func (c Catalog) Search(query string) (Record, error) {
	entries, e := os.ReadDir(c.Cases)
	if e != nil {
		return nil, e
	}
	tasks := []Record{}
	warnings := []string{}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "case-") {
			continue
		}
		r, e := c.Read(entry.Name())
		if e != nil {
			warnings = append(warnings, entry.Name()+" 読み取り失敗")
			continue
		}
		if strings.Contains(strings.ToLower(fmt.Sprint(r["id"], " ", r["title"], " ", r["objective"], " ", r["acceptance"])), strings.ToLower(query)) {
			tasks = append(tasks, r)
		}
	}
	sort.SliceStable(tasks, func(i, j int) bool { return tasks[i]["created_at"].(string) > tasks[j]["created_at"].(string) })
	return Record{"cases": tasks, "warnings": warnings}, nil
}
func (c Catalog) DraftStatus(key string) (Record, error) {
	if _, e := casestore.ReadDraft(c.Cases, key); e != nil {
		return nil, e
	}
	id := "case-" + key
	dir := filepath.Join(c.Cases, id)
	if _, e := os.Lstat(dir); errors.Is(e, os.ErrNotExist) {
		return Record{"draft_id": key, "status": "pending"}, nil
	}
	s, e := casestore.Open(c.Cases, id)
	if e != nil {
		return nil, e
	}
	defer s.Close()
	t, e := task(s)
	if e != nil {
		return nil, e
	}
	role, e := s.Read("ROLES.json")
	if e != nil {
		return nil, e
	}
	r, e := object(role)
	if e != nil {
		return nil, e
	}
	impl, rev := "Codex", "Claude Code"
	if r["plan"] == "claude-implements" {
		impl, rev = rev, impl
	} else if r["plan"] != "codex-implements" {
		return nil, casestore.ErrCase
	}
	if r["case_id"] != id || r["implementer"] != impl || r["reviewer"] != rev || r["schema_version"] != float64(1) {
		return nil, casestore.ErrCase
	}
	if alt, exists := r["alternate"]; exists {
		if _, ok := alt.(bool); !ok {
			return nil, casestore.ErrCase
		}
	}
	view, e := editing.New(s).Observe()
	if e != nil {
		return nil, e
	}
	return Record{"status": "created", "draft_id": key, "case_id": id, "folder": dir, "title": t["title"], "implementer": impl, "reviewer": rev, "work_phase": view.Phase}, nil
}

func (c Catalog) Feedback(id, message string) (Record, error) {
	message = trim(message)
	if !valid(message, 12000) {
		return nil, errors.New("コメントを1〜12,000文字で入力してください。")
	}
	s, e := casestore.Open(c.Cases, id)
	if e != nil {
		return nil, e
	}
	defer s.Close()
	key := newID()
	r := Record{"id": key, "case_id": id, "message": message, "created_at": stamp(), "source": "local-user-entry"}
	b, e := encode(r)
	if e != nil {
		return nil, e
	}
	return r, s.Create("feedback/"+key+".json", b)
}
func comment(s *casestore.Store, key string) (Record, string, error) {
	if !recordID.MatchString(key) {
		return nil, "", casestore.ErrName
	}
	raw, e := s.Read("feedback/" + key + ".json")
	if e != nil {
		return nil, "", e
	}
	r, e := object(raw)
	if e != nil {
		return nil, "", e
	}
	_, when := r["created_at"].(string)
	_, msg := r["message"].(string)
	if !when || !msg || r["case_id"] != s.CaseID() || r["id"] != key {
		return nil, "", errors.New("コメントの形式・案件IDが不正です。")
	}
	return r, fmt.Sprintf("%x", sha256.Sum256(raw)), nil
}

func (c Catalog) Acknowledge(id, key, agent, note string) (Record, error) {
	agent, note = trim(agent), trim(note)
	if !valid(agent, 100) || !valid(note, 12000) {
		return nil, errors.New("担当名と反映内容を確認してください。")
	}
	s, e := casestore.Open(c.Cases, id)
	if e != nil {
		return nil, e
	}
	defer s.Close()
	_, digest, e := comment(s, key)
	if e != nil {
		return nil, e
	}
	r := Record{"case_id": id, "comment_id": key, "comment_hash": digest, "agent": agent, "note": note, "created_at": stamp(), "status": "reported"}
	b, e := encode(r)
	if e != nil {
		return nil, e
	}
	return r, s.Create("feedback/applied/"+key+".json", b)
}

func (c Catalog) Details(id string) (Record, error) {
	s, e := casestore.Open(c.Cases, id)
	if e != nil {
		return nil, e
	}
	defer s.Close()
	t, e := task(s)
	if e != nil {
		return nil, e
	}
	status, e := s.SourceText("STATUS.md")
	if e != nil {
		return nil, e
	}
	if !utf8.Valid(status) {
		return nil, errors.New("STATUS.md の文字コードが不正です。")
	}
	comments, warnings, e := feedback(s)
	if e != nil {
		return nil, e
	}
	return Record{"task": t, "status": string(status), "comments": comments, "warnings": warnings}, nil
}

// feedback reads the comments with the report of each, oldest first.
func feedback(s *casestore.Store) ([]Record, []string, error) {
	names, e := s.List("feedback")
	if e != nil {
		return nil, nil, e
	}
	comments := []Record{}
	warnings := []string{}
	for _, name := range names {
		key := strings.TrimSuffix(strings.TrimPrefix(name, "feedback/"), ".json")
		r, digest, e := comment(s, key)
		if e != nil {
			return nil, nil, e
		}
		delete(r, "report")
		r["application"] = "未報告"
		raw, e := s.Read("feedback/applied/" + key + ".json")
		if !errors.Is(e, os.ErrNotExist) {
			receipt, err := object(raw)
			ok := e == nil && err == nil && receipt["case_id"] == s.CaseID() && receipt["comment_id"] == key && receipt["comment_hash"] == digest && receipt["status"] == "reported"
			for _, k := range []string{"agent", "note", "created_at"} {
				v, _ := receipt[k].(string)
				ok = ok && v != ""
			}
			if ok {
				r["report"] = receipt
				r["application"] = "担当の反映報告あり（未検証）"
			} else {
				warnings = append(warnings, "反映報告を確認できません "+key)
			}
		}
		comments = append(comments, r)
	}
	sort.SliceStable(comments, func(i, j int) bool { return comments[i]["created_at"].(string) < comments[j]["created_at"].(string) })
	return comments, warnings, nil
}
