package funcsize

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const today = "2026-04-01"

var key = Key{Package: "p", Name: "F"}

func fn(k Key, v int) Func { return Func{Key: k, Value: v} }

func rules(fs []Finding) string {
	var names []string
	for _, f := range fs {
		names = append(names, f.Rule)
	}
	slices.Sort(names)
	return strings.Join(names, " ")
}

func verify(t *testing.T, in Input, violations, notes string) Report {
	t.Helper()
	in.Today = today
	before, _ := json.Marshal(in)
	r, err := Check(in)
	after, _ := json.Marshal(in)
	if string(before) != string(after) {
		t.Fatal("入力が変化")
	}
	if err != nil || r.Violations == nil || r.Notes == nil || rules(r.Violations) != violations || rules(r.Notes) != notes {
		t.Fatalf("結果 %+v, %v、期待 %q / %q", r, err, violations, notes)
	}
	return r
}

func TestCompare(t *testing.T) {
	other := Key{Package: "p", Name: "G"}
	lit := Key{Package: "p", Name: "F", Literal: true}
	cap35 := []Limit{{key, 35}}
	for _, tc := range []struct {
		name       string
		now, base  []Func
		caps, old  []Limit
		bad, notes string
	}{
		{"20", []Func{fn(key, 20)}, nil, nil, nil, "", ""},
		{"21", []Func{fn(key, 21)}, nil, nil, nil, "ledger-missing", ""},
		{"30", []Func{fn(key, 30)}, nil, nil, nil, "ledger-missing", ""},
		{"31", []Func{fn(key, 31)}, nil, nil, nil, "ledger-missing over", ""},
		{"改名", []Func{fn(other, 35)}, []Func{fn(key, 35)}, cap35, cap35, "ledger-missing over", "cap-remove"},
		{"移動", []Func{fn(Key{Package: "q", Name: "F"}, 35)}, []Func{fn(key, 35)}, cap35, cap35, "ledger-missing over", "cap-remove"},
		{"相殺", []Func{fn(other, 22), fn(key, 21)}, []Func{fn(key, 23), fn(other, 21)}, nil, nil, "ledger-missing", ""},
		{"上限の共有禁止", []Func{fn(key, 31), fn(key, 33)}, []Func{fn(key, 33), fn(key, 31)}, cap35, cap35, "over", "cap-lower"},
		{"追加", []Func{fn(key, 30)}, []Func{fn(key, 30)}, cap35, nil, "cap-new", "cap-remove"},
		{"引上げ", nil, nil, cap35, []Limit{{key, 34}}, "cap-raised", "cap-remove"},
		{"リテラル", []Func{fn(lit, 31)}, []Func{fn(lit, 31)}, []Limit{{lit, 31}}, []Limit{{lit, 31}}, "literal-exempt literal-over", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := verify(t, Input{Now: tc.now, Base: tc.base, Caps: tc.caps, BaseCaps: tc.old}, tc.bad, tc.notes)
			if tc.name == "相殺" && !reflect.DeepEqual(r.Increases, []Increase{{"p", "Function", other, 0, "", 21, 22}}) {
				t.Fatal(r)
			}
			if tc.name == "上限の共有禁止" && r.Violations[0].Index != 1 {
				t.Fatal(r)
			}
		})
	}
}

