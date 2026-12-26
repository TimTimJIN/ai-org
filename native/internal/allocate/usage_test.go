package allocate

import (
	"encoding/json"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"testing"
	"time"
)

const codexWindow = `{"used_percent":12.5,"window_minutes":10080,"resets_at":1798849626}`
const codexLimits = `{"primary":` + codexWindow + `,"secondary":null}`
const codexLine = `{"timestamp":"2026-01-01T00:00:00.000Z","type":"event_msg","payload":{"type":"token_count","rate_limits":` + codexLimits + `}}`

func TestReadCodex(t *testing.T) {
	week := Usage{"a", "week", 13, now, time.Unix(1798849626, 0).UTC()}
	short := week
	short.Window = "5h"
	fiveHours := strings.Replace(codexWindow, "10080", "300", 1)
	for _, tc := range []struct {
		from, to string
		want     []Usage
	}{
		{"", "", []Usage{week}},
		{`"secondary":null`, `"secondary":` + fiveHours, []Usage{week, short}},
		{codexWindow + `,"secondary":null`, `null,"secondary":` + fiveHours, []Usage{short}},
		{`,"secondary":null`, "", []Usage{week}},
		{`"primary":` + codexWindow + ",", "", nil},
		{codexWindow, "null", nil},
		{codexLimits, "{}", nil},
		{codexLimits, "null", nil},
		{"rate_limits", "other", nil},
		{"rate_limits", "Rate_Limits", nil},
		{"event_msg", "response_item", nil},
		{"token_count", "agent_message", nil},
		{`"type":"token_count"`, `"type":1`, nil},
		{`{"timestamp"`, `{"extra":{"type":1,"type":2},"x":1,"X":2,"timestamp"`, []Usage{week}},
		{`"secondary"`, `"credits":{"balance":"9"},"secondary"`, []Usage{week}},
		{":12.5,", ` : 12.5 ,`, []Usage{week}},
	} {
		raw := []byte(strings.Replace(codexLine, tc.from, tc.to, 1))
		before := string(raw)
		got, ok, err := ReadCodex(raw, "a")
		if err != nil || ok != (tc.want != nil) || !slices.Equal(got, tc.want) || string(raw) != before {
			t.Errorf("%s → %+v %v %v", raw, got, ok, err)
		}
	}
	for _, raw := range []string{"null", "[]", "1", `{}`, `{"payload":null}`, `{"payload":[]}`, `{"type":"a","Type":"b","payload":{"type":1,"type":2}}`} {
		if got, ok, err := ReadCodex([]byte(raw), "a"); got != nil || ok || err != nil {
			t.Errorf("%s → %+v %v %v", raw, got, ok, err)
		}
	}
}

