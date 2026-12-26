package batch

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"unicode/utf8"
)

type Batch struct {
	SchemaVersion int    `json:"schema_version"`
	Items         []Item `json:"items"`
}

type Item struct {
	Key          string   `json:"key"`
	Title        string   `json:"title"`
	Objective    string   `json:"objective"`
	Acceptance   string   `json:"acceptance"`
	Quote        string   `json:"quote"`
	DependsOn    []string `json:"depends_on"`
	ExistingCase string   `json:"existing_case"`
	Action       string   `json:"action"`
}

var keyPattern = regexp.MustCompile("^[a-z0-9-]{1,40}$")
var casePattern = regexp.MustCompile("^case-[0-9a-f]{32}$")

// Consume each exact field name once, before decoding its value.
func object(raw []byte, fields map[string]any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return fmt.Errorf("JSON オブジェクトが必要です")
	}
	for d.More() {
		token, err := d.Token()
		name, ok := token.(string)
		if err != nil || !ok {
			return fmt.Errorf("項目名が不正です")
		}
		dst, ok := fields[name]
		if !ok {
			return fmt.Errorf("未知または重複した項目です（%s）", name)
		}
		delete(fields, name)
		var value json.RawMessage
		if d.Decode(&value) != nil || string(value) == "null" || json.Unmarshal(value, dst) != nil {
			return fmt.Errorf("%s の値が不正です", name)
		}
	}
	if token, err := d.Token(); err != nil || token != json.Delim('}') {
		return fmt.Errorf("オブジェクトの末尾が不正です")
	}
	if _, err := d.Token(); err != io.EOF {
		return fmt.Errorf("JSON の後に余分な内容があります")
	}
	if len(fields) != 0 {
		return fmt.Errorf("必須項目が不足しています")
	}
	return nil
}

func Parse(raw []byte) (Batch, error) {
	if len(raw) > 256*1024 {
		return Batch{}, fmt.Errorf("入力が256KBを超えています")
	}
	if !utf8.Valid(raw) {
		return Batch{}, fmt.Errorf("UTF-8 が不正です")
	}
	var b Batch
	var items []json.RawMessage
	if err := object(raw, map[string]any{"schema_version": &b.SchemaVersion, "items": &items}); err != nil {
		return Batch{}, err
	}
	if b.SchemaVersion != 1 {
		return Batch{}, fmt.Errorf("schema_version は1を指定してください")
	}
	if len(items) < 1 || len(items) > 30 {
		return Batch{}, fmt.Errorf("items は1〜30件を指定してください")
	}
	for i, rawItem := range items {
		var x Item
		var deps []*string
		err := object(rawItem, map[string]any{
			"key": &x.Key, "title": &x.Title, "objective": &x.Objective, "acceptance": &x.Acceptance,
			"quote": &x.Quote, "depends_on": &deps, "existing_case": &x.ExistingCase, "action": &x.Action,
		})
		if err != nil {
			return Batch{}, fmt.Errorf("%d件目の%s", i+1, err)
		}
		x.DependsOn = make([]string, len(deps))
		for j, key := range deps {
			if key == nil || !keyPattern.MatchString(*key) {
				return Batch{}, fmt.Errorf("%d件目の依存先キーが不正です", i+1)
			}
			x.DependsOn[j] = *key
		}
		if !keyPattern.MatchString(x.Key) {
			return Batch{}, fmt.Errorf("%d件目のキーが不正です", i+1)
		}
		if x.ExistingCase != "" && !casePattern.MatchString(x.ExistingCase) {
			return Batch{}, fmt.Errorf("%d件目の案件IDが不正です", i+1)
		}
		if x.Action != "create" && x.Action != "update" && x.Action != "stop" {
			return Batch{}, fmt.Errorf("%d件目の操作が不正です", i+1)
		}
		b.Items = append(b.Items, x)
	}
	return b, nil
}
