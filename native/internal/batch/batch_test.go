package batch

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const id = "case-0123456789abcdef0123456789abcdef"

func TestParse(t *testing.T) {
	const item = `{"key":"a","title":"題","objective":"目的","acceptance":"条件","quote":"文","depends_on":[],"existing_case":"","action":"create"}`
	wrap := func(items string) string { return `{"schema_version":1,"items":[` + items + `]}` }
	raw := wrap(item)
	many := func(n int) string { return wrap(strings.Repeat(item+",", n-1) + item) }
	limit := raw + strings.Repeat(" ", 256*1024-len(raw))
	for _, tc := range []struct {
		name, input string
		ok          bool
	}{
		{"基本", raw, true}, {"30件", many(30), true}, {"31件", many(31), false}, {"空", wrap(""), false},
		{"上限", limit, true}, {"超過", limit + " ", false}, {"後続", raw + "{}", false}, {"末尾異常", raw + "!", false},
		{"不正UTF8", strings.Replace(raw, "題", "\xff", 1), false}, {"配列", "[]", false}, {"途中", raw[:len(raw)-1], false},
		{"重複", `{"items":[],` + raw[1:], false}, {"大小", `{"ITEMS":[],` + raw[1:], false},
		{"欠落", `{"items":[` + item + `]}`, false}, {"null項目", wrap("null"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte(tc.input)
			b, err := Parse(data)
			if (err == nil) != tc.ok || string(data) != tc.input {
				t.Fatalf("判定が不正です %v", err)
			}
			if tc.name == "基本" {
				got, _ := json.Marshal(b)
				if string(got) != raw {
					t.Fatal(string(got))
				}
			}
		})
	}
	for _, tc := range []struct {
		from, to string
		ok       bool
	}{
		{`"key"`, `"KEY"`, false}, {`"key"`, `"Key":"a","key"`, false}, {`"key"`, `"k\u0065y":"a","key"`, false},
		{`"title":"題",`, "", false}, {`"題"`, "null", false}, {`"目的"`, "1", false},
		{`"action"`, `"extra":1,"action"`, false}, {"create", "delete", false},
		{`"a"`, `""`, false}, {`"a"`, `"A"`, false}, {`"a"`, `"a-1"`, true},
		{`"a"`, `"` + strings.Repeat("z", 40) + `"`, true}, {`"a"`, `"` + strings.Repeat("z", 41) + `"`, false},
		{"[]", "null", false}, {"[]", "[null]", false}, {"[]", `["A"]`, false}, {"[]", `["a"]`, true},
		{`""`, `"` + id + `"`, true}, {`""`, `"` + id + "a" + `"`, false}, {`""`, `"case-A"`, false},
		{":1,", ":2,", false}, {"create", "update", true}, {"create", "stop", true},
	} {
		t.Run(tc.from+tc.to, func(t *testing.T) {
			_, err := Parse([]byte(strings.Replace(raw, tc.from, tc.to, 1)))
			if (err == nil) != tc.ok {
				t.Fatalf("判定が不正です %v", err)
			}
		})
	}
}

func create(key string, deps ...string) Item {
	return Item{Key: key, Title: key, Quote: "文", Acceptance: "条件", Action: "create", DependsOn: deps}
}