func TestReadCodexNumbers(t *testing.T) {
	for _, tc := range []struct {
		key, value string
		used       int // -1 means an error
		window     string
	}{
		{"used_percent", "0", 0, "week"}, {"used_percent", "-0.0", 0, "week"}, {"used_percent", "0.1", 1, "week"},
		{"used_percent", "30.0", 30, "week"}, {"used_percent", "30.1", 31, "week"}, {"used_percent", "3e1", 30, "week"},
		{"used_percent", "30.00000000000000000001", 31, "week"}, {"used_percent", "1e-400", 1, "week"},
		{"used_percent", "99.1", 100, "week"}, {"used_percent", "100", 100, "week"},
		{"used_percent", "100.1", -1, ""}, {"used_percent", "100.00000000000000000001", -1, ""},
		{"used_percent", "-0.1", -1, ""}, {"used_percent", "-1e-400", -1, ""}, {"used_percent", "1e999999999999", -1, ""},
		{"used_percent", "1E-999999999999", 1, "week"}, {"used_percent", "0e999999999999", 0, "week"}, {"used_percent", "0.5", 1, "week"},
		{"used_percent", "30." + strings.Repeat("0", 997), 30, "week"}, {"used_percent", "30." + strings.Repeat("0", 998), 30, "week"},
		{"used_percent", "30." + strings.Repeat("0", 1000000), 30, "week"}, {"used_percent", "30." + strings.Repeat("0", 1000000) + "1", 31, "week"},
		{"used_percent", "100." + strings.Repeat("0", 1000000) + "1", -1, ""}, {"used_percent", "0." + strings.Repeat("0", 500000) + "3e500002", 30, "week"},
		{"used_percent", "3" + strings.Repeat("0", 500000) + "e-499999", 30, "week"}, {"used_percent", "1e2", 100, "week"}, {"used_percent", "1e3", -1, ""},
		{"used_percent", "0.0301E+3", 31, "week"}, {"used_percent", "9.01", 10, "week"}, {"used_percent", "3000e-2", 30, "week"}, {"used_percent", "{}", -1, ""},
		{"used_percent", "NaN", -1, ""}, {"used_percent", `"NaN"`, -1, ""}, {"used_percent", `"30"`, -1, ""},
		{"used_percent", "null", -1, ""}, {"used_percent", "true", -1, ""}, {"used_percent", "[1]", -1, ""},
		{"window_minutes", "1", 13, "1m"}, {"window_minutes", "299", 13, "299m"}, {"window_minutes", "300", 13, "5h"},
		{"window_minutes", "525600", 13, "525600m"}, {"window_minutes", "525601", -1, ""}, {"window_minutes", "0", -1, ""},
		{"window_minutes", "-300", -1, ""}, {"window_minutes", "300.5", -1, ""}, {"window_minutes", "null", -1, ""},
		{"window_minutes", `"300"`, -1, ""}, {"window_minutes", "99999999999999999999", -1, ""},
		{"resets_at", "1767225601", 13, "week"}, {"resets_at", "1767225600", -1, ""}, {"resets_at", "0", -1, ""},
		{"resets_at", "253402300799", 13, "week"}, {"resets_at", "253402300800", -1, ""},
		{"resets_at", "9223372036854775807", -1, ""}, {"resets_at", "-9223372036854775808", -1, ""}, {"resets_at", "null", -1, ""},
	} {
		old := map[string]string{"used_percent": "12.5", "window_minutes": "10080", "resets_at": "1798849626"}[tc.key]
		raw := strings.Replace(codexLine, `"`+tc.key+`":`+old, `"`+tc.key+`":`+tc.value, 1)
		got, ok, err := ReadCodex([]byte(raw), "a")
		if tc.used < 0 {
			if err == nil || ok || got != nil {
				t.Errorf("%s=%.40s を受理しました %+v", tc.key, tc.value, got)
			}
		} else if err != nil || !ok || len(got) != 1 || got[0].UsedPercent != tc.used || got[0].Window != tc.window {
			t.Errorf("%s=%.40s → %+v %v", tc.key, tc.value, got, err)
		}
	}
}

func TestReadCodexBefore1970(t *testing.T) {
	for _, tc := range []struct {
		read, reset string
		ok          bool
	}{
		{"1969-12-31T23:59:58Z", "-1", true}, {"1969-12-31T23:59:59Z", "-1", false}, {"1969-12-31T23:59:59Z", "0", true},
		{"1970-01-01T00:00:00Z", "0", false}, {"1970-01-01T00:00:00Z", "-1", false},
		{"0000-01-01T00:00:00Z", "-62167219199", true}, {"0000-01-01T00:00:00Z", "-62167219200", false},
		{"0000-01-01T00:00:00Z", "-9223372036854775808", false},
	} {
		raw := strings.NewReplacer("2026-01-01T00:00:00.000Z", tc.read, "1798849626", tc.reset).Replace(codexLine)
		got, ok, err := ReadCodex([]byte(raw), "a")
		if ok != tc.ok || (err == nil) != tc.ok || ok && fmt.Sprint(got[0].ResetsAt.Unix()) != tc.reset {
			t.Errorf("%+v → %+v %v", tc, got, err)
		}
	}
}