func TestRenewal(t *testing.T) {
	e := Exception{Key: key, Value: 45, Reason: "temporary", Approved: "2026-03-01", Expires: "2026-04-20"}
	old := e
	old.Expires = "2026-04-10"
	verify(t, Input{Exceptions: []Exception{e}, BaseExceptions: []Exception{old}}, "exception-renewal", "")
	verify(t, Input{Exceptions: []Exception{e, e}}, "exception-renewal", "needs-approval")
	verify(t, Input{Exceptions: []Exception{e}, BaseExceptions: []Exception{e}}, "", "needs-approval")
}
func TestExceptions(t *testing.T) {
	for _, tc := range []struct {
		name, start, end, reason, bad, notes string
		literal                              bool
	}{
		{"前日", "2026-01-02", "2026-04-02", "理由", "", "needs-approval", false},
		{"当日90日", "2026-01-01", today, "理由", "", "needs-approval", false},
		{"翌日", "2026-01-01", "2026-03-31", "理由", "exception-expired over", "", false},
		{"91日", "2026-01-01", "2026-04-02", "理由", "exception-term over", "", false},
		{"逆転", "2026-04-02", today, "理由", "exception-future exception-term over", "", false},
		{"空白", today, today, "　", "exception-reason over", "", false},
		{"リテラル", today, today, "理由", "literal-exempt literal-over", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			k := key
			k.Literal = tc.literal
			fs := []Func{fn(k, 31)}
			verify(t, Input{Now: fs, Base: fs, Exceptions: []Exception{{k, 31, tc.reason, tc.start, tc.end}}}, tc.bad, tc.notes)
		})
	}
}

func TestLedger(t *testing.T) {
	step := func(a, b int, reason string) Entry {
		return Entry{Increase{Package: "p", Metric: "Import", Detail: "fmt", Before: a, After: b}, "変更", reason}
	}
	a, b := step(0, 1, "理由"), step(1, 2, "理由")
	both := step(0, 2, "理由")
	unused := both
	unused.Increase.Detail = "io"
	blank := both
	blank.Change = " "
	for _, tc := range []struct {
		name           string
		legacy, ledger []Entry
		bad, notes     string
	}{
		{"上限ちょうど", []Entry{step(0, 1, "")}, []Entry{b}, "", "legacy-added needs-approval"},
		{"超過", []Entry{a, b}, nil, "legacy-over", "legacy-added legacy-added"},
		{"古い一覧を残したまま新しい理由", []Entry{step(0, 2, "")}, []Entry{both}, "ledger-duplicate", "legacy-added needs-approval"},
		{"途切れ", nil, []Entry{a, both}, "ledger-gap", "needs-approval needs-approval"},
		{"逆順", nil, []Entry{b, a}, "ledger-gap", "needs-approval needs-approval"},
		{"末尾", nil, []Entry{a}, "ledger-gap", "needs-approval"},
		{"未使用", nil, []Entry{unused}, "ledger-missing", "ledger-unused"},
		{"行き過ぎて戻る", nil, []Entry{step(0, 3, "理由"), step(3, 2, "理由")}, "ledger-gap", "needs-approval needs-approval"},
		{"同じ値", nil, []Entry{both, step(2, 2, "理由")}, "ledger-gap", "needs-approval needs-approval"},
		{"空白", nil, []Entry{blank}, "ledger-reason", "needs-approval"},
		{"理由なし", nil, []Entry{step(0, 2, "　")}, "ledger-reason", "needs-approval"},
		{"定型句", nil, []Entry{step(0, 2, " 機能の追加。 ")}, "ledger-reason", "needs-approval"},
		{"定型句短縮", nil, []Entry{step(0, 2, "機能追加")}, "ledger-reason", "needs-approval"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			verify(t, Input{Legacy: tc.legacy, LegacyMax: 1, Ledger: tc.ledger, PackageIncreases: []Increase{both.Increase}}, tc.bad, tc.notes)
		})
	}
}

func TestOrder(t *testing.T) {
	in := Input{Now: []Func{fn(key, 32), fn(key, 40)}, Base: []Func{fn(key, 39), fn(key, 31)}, Caps: []Limit{{key, 32}, {key, 35}}, BaseCaps: []Limit{{key, 35}, {key, 32}}, Exceptions: []Exception{{key, 40, "理由", today, today}}}
	const bad = "ledger-missing ledger-missing"
	r := verify(t, in, bad, "needs-approval")
	slices.Reverse(in.Now)
	slices.Reverse(in.Base)
	slices.Reverse(in.Caps)
	slices.Reverse(in.BaseCaps)
	if !reflect.DeepEqual(r, verify(t, in, bad, "needs-approval")) || r.Increases[1] != (Increase{"p", "Function", key, 1, "", 31, 32}) {
		t.Fatal(r)
	}
}

