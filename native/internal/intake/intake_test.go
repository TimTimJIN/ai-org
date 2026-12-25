package intake

import (
	"bytes"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	const valid = `{"schema_version":1,"explicit":[{"text":"保存","quote":"保存する"}],"assumed":[{"text":"形式","basis":"前例","impact":"medium"}],"open":[{"question":"期間","impact":"low","default":"一年","reversible":false}]}`
	change := func(from, to string) string { return strings.Replace(valid, from, to, 1) }
	limit := valid + strings.Repeat(" ", 256*1024-len(valid))
	want := Record{1, []Explicit{{"保存", "保存する"}}, []Assumed{{"形式", "前例", "medium"}}, []Open{{"期間", "low", "一年", false}}}
	for _, tc := range []struct {
		name, raw string
		ok        bool
	}{
		{"正常", valid, true}, {"上限", limit, true}, {"超過", limit + " ", false},
		{"空", "", false}, {"配列", "[]", false}, {"不足", "{}", false},
		{"連結", valid + valid, false}, {"末尾", valid + "!", false}, {"途中", valid[:len(valid)-1], false},
		{"文字コード", change("保存", "\xff"), false},
		{"版", change(":1", ":2"), false}, {"型", change("false", `"false"`), false},
		{"配列なし", change(`"explicit":[`, `"explicit":null,"extra":[`), false},
		{"未知", change(`"text"`, `"x":0,"text"`), false},
		{"大文字", change("quote", "Quote"), false},
		{"重複", change(":1", `:1,"schema_version":1`), false},
		{"大小混在", change(`"text"`, `"Text":"別","text"`), false},
		{"エスケープ", change(`"text"`, `"te\u0078t":"別","text"`), false},
		{"影響度", change("medium", "HIGH"), false},
		{"空値", change("false", "null"), false},
		{"欠落", change(`,"reversible":false`, ""), false},
		{"配列型", `{"schema_version":1,"explicit":[],"assumed":[],"open":null}`, false},
		{"要素型", `{"schema_version":1,"explicit":[null],"assumed":[],"open":[]}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := []byte(tc.raw)
			got, err := Parse(raw)
			if (err == nil) != tc.ok || tc.ok && !reflect.DeepEqual(got, want) || !bytes.Equal(raw, []byte(tc.raw)) {
				t.Fatalf("結果 %v エラー %v", got, err)
			}
		})
	}
}

func TestCheck(t *testing.T) {
	quote := func(q string) Record { return Record{Explicit: []Explicit{{"条件", q}}} }
	low := Open{"未定", "low", "　", true}
	mid := Open{"固定", "medium", "案", false}
	high := Open{"公開", "high", "案", true}
	next := Open{"削除", "medium", "案", false}
	proceed := Open{"色", "medium", "青", true}
	mixed := Record{Assumed: []Assumed{{"費用", "見積", "high"}, {"形", "例", "low"}}, Open: []Open{low, mid, high, next, proceed}}
	for _, tc := range []struct {
		name, request string
		r             Record
		problems      int
		ask, proceed  []Open
		uncovered     []string
		ready         bool
	}{
		{"二文字", "保存。", quote("保存"), 0, nil, nil, nil, true},
		{"複数文", "保存。\r\n表示。 検索\n印刷", quote("保存。\r\n表示"), 0, nil, nil, []string{"検索", "印刷"}, false},
		{"部分引用", "保存する", quote("保存"), 0, nil, nil, []string{"保存する"}, false},
		{"不一致", "保存", quote(" 保存"), 1, nil, nil, []string{"保存"}, false},
		{"一文字", "猫", quote("猫"), 1, nil, nil, []string{"猫"}, false},
		{"空白", "　　", quote("　　"), 1, nil, nil, nil, false},
		{"根拠不足", "", Record{Assumed: []Assumed{{"案", " ", "high"}}}, 1, []Open{{Question: "案（推測。根拠： ）", Impact: "high"}}, nil, nil, false},
		{"区分重複", "保存", Record{Explicit: []Explicit{{"保存", "保存"}}, Assumed: []Assumed{{"保存", "例", "medium"}}}, 1, nil, []Open{{Question: "保存（推測。根拠：例）", Impact: "medium"}}, nil, false},
		{"順序", "", mixed, 0, []Open{{Question: "費用（推測。根拠：見積）", Impact: "high"}, high, mid, next, low}, []Open{{Question: "形（推測。根拠：例）", Impact: "low"}, proceed}, nil, false},
		{"既定案", "", Record{Open: []Open{proceed}}, 0, nil, []Open{proceed}, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := Record{tc.r.SchemaVersion, slices.Clone(tc.r.Explicit), slices.Clone(tc.r.Assumed), slices.Clone(tc.r.Open)}
			got := Check(tc.request, tc.r)
			if len(got.Problems) != tc.problems || !slices.Equal(got.Ask, tc.ask) || !slices.Equal(got.Proceed, tc.proceed) || !slices.Equal(got.Uncovered, tc.uncovered) || got.Ready != tc.ready || !reflect.DeepEqual(tc.r, before) {
				t.Fatalf("結果 %+v 入力 %+v", got, tc.r)
			}
		})
	}
}