// Check the decimal arithmetic against exact rationals.
func TestPercentExact(t *testing.T) {
	for _, digits := range []string{"0", "1", "9", "10", "30", "99", "100", "101", "0.5", "0.099", "9.99", "30.10", "99.001", "100.0", "100.01", "1234.5"} {
		for power := -6; power <= 6; power++ {
			for _, sign := range []string{"", "-"} {
				raw := fmt.Sprintf("%s%se%d", sign, digits, power)
				r, _ := new(big.Rat).SetString(raw)
				ok := r.Sign() >= 0 && r.Cmp(big.NewRat(100, 1)) <= 0
				got, gotOK := percent([]byte(raw))
				up := big.NewRat(int64(got), 1)
				if gotOK != ok || ok && (up.Cmp(r) < 0 || up.Sub(up, r).Cmp(big.NewRat(1, 1)) >= 0) {
					t.Errorf("%s → %d %v", raw, got, gotOK)
				}
			}
		}
	}
}

func TestReadCodexRejects(t *testing.T) {
	const secret = "sk-SECRET-0123"
	check := func(raw string) {
		t.Helper()
		got, ok, err := ReadCodex([]byte(raw), "a")
		if err == nil || ok || got != nil {
			t.Errorf("受理しました（%d バイト） %+v", len(raw), got)
		} else if strings.Contains(err.Error(), "SECRET") {
			t.Errorf("秘密がエラー文に出ました %v", err)
		}
	}
	for _, tc := range []struct{ from, to string }{
		{`{"timestamp"`, `{"Timestamp":"` + secret + `","timestamp"`},
		{`"type":"event_msg"`, `"type":"event_msg","TYPE":"` + secret + `"`},
		{`"payload"`, `"payload":{},"payload"`},
		{`"payload"`, `"PAYLOAD":"` + secret + `","payload"`},
		{`"type":"token_count"`, `"type":"token_count","type":"token_count"`},
		{`"rate_limits"`, `"rate_limits":null,"rate_limits"`},
		{`"rate_limits"`, `"Rate_Limits":null,"rate_limits"`},
		{`"secondary"`, `"primary":null,"secondary"`},
		{`"secondary"`, `"Secondary":null,"secondary"`},
		{`"used_percent"`, `"\u0075sed_percent":1,"used_percent"`},
		{`"window_minutes"`, `"Window_Minutes":1,"window_minutes"`},
		{`"resets_at"`, `"resets_at":1,"resets_at"`},
		{`"used_percent":12.5,`, ""},
		{`"window_minutes":10080,`, ""},
		{`,"resets_at":1798849626`, ""},
		{codexLimits, `"` + secret + `"`},
		{codexWindow, `"` + secret + `"`},
		{`"secondary":null`, `"secondary":[]`},
		{"12.5", `"` + secret + `"`},
		{"10080", `"` + secret + `"`},
		{"1798849626", `"` + secret + `"`},
		{"2026-01-01T00:00:00.000Z", secret},
		{"2026-01-01T", "2026-02-30T"},
		{`"2026-01-01T00:00:00.000Z"`, "null"},
		{`"timestamp":"2026-01-01T00:00:00.000Z",`, ""},
		{"token_count", "\xff" + secret},
		{"token_count", secret + `"`},
	} {
		check(strings.Replace(codexLine, tc.from, tc.to, 1))
	}
	padded := codexLine + strings.Repeat(" ", 1024*1024-len(codexLine))
	for _, raw := range []string{"", codexLine + "{}", codexLine[:len(codexLine)-1], padded + " "} {
		check(raw)
	}
	if _, ok, err := ReadCodex([]byte(padded), "a"); !ok || err != nil {
		t.Error("1MB ちょうどを拒否しました", err)
	}

	// Values around the record must not reach the result either.
	raw := strings.Replace(codexLine, `"secondary"`, `"plan_type":"`+secret+`","credits":{"balance":"`+secret+`"},"secondary"`, 1)
	raw = strings.Replace(raw, `"payload"`, `"account":"`+secret+`","payload"`, 1)
	got, ok, err := ReadCodex([]byte(raw), "a")
	if err != nil || !ok || strings.Contains(fmt.Sprintf("%+v", got), "SECRET") {
		t.Error(got, err)
	}
}