func TestFunctionLedger(t *testing.T) {
	x := Increase{"p", "Function", key, 1, "", 20, 21}
	for _, tc := range []struct {
		name       string
		index      int
		bad, notes string
	}{
		{"一致", 1, "", "needs-approval"},
		{"別の順位", 0, "ledger-missing", "ledger-unused"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entry := Entry{x, "変更", "境界の検査"}
			entry.Increase.Index = tc.index
			verify(t, Input{
				Now:    []Func{fn(key, 21), fn(key, 25)},
				Base:   []Func{fn(key, 25), fn(key, 20)},
				Ledger: []Entry{entry},
			}, tc.bad, tc.notes)
		})
	}
}

func TestSameKeyRise(t *testing.T) {
	at := func(file string, v int) Func { return Func{Key: key, Value: v, File: file} }
	for _, tc := range []struct {
		name       string
		now, base  []Func
		bad, notes string
	}{
		{"同一20", []Func{at("l", 20), at("l", 19)}, []Func{at("l", 20)}, "", ""},
		{"同一21削除", []Func{at("l", 21)}, []Func{at("l", 21), at("l", 19)}, "", "same-file-ambiguous"},
		{"同一21追加", []Func{at("l", 21), at("l", 19)}, []Func{at("l", 21)}, "", "same-file-ambiguous"},
		{"同一ファイル内の交換", []Func{at("l", 21), at("l", 28)}, []Func{at("l", 28), at("l", 21)}, "", "same-file-ambiguous"},
		{"同点からの上昇", []Func{at("l", 28), at("l", 15)}, []Func{at("l", 22), at("l", 22)}, "ledger-missing", "same-file-ambiguous"},
		{"同一ファイルで順位上昇", []Func{at("l", 29), at("l", 19)}, []Func{at("l", 28), at("l", 21)}, "ledger-missing", "same-file-ambiguous"},
		{"入れ替わり", []Func{at("l", 22), at("w", 25)}, []Func{at("l", 25), at("w", 22)}, "", "same-key-rise"},
		{"変化なし", []Func{at("l", 25), at("w", 22)}, []Func{at("w", 22), at("l", 25)}, "", ""},
		{"20以下", []Func{at("l", 19), at("w", 20)}, []Func{at("l", 20), at("w", 19)}, "", ""},
		{"増加は台帳だけ", []Func{at("l", 25), at("w", 23)}, []Func{at("l", 25), at("w", 22)}, "ledger-missing", ""},
		{"3つのうち1つだけ記録", []Func{at("a", 21), at("b", 25), at("c", 25)}, []Func{at("a", 25), at("b", 21), at("c", 22)}, "ledger-missing", "same-key-rise"},
		{"片方を削除", []Func{at("w", 25)}, []Func{at("l", 25), at("w", 22)}, "", "same-key-rise"},
		{"1つだけの移動", []Func{at("w", 25)}, []Func{at("l", 25)}, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := verify(t, Input{Now: tc.now, Base: tc.base}, tc.bad, tc.notes)
			if tc.name == "入れ替わり" && r.Notes[0] != (Finding{"same-key-rise", key, 0, 22, 25, "w"}) {
				t.Fatal(r)
			}
		})
	}
}

func TestSameKeyOrder(t *testing.T) {
	at := func(file string, v int) Func { return Func{Key: key, Value: v, File: file} }
	in := Input{Now: []Func{at("a", 25), at("b", 25), at("c", 21)}, Base: []Func{at("a", 22), at("b", 22), at("c", 25)}}
	for range 50 {
		if r := verify(t, in, "ledger-missing", "same-key-rise"); r.Notes[0].Detail != "b" {
			t.Fatal(r.Notes)
		}
	}
}

