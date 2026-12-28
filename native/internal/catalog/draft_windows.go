// Package catalog manages cases and immutable inbox entries.
package catalog

import (
	"ai-org/native/internal/casestore"
	"bytes"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type Record = map[string]any
type Catalog struct{ Cases string }

//go:embed guide.md
var guide []byte

const initial = "# 作業状況\n\n状態: 未着手（案件を準備済み・AI未起動）\n担当: 未設定\n\n## 成果物\n未作成\n\n## 検証・レビュー\n未実施\n\n## 反映済みコメント\nなし\n\n## 次の作業\nTASK.jsonを読み、目的と受け入れ条件を確認する。\n"

var recordID = regexp.MustCompile(`^[0-9a-f]{32}$`)
var control = regexp.MustCompile(`[\x00-\x08\x0b\x0c\x0e-\x1f\x7f]`)

func newID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&15 | 64
	b[8] = b[8]&63 | 128
	return hex.EncodeToString(b[:])
}
func stamp() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000000+00:00") }
func trim(s string) string {
	return strings.TrimFunc(s, func(r rune) bool { return unicode.IsSpace(r) || r >= 28 && r <= 31 })
}
func valid(s string, n int) bool {
	return s != "" && utf8.ValidString(s) && utf8.RuneCountInString(s) <= n
}

// encoding/json substitutes malformed surrogates. Reject them before decoding.
func ValidJSONEscapes(b []byte) bool {
	for i := 0; i < len(b); i++ {
		if b[i] != '\\' {
			continue
		}
		i++
		if i+4 >= len(b) || b[i] != 'u' {
			continue
		}
		var word [2]byte
		if _, e := hex.Decode(word[:], b[i+1:i+5]); e != nil {
			return false
		}
		if word[0] < 0xd8 || word[0] > 0xdf {
			continue
		}
		if word[0] >= 0xdc || i+10 >= len(b) || string(b[i+5:i+7]) != "\\u" {
			return false
		}
		if _, e := hex.Decode(word[:], b[i+7:i+11]); e != nil || word[0] < 0xdc || word[0] > 0xdf {
			return false
		}
		i += 10
	}
	return true
}

func ParseDraft(b []byte) (map[string]string, error) {
	bad := errors.New("下書きの形式または案件名・依頼内容・完成の目安が不正です。")
	if len(b) > casestore.MaxBytes {
		return nil, casestore.ErrTooLarge
	}
	if !utf8.Valid(b) || !ValidJSONEscapes(b) {
		return nil, bad
	}
	d := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(b, []byte{0xef, 0xbb, 0xbf})))
	if t, e := d.Token(); e != nil || t != json.Delim('{') {
		return nil, bad
	}
	fields := map[string]string{}
	for d.More() {
		k, e := d.Token()
		if e != nil {
			return nil, bad
		}
		key, ok := k.(string)
		if !ok || key != "title" && key != "objective" && key != "acceptance" {
			return nil, bad
		}
		if _, dup := fields[key]; dup {
			return nil, bad
		}
		v, e := d.Token()
		s, ok := v.(string)
		if e != nil || !ok {
			return nil, bad
		}
		s = trim(s)
		if control.MatchString(s) {
			return nil, bad
		}
		fields[key] = s
	}
	if t, e := d.Token(); e != nil || t != json.Delim('}') {
		return nil, bad
	}
	if _, e := d.Token(); e != io.EOF {
		return nil, bad
	}
	if !valid(fields["title"], 100) || strings.ContainsAny(fields["title"], "\r\n\t") || !valid(fields["objective"], 12000) || utf8.RuneCountInString(fields["acceptance"]) > 12000 {
		return nil, bad
	}
	if _, ok := fields["acceptance"]; !ok {
		fields["acceptance"] = ""
	}
	return fields, nil
}

