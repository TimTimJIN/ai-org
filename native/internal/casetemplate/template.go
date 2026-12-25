// Package casetemplate reuses the criteria and checks of a kind of case for a new draft.
package casetemplate

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Field struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Required bool   `json:"required"`
}

type Template struct {
	SchemaVersion int      `json:"schema_version"`
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Revision      int      `json:"revision"`
	Title         string   `json:"title"`
	Objective     string   `json:"objective"`
	Acceptance    []string `json:"acceptance"`
	Checks        []string `json:"checks"`
	Fields        []Field  `json:"fields"`
}

type Draft struct {
	Title, Objective, Acceptance string
	Checks, Omitted              []string
	TemplateID                   string
	Revision                     int
}

// Check exact keys before decoding into case-insensitive Go structs.
func object(raw []byte, keys ...string) (map[string]json.RawMessage, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return nil, errors.New("JSON オブジェクトが必要です")
	}
	m := make(map[string]json.RawMessage)
	for d.More() {
		tok, err := d.Token()
		k, ok := tok.(string)
		if err != nil || !ok || m[k] != nil {
			return nil, errors.New("項目名が不正または重複しています")
		}
		var v json.RawMessage
		if d.Decode(&v) != nil || string(v) == "null" {
			return nil, fmt.Errorf("項目 %q の値が不正です", k)
		}
		m[k] = v
	}
	if tok, err := d.Token(); err != nil || tok != json.Delim('}') {
		return nil, errors.New("オブジェクトが閉じていません")
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errors.New("JSON の末尾に余分な内容があります")
	}
	for _, k := range keys {
		if m[k] == nil {
			return nil, fmt.Errorf("項目 %q がありません", k)
		}
	}
	if len(m) != len(keys) {
		return nil, errors.New("未知の項目があります")
	}
	return m, nil
}

func Parse(raw []byte) (Template, error) {
	if len(raw) > 64*1024 || !utf8.Valid(raw) {
		return Template{}, errors.New("64KB以内のUTF-8で指定してください")
	}
	m, err := object(raw, "schema_version", "id", "name", "revision", "title", "objective", "acceptance", "checks", "fields")
	if err != nil {
		return Template{}, err
	}
	var t Template
	if json.Unmarshal(raw, &t) != nil {
		return Template{}, errors.New("テンプレートの項目の型が不正です")
	}
	var fields []json.RawMessage
	if json.Unmarshal(m["fields"], &fields) != nil {
		return Template{}, errors.New("fields は配列で指定してください")
	}
	for _, f := range fields {
		if _, err := object(f, "key", "label", "required"); err != nil {
			return Template{}, err
		}
	}
	if _, err := validate(t); err != nil {
		return Template{}, err
	}
	return t, nil
}

var validID = regexp.MustCompile("^[a-z0-9-]{1,40}$")

func clean(s string) bool {
	return utf8.ValidString(s) && strings.TrimSpace(s) != "" && !strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
	})
}

// Only scan the original text, never a replacement.
func expand(s string, lookup func(string) (string, error)) (string, error) {
	var b strings.Builder
	for {
		before, rest, found := strings.Cut(s, "{{")
		b.WriteString(before)
		if !found {
			return b.String(), nil
		}
		key, tail, closed := strings.Cut(rest, "}}")
		if !closed {
			return "", errors.New("置換記号が閉じていません")
		}
		v, err := lookup(key)
		if err != nil {
			return "", err
		}
		b.WriteString(v)
		s = tail
	}
}

func validate(t Template) (map[string]bool, error) {
	if t.SchemaVersion != 1 || !validID.MatchString(t.ID) || t.Revision < 1 || !clean(t.Name) {
		return nil, errors.New("版、識別子または名称が不正です")
	}
	if len(t.Acceptance) == 0 || len(t.Checks) == 0 {
		return nil, errors.New("完成条件と確認手順は各1件以上必要です")
	}
	required := make(map[string]bool)
	for _, f := range t.Fields {
		if _, exists := required[f.Key]; exists || !clean(f.Key) || strings.ContainsAny(f.Key, "{}") || !clean(f.Label) {
			return nil, errors.New("入力欄の定義が不正または重複しています")
		}
		required[f.Key] = f.Required
	}
	used := make(map[string]bool)
	for i, group := range [][]string{{t.Title, t.Objective}, t.Acceptance, t.Checks} {
		for _, s := range group {
			if !clean(s) {
				return nil, errors.New("文は空白以外の文字を含む1行で指定してください")
			}
			_, err := expand(s, func(key string) (string, error) {
				req, ok := required[key]
				if !ok {
					return "", fmt.Errorf("未定義の入力欄です（%s）", key)
				}
				if i == 0 && !req {
					return "", errors.New("件名と目的に任意の入力欄は使えません")
				}
				used[key] = true
				return "", nil
			})
			if err != nil {
				return nil, err
			}
		}
	}
	if len(used) != len(required) {
		return nil, errors.New("使われていない入力欄があります")
	}
	return required, nil
}

func Apply(t Template, values map[string]string) (Draft, error) {
	required, err := validate(t)
	if err != nil {
		return Draft{}, err
	}
	for k, v := range values {
		if _, ok := required[k]; !ok {
			return Draft{}, fmt.Errorf("未定義の値です（%s）", k)
		}
		if v != "" && (!clean(v) || utf8.RuneCountInString(v) > 1000) {
			return Draft{}, fmt.Errorf("値は空白だけでない1000字以内の1行で指定してください（%s）", k)
		}
	}
	for _, f := range t.Fields {
		if f.Required && values[f.Key] == "" {
			return Draft{}, fmt.Errorf("必須の値がありません（%s）", f.Key)
		}
	}
	d := Draft{TemplateID: t.ID, Revision: t.Revision}
	render := func(s string) string {
		missing := false
		line, _ := expand(s, func(k string) (string, error) {
			if values[k] == "" {
				missing = true
			}
			return values[k], nil
		})
		if missing {
			d.Omitted = append(d.Omitted, s)
			return ""
		}
		return line
	}
	d.Title = render(t.Title)
	d.Objective = render(t.Objective)
	var lines []string
	for _, s := range t.Acceptance {
		if line := strings.TrimSpace(render(s)); line != "" {
			if !strings.HasSuffix(line, "。") {
				line += "。"
			}
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		return Draft{}, errors.New("省略後に完成条件が残りません")
	}
	d.Acceptance = strings.Join(lines, "\n")
	for _, s := range t.Checks {
		if line := render(s); line != "" {
			d.Checks = append(d.Checks, line)
		}
	}
	return d, nil
}