func TestLegacyAdded(t *testing.T) {
	entry := func(after int) Entry {
		return Entry{Increase: Increase{Package: "p", Metric: "Files", After: after}}
	}
	now := []Increase{entry(2).Increase}
	other := Entry{Increase: Increase{Package: "other", Metric: "Files", After: 2}}
	for _, tc := range []struct {
		name              string
		legacy, base      []Entry
		violations, notes string
	}{
		{"前からある", []Entry{entry(2)}, []Entry{entry(2)}, "", "legacy-reused"},
		{"差し替え", []Entry{entry(2)}, []Entry{entry(1)}, "", "legacy-added"},
		{"一覧の追加", []Entry{entry(2)}, nil, "", "legacy-added"},
		{"使われない", []Entry{entry(2), other}, []Entry{entry(2), other}, "", "ledger-unused legacy-reused"},
		{"同じ記録の複製", []Entry{entry(2), entry(2)}, []Entry{entry(2)}, "ledger-duplicate", "legacy-added legacy-reused"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			verify(t, Input{Legacy: tc.legacy, BaseLegacy: tc.base, LegacyMax: 2, PackageIncreases: now}, tc.violations, tc.notes)
		})
	}
}

func TestInvalid(t *testing.T) {
	for _, in := range []Input{
		{Today: "secret"}, {Today: today, Now: []Func{fn(Key{}, 1)}}, {Today: today, Base: []Func{fn(key, 0)}},
		{Today: today, Caps: []Limit{{key, -1}}}, {Today: today, BaseCaps: []Limit{{Key{}, 1}}},
		{Today: today, Exceptions: []Exception{{key, 31, "理由", today, "secret"}}},
		{Today: today, Ledger: []Entry{{Increase: Increase{Package: "secret", Before: -1, After: 1}}}},
		{Today: today, PackageIncreases: []Increase{{Package: "secret", After: 0}}},
	} {
		if _, err := Check(in); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatalf("エラー %v", err)
		}
	}
}

func FuzzCheck(f *testing.F) {
	f.Add("p", 0, 31, today)
	f.Add("", -1, 0, "")
	f.Add("p", 21, 22, "2026-02-29")
	f.Fuzz(func(t *testing.T, p string, b, v int, date string) {
		k := Key{Package: p}
		x := Increase{p, "Function", k, 0, "", b, v}
		Check(Input{Today: today, Now: []Func{fn(k, v)}, Ledger: []Entry{{x, p, p}}, Exceptions: []Exception{{k, v, p, date, today}}})
	})
}

// Assert the identity and interval of each finding, not only the rule names.
func TestFindingAttribution(t *testing.T) {
	x := Increase{Package: "p", Metric: "Import", Detail: "fmt", After: 2}
	old := Entry{x, "change", ""}
	added := Entry{x, "change", "reason"}
	r := verify(t, Input{Legacy: []Entry{old}, Ledger: []Entry{added}, LegacyMax: 1, PackageIncreases: []Increase{x}}, "ledger-duplicate", "legacy-added needs-approval")
	k := Key{Package: "p"}
	if !reflect.DeepEqual(r.Violations, []Finding{{"ledger-duplicate", k, 0, 0, 2, "Import fmt"}}) ||
		!reflect.DeepEqual(r.Notes, []Finding{{"legacy-added", k, 0, 0, 2, "Import fmt"}, {"needs-approval", k, 0, 0, 2, "Import fmt"}}) {
		t.Fatal(r)
	}
	pair := func(a, b int) []Func {
		return []Func{{Key: key, File: "x.go", Value: a}, {Key: key, File: "x.go", Value: b}}
	}
	for _, v := range [][4]int{{22, 22, 28, 15}, {28, 21, 29, 19}, {28, 21, 21, 28}} {
		r, err := Check(Input{Base: pair(v[0], v[1]), Now: pair(v[2], v[3]), Today: today})
		bad := []Finding{}
		if v[2] > v[0] {
			bad = append(bad, Finding{"ledger-missing", key, 0, v[0], v[2], ""})
		}
		if err != nil || !reflect.DeepEqual(r.Violations, bad) ||
			!reflect.DeepEqual(r.Notes, []Finding{{"same-file-ambiguous", key, 0, 2, 2, "x.go"}}) {
			t.Fatal(v, r, err)
		}
	}
}