func TestLatest(t *testing.T) {
	at := func(agent, window string, used, read, reset int) Usage {
		return Usage{agent, window, used, now.Add(time.Duration(read) * time.Minute), now.Add(time.Duration(reset) * time.Hour)}
	}
	for _, tc := range []struct{ rows, want []Usage }{
		{nil, nil},
		{[]Usage{at("a", "5h", 90, 0, 1), at("a", "5h", 10, 1, 1)}, []Usage{at("a", "5h", 10, 1, 1)}},
		{[]Usage{at("a", "5h", 10, 0, 1), at("a", "5h", 90, 0, 1), at("a", "5h", 50, 0, 1)}, []Usage{at("a", "5h", 90, 0, 1)}},
		{[]Usage{at("a", "5h", 10, 0, 1), at("a", "5h", 10, 0, 2)}, []Usage{at("a", "5h", 10, 0, 2)}},
		{[]Usage{at("b", "5h", 1, 0, 1), at("a", "week", 2, 0, 1), at("a", "5h", 3, 0, 1)}, []Usage{at("a", "5h", 3, 0, 1), at("a", "week", 2, 0, 1), at("b", "5h", 1, 0, 1)}},
	} {
		for range 2 {
			before := slices.Clone(tc.rows)
			if got := Latest(tc.rows); !slices.Equal(got, tc.want) || !slices.Equal(tc.rows, before) {
				t.Errorf("%+v → %+v", tc.rows, got)
			}
			slices.Reverse(tc.rows)
		}
	}
	// The same instant in another zone is a tie.
	x, y := at("a", "5h", 10, 0, 1), at("a", "5h", 20, 0, 1)
	x.ReadAt = x.ReadAt.In(time.FixedZone("", 9*3600))
	if got := Latest([]Usage{x, y}); len(got) != 1 || got[0].UsedPercent != 20 {
		t.Error(got)
	}
}

func TestMerge(t *testing.T) {
	row := func(agent, window string, used int, read time.Duration) Usage {
		return Usage{agent, window, used, now.Add(read), now.Add(2 * time.Hour)}
	}
	many := func(n int) (rows []Usage) {
		for i := range n {
			rows = append(rows, row("a", fmt.Sprintf("%dm", i+1), 1, 0))
		}
		return rows
	}
	reversed := row("a", "5h", 1, 0)
	reversed.ResetsAt = reversed.ReadAt
	far := row("a", "5h", 1, 0)
	far.ResetsAt = time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name  string
		rows  []Usage
		count int // -1 means an error
		used  int // of the window in base
	}{
		{"なし", nil, 1, 0},
		{"新しい", []Usage{row("a", "日", 40, time.Minute)}, 1, 40},
		{"古い", []Usage{row("a", "日", 40, -time.Minute)}, 1, 0},
		{"同時刻", []Usage{row("a", "日", 40, 0)}, 1, 40},
		{"別の枠", []Usage{row("a", "<5h>", 40, 0)}, 2, 0},
		{"100件", many(99), 100, 0},
		{"101件", many(100), -1, 0},
		{"いない担当者", []Usage{row("SECRET", "5h", 1, 0)}, -1, 0},
		{"範囲外", []Usage{row("a", "5h", 101, 0)}, -1, 0},
		{"負", []Usage{row("a", "5h", -1, 0)}, -1, 0},
		{"枠の名前なし", []Usage{row("a", " ", 1, 0)}, -1, 0},
		{"不正な UTF-8", []Usage{row("a", "\xff", 1, 0)}, -1, 0},
		{"順序", []Usage{reversed}, -1, 0},
		{"5桁の年", []Usage{far}, -1, 0},
		{"長すぎる", []Usage{row("a", strings.Repeat("w", 256*1024), 1, 0)}, -1, 0},
	} {
		base, err := Parse([]byte(valid))
		if err != nil {
			t.Fatal(err)
		}
		before, _ := json.Marshal(base)
		rows := slices.Clone(tc.rows)
		got, err := Merge(base, tc.rows)
		after, _ := json.Marshal(base)
		if string(before) != string(after) || !slices.Equal(rows, tc.rows) {
			t.Errorf("%s: 渡された値を変えました", tc.name)
		}
		if tc.count < 0 {
			if err == nil || got.Agents != nil || strings.Contains(err.Error(), "SECRET") {
				t.Errorf("%s: %+v %v", tc.name, got, err)
			}
			continue
		}
		if err != nil || len(got.Usage) != tc.count {
			t.Errorf("%s: %+v %v", tc.name, got, err)
			continue
		}
		i := slices.IndexFunc(got.Usage, func(u Usage) bool { return u.Window == "日" })
		if i < 0 || got.Usage[i].UsedPercent != tc.used {
			t.Errorf("%s: %+v", tc.name, got.Usage)
		}
		got.Agents[0].Roles[0] = "changed"
		if base.Agents[0].Roles[0] != "implement" {
			t.Errorf("%s: 元の設定とメモリーを共有しています", tc.name)
		}
	}
	for _, c := range []Config{{}, {SchemaVersion: 1, Agents: []Agent{{"a", "\xff", "ready", []string{"review"}}}}} {
		if _, err := Merge(c, nil); err == nil {
			t.Errorf("不正な設定を受理しました %+v", c)
		}
	}
}