func TestCheck(t *testing.T) {
	update := Item{Key: "u", Action: "update", ExistingCase: id, Quote: "文"}
	stop := update
	stop.Action = "stop"
	stop.Key = "s"
	stop.Title = "停止"
	same := create("b")
	same.Title = "　a "
	for _, tc := range []struct {
		name       string
		items      []Item
		order, ask string
	}{
		{"入力順", []Item{create("a", "c", "c"), create("b"), create("c"), create("d")}, "bcad", ""},
		{"更新", []Item{update}, "u", ""},
		{"停止と間接依存", []Item{create("a", "b"), create("b", "s"), stop}, "sba", "abs"},
		{"案件重複", []Item{update, stop}, "us", "us"},
		{"題名重複", []Item{create("a"), same}, "ab", "ab"},
		{"キー重複", []Item{create("a"), create("a"), create("b", "a")}, "", "aab"},
		{"欠落", []Item{create("a", "x"), create("b", "a"), create("c")}, "c", "ab"},
		{"自己", []Item{create("a", "a")}, "", "a"},
		{"循環", []Item{create("a", "b"), create("b", "a"), create("c", "b"), create("d")}, "d", "abc"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Each item rests on its own words.
			var request strings.Builder
			for i := range tc.items {
				tc.items[i].Quote = "文" + string(rune('A'+i)) + "。"
				request.WriteString(tc.items[i].Quote)
			}
			b := Batch{1, tc.items}
			before, _ := json.Marshal(b)
			r := Check(request.String(), b)
			after, _ := json.Marshal(b)
			if !slices.Equal(before, after) || len(r.Items) != len(tc.items) || strings.Join(r.Order, "") != tc.order || r.Ready != (tc.ask == "") {
				t.Fatalf("%+v", r)
			}
			for i, x := range r.Items {
				ask := strings.Contains(tc.ask, tc.items[i].Key)
				if x.Key != tc.items[i].Key || ask != (len(x.Reasons) > 0) || ask && x.Decision != "ask" || !ask && x.Decision != "ready" {
					t.Fatalf("%+v", x)
				}
			}
			if tc.name == "停止と間接依存" && !strings.Contains(strings.Join(r.Items[0].Reasons, ""), "停止") {
				t.Fatal(r)
			}
		})
	}
}

func TestConfirmation(t *testing.T) {
	for _, change := range []func(*Item){
		func(x *Item) { x.Title = "　" }, func(x *Item) { x.Acceptance = "\t" },
		func(x *Item) { x.ExistingCase = id }, func(x *Item) { x.Action = "update" },
		func(x *Item) { x.Quote = " " }, func(x *Item) { x.Quote = "文 " },
	} {
		x := create("a")
		change(&x)
		if r := Check("文", Batch{1, []Item{x}}); r.Ready || r.Items[0].Decision != "ask" || len(r.Items[0].Reasons) == 0 {
			t.Fatal(r)
		}
	}
}

func TestSharedQuote(t *testing.T) {
	a, b, c := create("a"), create("b"), create("c")
	a.Quote, b.Quote, c.Quote = "甲と乙を作る", "乙を作る", "丙も作る"
	r := Check("甲と乙を作る。丙も作る", Batch{1, []Item{a, b, c}})
	if len(r.Items[0].Reasons) != 1 || len(r.Items[1].Reasons) != 1 || len(r.Items[2].Reasons) != 0 || r.Ready {
		t.Fatalf("%+v", r)
	}
	// Two updates without a title do not share one.
	a.Action, a.ExistingCase, a.Title, a.Quote = "update", id, "", "甲と"
	b.Action, b.ExistingCase, b.Title = "update", id[:len(id)-1]+"0", ""
	if r = Check("甲と乙を作る。丙も作る", Batch{1, []Item{a, b, c}}); !r.Ready {
		t.Fatalf("%+v", r)
	}
}

func TestCoverage(t *testing.T) {
	for _, tc := range []struct {
		request, quote string
		want           []string
	}{
		{"前文。次\r\n末。", "文。次", []string{"前文", "末"}},
		{"文。文。余\n　", "文", []string{"文", "文", "余"}},
		{"文。次。文", "次。文", []string{"文"}},
		{"文。文。文", "文。文", []string{"文", "文", "文"}},
		{"甲を直し、乙も作る", "甲を直し、", []string{"甲を直し、乙も作る"}},
		{"甲を直す。", "甲を直す", nil},
		{"文。次", "。", []string{"文", "次"}},
		{"文。次", "不一致", []string{"文", "次"}},
	} {
		x := create("a")
		x.Quote = tc.quote
		r := Check(tc.request, Batch{1, []Item{x}})
		if !reflect.DeepEqual(r.Uncovered, tc.want) || r.Ready != (len(tc.want) == 0) {
			t.Fatalf("%s %+v", tc.request, r)
		}
	}
}