func (c Catalog) Queue(b []byte) (string, error) {
	fields, e := ParseDraft(b)
	if e != nil {
		return "", e
	}
	raw, e := encode(fields)
	if e != nil {
		return "", e
	}
	id := newID()
	return id, casestore.PublishDraft(c.Cases, id, raw)
}
func encode(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if e := enc.Encode(v); e != nil {
		return nil, e
	}
	if b.Len() > casestore.MaxBytes {
		return nil, casestore.ErrTooLarge
	}
	return b.Bytes(), nil
}
func (c Catalog) Confirm(id, agent, plan string, alternate bool) (Record, error) {
	return c.ConfirmVia(id, agent, plan, alternate, "confirm-draft")
}
func (c Catalog) ConfirmVia(id, agent, plan string, alternate bool, via string) (Record, error) {
	if via != "confirm-draft" && via != "mcp confirm_case" {
		return nil, errors.New("確定経路が不正です。")
	}
	agent = trim(agent)
	if !valid(agent, 200) || strings.IndexFunc(agent, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) >= 0 {
		return nil, errors.New("確定した担当名が不正です。")
	}
	raw, e := casestore.ReadDraft(c.Cases, id)
	if e != nil {
		return nil, e
	}
	return c.create(raw, id, agent, plan, alternate, via)
}
func (c Catalog) Create(raw []byte, plan string, alternate bool) (Record, error) {
	return c.create(raw, newID(), "", plan, alternate, "")
}
func (c Catalog) create(raw []byte, key, agent, plan string, alternate bool, via string) (Record, error) {
	fields, e := ParseDraft(raw)
	if e != nil {
		return nil, e
	}
	impl, review := "Codex", "Claude Code"
	switch plan {
	case "codex-implements":
	case "claude-implements":
		impl, review = review, impl
	default:
		return nil, errors.New("担当予定が不正です。")
	}
	id := "case-" + key
	if _, e = os.Lstat(filepath.Join(c.Cases, id)); !errors.Is(e, os.ErrNotExist) {
		if e != nil {
			return nil, e
		}
		return nil, os.ErrExist
	}
	task := Record{"id": id, "title": fields["title"], "objective": fields["objective"], "acceptance": fields["acceptance"], "created_at": stamp(), "schema_version": 1}
	roles := Record{"case_id": id, "plan": plan, "implementer": impl, "reviewer": review, "alternate": alternate, "updated_at": stamp(), "schema_version": 1, "note": "担当予定です。編集権（.editing）とは別に管理します。"}
	if agent != "" {
		task["confirmed_by"] = Record{"agent": agent, "via": via}
		roles["changed_by"] = agent
	}
	t, e := encode(task)
	if e != nil {
		return nil, e
	}
	r, e := encode(roles)
	if e != nil {
		return nil, e
	}
	if e = casestore.PublishCase(c.Cases, id, t, r, guide, []byte(initial), []byte("# 案件の共通指示\n\n@AGENTS.md\n")); e != nil {
		return nil, e
	}
	return task, nil
}

// CreateReviewed publishes the reviewed snapshot without reopening the inbox.
func (c Catalog) CreateReviewed(id string, fields map[string]string) (Record, error) {
	if !recordID.MatchString(id) {
		return nil, errors.New("invalid draft ID")
	}
	raw, e := json.Marshal(fields)
	if e != nil {
		return nil, e
	}
	return c.create(raw, id, "local-operator", "codex-implements", true, "confirm-draft")
}

// PendingDrafts returns only inbox notices, without scanning every case.
func (c Catalog) PendingDrafts() []Attention { return c.draftAttention() }

// CreateFromInbox binds the edited form to the exact immutable draft opened
// by the user. PublishCase rejects a concurrent confirmation of the same ID.
func (c Catalog) CreateFromInbox(id string, original, edited []byte, plan string, alternate bool) (Record, error) {
	if !recordID.MatchString(id) {
		return nil, errors.New("下書きIDが不正です。")
	}
	raw, err := casestore.ReadDraft(c.Cases, id)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(raw, original) {
		return nil, errors.New("下書きが変更されています。もう一度開いてください。")
	}
	if _, err = ParseDraft(raw); err != nil {
		return nil, err
	}
	return c.create(edited, id, "", plan, alternate, "")
}