func TestParseMergeChoose(t *testing.T) {
	c, err := Parse([]byte(`{"schema_version":1,"agents":[` + agentJSON + `,` + strings.Replace(agentJSON, `"a"`, `"b"`, 1) + `],"usage":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ a, b, impl, review string }{
		{"12.5", "50", "a", "b"}, {"50", "12.5", "b", "a"}, {"100", "50", "", ""}, {"89.1", "50", "", ""},
	} {
		var rows []Usage
		for id, used := range map[string]string{"a": tc.a, "b": tc.b} {
			got, ok, err := ReadCodex([]byte(strings.Replace(codexLine, "12.5", used, 1)), id)
			if err != nil || !ok {
				t.Fatal(ok, err)
			}
			rows = append(rows, got...)
		}
		merged, err := Merge(c, rows)
		if err != nil {
			t.Fatal(err)
		}
		got := Choose(merged, Task{Reviewers: 1}, now.Add(time.Minute), time.Hour)
		if got.Implementer != tc.impl || strings.Join(got.Reviewers, "") != tc.review {
			t.Errorf("%+v → %+v", tc, got)
		}
	}
}

func FuzzReadCodex(f *testing.F) {
	f.Add([]byte(codexLine))
	f.Fuzz(func(t *testing.T, line []byte) {
		rows, ok, err := ReadCodex(line, "a")
		if ok != (len(rows) > 0) || err != nil && ok {
			t.Fatal(rows, ok, err)
		}
		for _, u := range rows {
			if u.UsedPercent < 0 || u.UsedPercent > 100 || !u.ResetsAt.After(u.ReadAt) {
				t.Fatal(u)
			}
		}
	})
}

func TestReadCodexLimit(t *testing.T) {
	line := `{"timestamp":"2026-01-01T00:00:00Z","type":"event_msg","payload":{"type":"token_count","rate_limits":{"limit_id":%s,"primary":{"used_percent":1,"window_minutes":300,"resets_at":1798849626}}}}`
	for id, want := range map[string]bool{`"codex"`: true, `null`: true, `"codex_one_model"`: false, `7`: false} {
		if _, ok, err := ReadCodex([]byte(strings.Replace(line, "%s", id, 1)), "a"); ok != want || err != nil {
			t.Error(id, ok, err)
		}
	}
}
