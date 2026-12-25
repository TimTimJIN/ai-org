package casetemplate

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

const sample = `{"schema_version":1,"id":"a","name":"開発","revision":2,"title":"{{x}}","objective":"{{x}}{{x}}","acceptance":["条件","{{x}}。","{{x}}と{{y}}"],"checks":["{{y}}確認","試験"],"fields":[{"key":"x","label":"対象","required":true},{"key":"y","label":"補足","required":false}]}`

func TestParse(t *testing.T) {
	limit := sample + strings.Repeat(" ", 65536-len(sample))
	for _, tc := range []struct {
		old, new string
		valid    bool
	}{
		{sample, limit, true}, {sample, limit + " ", false}, {sample, "[]", false}, {sample, "", false},
		{sample, sample + "{}", false}, {sample, sample + "!", false}, {sample, sample[:len(sample)-1], false},
		{"開発", "\xff", false}, {`"id"`, `"ID"`, false},
		{`"id"`, `"z":1,"id"`, false}, {`"id"`, `"ID":"b","id"`, false},
		{`"id"`, `"\u0069d":"b","id"`, false},
		{`"key"`, `"key":"z","key"`, false}, {`"key"`, `"KEY":"z","key"`, false},
		{`"key"`, `"extra":1,"key"`, false}, {`,"required":false`, "", false},
		{"false", "null", false}, {"version\":1", "version\":2", false},
		{`"a"`, `""`, false}, {`"a"`, `"A"`, false}, {"a\"", strings.Repeat("a", 40) + "\"", true},
		{"a\"", strings.Repeat("a", 41) + "\"", false}, {"2", "0", false}, {"2", "1.5", false},
		{`["{{y}}確認","試験"]`, "[]", false}, {`["条件","{{x}}。","{{x}}と{{y}}"]`, "[]", false},
		{`"条件"`, "null", false}, {"条件", `行\n行`, false},
		{"{{x}}", "{{z}}", false}, {"{{x}}", "{{x", false}, {"{{x}}", "{{y}}", false},
		{"{{x}}{{x}}", "{{y}}", false}, {"{{y}}", "固定", false}, {`"y"`, `"x"`, false},
	} {
		raw := strings.ReplaceAll(sample, tc.old, tc.new)
		if _, err := Parse([]byte(raw)); (err == nil) != tc.valid {
			t.Errorf("置換 %q → %.50q: %v", tc.old, tc.new, err)
		}
	}
}

func TestApply(t *testing.T) {
	tmpl, err := Parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		values map[string]string
		want   Draft
	}{
		{map[string]string{"x": "{{y}}", "y": "値"}, Draft{"{{y}}", "{{y}}{{y}}", "条件。\n{{y}}。\n{{y}}と値。", []string{"値確認", "試験"}, nil, "a", 2}},
		{map[string]string{"x": "甲"}, Draft{"甲", "甲甲", "条件。\n甲。", []string{"試験"}, []string{"{{x}}と{{y}}", "{{y}}確認"}, "a", 2}},
	} {
		before, _ := json.Marshal([]any{tmpl, tc.values})
		got, err := Apply(tmpl, tc.values)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%+v %v", got, err)
		}
		after, _ := json.Marshal([]any{tmpl, tc.values})
		if string(before) != string(after) {
			t.Error("入力が変化しました")
		}
	}
	for _, tc := range []struct {
		values map[string]string
		valid  bool
	}{
		{nil, false}, {map[string]string{"x": ""}, false}, {map[string]string{"x": " "}, false},
		{map[string]string{"x": "甲", "z": "乙"}, false}, {map[string]string{"x": "甲", "y": "\n"}, false},
		{map[string]string{"x": "甲\u0085"}, false}, {map[string]string{"x": "\xff"}, false},
		{map[string]string{"x": strings.Repeat("猫", 1000)}, true},
		{map[string]string{"x": strings.Repeat("猫", 1001)}, false},
	} {
		if _, err := Apply(tmpl, tc.values); (err == nil) != tc.valid {
			t.Errorf("値の検証結果が想定外です %v", err)
		}
	}
	tmpl.Acceptance = []string{"{{y}}"}
	if _, err := Apply(tmpl, map[string]string{"x": "甲"}); err == nil {
		t.Error("完成条件が残りません")
	}
	if _, err := Apply(Template{}, nil); err == nil {
		t.Error("空の定義を受理しました")
	}
}

func TestBuiltin(t *testing.T) {
	all := Builtin()
	if len(all) != 4 {
		t.Fatal(len(all))
	}
	for i, name := range []string{"開発", "調査", "資料作成", "ウェブページ"} {
		raw, err := json.Marshal(all[i])
		if err != nil {
			t.Fatal(err)
		}
		tmpl, err := Parse(raw)
		if err != nil || tmpl.Name != name {
			t.Fatalf("%s %v", name, err)
		}
		d, err := Apply(tmpl, map[string]string{"subject": "対象"})
		if err != nil || len(d.Checks) == 0 {
			t.Fatal(name, err)
		}
		if name == "ウェブページ" {
			for _, word := range []string{"PC", "スマートフォン", "実績", "金額", "公開前", "利用者の承認"} {
				if !strings.Contains(d.Acceptance, word) {
					t.Error(word)
				}
			}
		}
		all[i].Fields[0].Key = "変更"
		if Builtin()[i].Fields[0].Key != "subject" {
			t.Error("定義が共有されています")
		}
	}
}
