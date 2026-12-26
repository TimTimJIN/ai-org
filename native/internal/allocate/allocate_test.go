package allocate

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

const agentJSON = `{"id":"a","name":"甲","state":"ready","roles":["implement","review"]}`
const usageJSON = `{"agent":"a","window":"日","used_percent":0,"read_at":"2026-01-01T00:00:00Z","resets_at":"2026-01-01T10:00:00+09:00"}`
const valid = `{"schema_version":1,"agents":[` + agentJSON + `],"usage":[` + usageJSON + `]}`

func TestParse(t *testing.T) {
	for _, tc := range []struct{ from, to string }{
		{"1,", "2,"}, {"1,", "1.0,"}, {"1,", `1,"schema_version":1,`}, {"agents", "Agents"},
		{"1,", `1,"purchase":true,`}, {`"usage"`, `"reset"`}, {usageJSON, "null"}, {agentJSON, "null"},
		{agentJSON, agentJSON + "," + agentJSON}, {usageJSON, usageJSON + "," + usageJSON},
		{`"id"`, `"ID":"a","id"`}, {`"id"`, `"\u0069d":"a","id"`}, {"甲", "　"}, {"甲", "\xff"},
		{`"a"`, `"A"`}, {"ready", "other"}, {`"implement","review"`, ""}, {"review", "implement"}, {"review", "other"},
		{`"agent":"a"`, `"agent":"b"`}, {"日", " "}, {":0,", ":null,"}, {":0,", ":-1,"}, {":0,", ":101,"}, {":0,", ":0.5,"},
		{`"used_percent":0,`, ""}, {":0,", `:0,"used_percent":0,`}, {"T00:", "T0:"}, {"T10:", "T09:"}, {"T10:", "T08:"}, {"+09:00", "+24:00"},
		{"[" + agentJSON + "]", "[]"}, {"[" + usageJSON + "]", "null"},
	} {
		raw := strings.Replace(valid, tc.from, tc.to, 1)
		if _, err := Parse([]byte(raw)); err == nil {
			t.Errorf("受理しました %s", raw)
		}
	}
	padded := valid + strings.Repeat(" ", 256*1024-len(valid))
	for _, raw := range []string{"", "null", "[]", valid + "{}", padded + " "} {
		if _, err := Parse([]byte(raw)); err == nil {
			t.Errorf("不正な入力を受理しました（%d バイト）", len(raw))
		}
	}
	for _, raw := range []string{valid, padded, strings.Replace(valid, usageJSON, "", 1)} {
		c, err := Parse([]byte(raw))
		if err != nil || len(c.Agents) != 1 || c.Agents[0].ID != "a" {
			t.Fatalf("%+v %v", c, err)
		}
		if len(raw) >= len(valid) && (len(c.Usage) != 1 || c.Usage[0].ResetsAt.Sub(c.Usage[0].ReadAt) != time.Hour) {
			t.Fatal(c)
		}
	}
}

var now = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func record(id string, left int, age, reset time.Duration) Usage {
	return Usage{id, reset.String(), 100 - left, now.Add(-age), now.Add(reset)}
}

func TestLimits(t *testing.T) {
	for _, tc := range []struct {
		agents, windows, width int
		ok                     bool
	}{
		{20, 100, 40, true}, {21, 0, 2, false}, {1, 101, 1, false}, {1, 0, 41, false}, {1, 0, 1, true},
	} {
		c := Config{SchemaVersion: 1, Usage: []Usage{}}
		for i := range tc.agents {
			c.Agents = append(c.Agents, Agent{fmt.Sprintf("%0*d", tc.width, i), "名", "ready", []string{"review"}})
		}
		for i := range tc.windows {
			c.Usage = append(c.Usage, record(c.Agents[0].ID, 0, 0, time.Duration(i+1)*time.Second))
		}
		raw, _ := json.Marshal(c)
		if _, err := Parse(raw); (err == nil) != tc.ok {
			t.Errorf("%+v %v", tc, err)
		}
	}
}

func TestAssess(t *testing.T) {
	const h = time.Hour
	stale := record("a", 0, h+1, 4*h)
	empty := record("a", 0, 0, h)
	full := record("a", 100, h, 2*h)
	for _, tc := range []struct {
		rows  []Usage
		level string
		left  int
		reset time.Duration
	}{
		{nil, "unknown", -1, 0},
		{[]Usage{full}, "ample", 100, 0},
		{[]Usage{full, stale}, "exhausted", 0, 4 * h},
		{[]Usage{record("a", 0, -1, h)}, "unknown", -1, 0},
		{[]Usage{record("a", 0, h, 0)}, "unknown", -1, 0},
		{[]Usage{empty, stale, record("a", 0, 0, 3*h), full}, "exhausted", 0, 4 * h},
		{[]Usage{record("a", 0, 0, 3*h), empty}, "exhausted", 0, 3 * h},
		{[]Usage{full, record("a", 10, 0, 1)}, "critical", 10, 0},
		{[]Usage{record("a", 11, 0, h)}, "saving", 11, 0},
		{[]Usage{record("a", 30, 0, h)}, "saving", 30, 0},
		{[]Usage{record("a", 31, 0, h)}, "ample", 31, 0},
	} {
		got := Assess(Config{Agents: []Agent{{ID: "a"}, {ID: "b"}}, Usage: tc.rows}, now, h)
		var reset time.Time
		if tc.reset != 0 {
			reset = now.Add(tc.reset)
		}
		if len(got) != 2 || got[0] != (Standing{"a", tc.level, tc.left, reset, got[0].Reason}) || got[0].Reason == "" || got[1].ID != "b" || got[1].Remaining != -1 {
			t.Errorf("%+v → %+v", tc, got)
		}
	}
}

func TestOldUsage(t *testing.T) {
	const h = time.Hour
	old := func(left int) Usage { return record("a", left, h+1, 4*h) }
	fresh := record("a", 25, h, h)
	expired := record("a", 0, 2*h, 0)
	for _, tc := range []struct {
		rows      []Usage
		level     string
		left      int
		oldReason bool
	}{
		{[]Usage{old(0), expired}, "exhausted", 0, true},
		{[]Usage{old(5), fresh}, "critical", 5, true},
		{[]Usage{old(10)}, "critical", 10, true},
		{[]Usage{old(11)}, "saving", 11, true},
		{[]Usage{old(25)}, "saving", 25, true},
		{[]Usage{old(30)}, "saving", 30, true},
		{[]Usage{old(31)}, "unknown", -1, true},
		{[]Usage{record("a", 31, h, h)}, "ample", 31, false},
		{[]Usage{old(31), fresh}, "saving", 25, false},
		{[]Usage{fresh, old(25)}, "saving", 25, false},
		{[]Usage{old(10), expired}, "unknown", -1, false},
		{[]Usage{old(5), record("a", -1, 0, h)}, "unknown", -1, false},
		{[]Usage{old(5), record("a", 101, 0, h)}, "unknown", -1, false},
	} {
		s := Assess(Config{Agents: []Agent{{ID: "a"}}, Usage: tc.rows}, now, h)[0]
		if s.Level != tc.level || s.Remaining != tc.left || strings.Contains(s.Reason, "古い") != tc.oldReason {
			t.Errorf("%+v → %+v", tc, s)
		}
	}
}

func TestKnownTeam(t *testing.T) {
	for _, ids := range []string{"abcde", "zyxwv"} {
		a, b, u := ids[:1], ids[1:2], ids[2:3]
		for _, tc := range []struct {
			n, extra int
			unknown  bool
		}{
			{1, 0, false}, {2, 1, false}, {3, 2, false}, {3, 1, true},
		} {
			c := Config{Agents: []Agent{
				{a, "甲", "ready", []string{"implement", "review"}},
				{b, "乙", "ready", []string{"implement"}},
				{u, "丙", "ready", []string{"review"}},
			}, Usage: []Usage{record(a, 80, 0, 1), record(b, 60, 0, 1)}}
			want := []string{a}
			for i := 0; i < tc.extra; i++ {
				id := ids[3+i : 4+i]
				c.Agents = append(c.Agents, Agent{id, id, "ready", []string{"review"}})
				c.Usage = append(c.Usage, record(id, 50-i, 0, 1))
				want = append(want, id)
			}
			if tc.unknown {
				want = append(want, u)
			}
			if a == "z" {
				c.Agents[0].Name, c.Agents[1].Name = "乙", "甲"
				slices.Reverse(c.Agents)
			}
			got := Choose(c, Task{Reviewers: tc.n}, now, 0)
			if got.Decision != "run" || got.Implementer != b || !slices.Equal(got.Reviewers, want) || strings.Contains(strings.Join(got.Reasons, " "), u+" は枠が不明") != tc.unknown || !got.RetryAt.IsZero() {
				t.Errorf("%+v → %+v", tc, got)
			}
		}
	}
}

func TestRetryTeam(t *testing.T) {
	const h = time.Hour
	a := Agent{"a", "甲", "ready", []string{"implement"}}
	b := Agent{"b", "乙", "ready", []string{"review"}}
	c := Agent{"c", "丙", "ready", []string{"review"}}
	off, trial := a, a
	off.State, trial.State = "off", "trial"
	late := record("a", 0, h+1, 9*h)
	early := record("c", 0, 0, h)
	fixed := Task{Implementer: "a", Reviewers: 1}
	windows := []Usage{record("a", 0, 0, 2*h), record("a", 5, h+1, 8*h), record("a", 0, -1, 10*h)}
	for _, tc := range []struct {
		agents []Agent
		rows   []Usage
		task   Task
		delay  time.Duration
	}{
		{[]Agent{a, b, c}, []Usage{late, early}, fixed, 9 * h},
		{[]Agent{a, b, c}, []Usage{record("b", 0, 0, 3*h), early}, Task{Reviewers: 2}, 3 * h},
		{[]Agent{a, b, c}, []Usage{record("b", 0, 0, h), early}, Task{Reviewers: 2}, h},
		{[]Agent{off, b, c}, []Usage{late, early}, fixed, 0},
		{[]Agent{trial, b, c}, []Usage{late, early}, fixed, 0},
		{[]Agent{b, c}, []Usage{early}, Task{Reviewers: 1}, 0},
		{[]Agent{a, b}, windows, fixed, 8 * h},
		{[]Agent{a, b}, windows, Task{Essential: true, Reviewers: 1}, 2 * h},
		{[]Agent{a, b}, []Usage{late, record("a", 10, 0, 11*h), record("a", 11, 0, 12*h)}, fixed, 11 * h},
		{[]Agent{a, b}, []Usage{late, record("b", 10, 0, h)}, fixed, 0},
		{[]Agent{a, b}, []Usage{late}, Task{}, 0},
		{[]Agent{a, b}, []Usage{late}, Task{Reviewers: 4}, 0},
	} {
		cfg := Config{Agents: tc.agents, Usage: tc.rows}
		before, _ := json.Marshal(cfg)
		got := Choose(cfg, tc.task, now, h)
		after, _ := json.Marshal(cfg)
		var want time.Time
		if tc.delay > 0 {
			want = now.Add(tc.delay)
		}
		if got.Decision != "wait" || got.Implementer != "" || len(got.Reviewers) != 0 || !got.RetryAt.Equal(want) || !slices.Equal(before, after) {
			t.Errorf("%+v → %+v", tc, got)
		}
	}
}

func TestChoose(t *testing.T) {
	const h = time.Hour
	for _, tc := range []struct {
		left                  []int
		task                  Task
		impl, reviews, reason string
		retry                 time.Duration
	}{
		{[]int{31, 99, 99, 30}, Task{Reviewers: 3}, "b", "cad", "", 0},
		{[]int{31, 99, 99}, Task{Reviewers: 2, Previous: "b"}, "c", "ba", "", 0},
		{[]int{99, 99, 99}, Task{Reviewers: 2, Previous: "b"}, "a", "cb", "", 0},
		{[]int{99, 30, 10}, Task{Implementer: "b", Reviewers: 1}, "b", "a", "", 0},
		{[]int{10, 30, -1}, Task{Reviewers: 1}, "b", "c", "枠が不明", 0},
		{[]int{10, 30, -1}, Task{Essential: true, Reviewers: 1}, "b", "a", "", 0},
		{[]int{-1, -1}, Task{Reviewers: 1}, "a", "b", "枠が不明", 0},
		{[]int{10, 99, 99}, Task{Implementer: "a", Reviewers: 1}, "", "", "必須", 0},
		{[]int{99, 99}, Task{Implementer: "x", Reviewers: 1}, "", "", "x", 0},
		{[]int{99, 99}, Task{Reviewers: 0}, "", "", "", 0},
		{[]int{99, 99}, Task{Reviewers: 4}, "", "", "", 0},
		{[]int{0, 0, 99}, Task{Reviewers: 1}, "", "", "不足", h},
		{[]int{0, 99, 99}, Task{Implementer: "a", Reviewers: 1}, "", "", "使い切り", h},
		{[]int{0, 99, 99}, Task{Reviewers: 1}, "b", "c", "", 0},
	} {
		var c Config
		for i, left := range tc.left {
			id := string(rune('a' + i))
			c.Agents = append(c.Agents, Agent{id, id, "ready", []string{"implement", "review"}})
			if left >= 0 {
				c.Usage = append(c.Usage, record(id, left, 0, time.Duration(i+1)*h))
			}
		}
		before, _ := json.Marshal(c)
		got := Choose(c, tc.task, now, h)
		after, _ := json.Marshal(c)
		var retry time.Time
		if tc.retry != 0 {
			retry = now.Add(tc.retry)
		}
		decision := "run"
		if tc.impl == "" {
			decision = "wait"
		}
		if string(before) != string(after) || got.Decision != decision || got.Implementer != tc.impl || !slices.Equal(got.Reviewers, strings.Split(tc.reviews, "")) || got.RetryAt != retry || !strings.Contains(strings.Join(got.Reasons, " "), tc.reason) || (decision == "wait" && len(got.Reasons) == 0) {
			t.Errorf("%+v → %+v", tc, got)
		}
	}
}

func TestRolePermutation(t *testing.T) {
	for _, ids := range [][]string{{"a", "b", "c", "d"}, {"z", "y", "x", "w"}} {
		a, b, c, d := ids[0], ids[1], ids[2], ids[3]
		cfg := Config{Agents: []Agent{
			{a, "甲", "ready", []string{"implement"}}, {b, "乙", "ready", []string{"review"}},
			{c, "丙", "off", []string{"implement"}}, {d, "丁", "trial", []string{"review"}},
		}, Usage: []Usage{record(a, 20, 0, time.Hour), record(b, 90, 0, time.Hour), record(c, 100, 0, time.Hour), record(d, 100, 0, time.Hour)}}
		if a == "z" {
			slices.Reverse(cfg.Agents)
			cfg.Agents[3].Name, cfg.Agents[2].Name = "乙", "甲"
		}
		got := Choose(cfg, Task{Reviewers: 1}, now, 0)
		reasons := strings.Join(got.Reasons, " ")
		if got.Decision != "run" || got.Implementer != a || !slices.Equal(got.Reviewers, []string{b}) || !strings.Contains(reasons, "off") || !strings.Contains(reasons, "trial") {
			t.Fatal(got)
		}
		for _, id := range []string{b, c, d} {
			if got := Choose(cfg, Task{Reviewers: 1, Implementer: id}, now, 0); got.Decision != "wait" || !got.RetryAt.IsZero() {
				t.Fatal(got)
			}
		}
	}
}

// 甲だけがレビューできるときは、余裕が最多でも甲を実装に取らない。
func TestChooseWorkingPair(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	use := func(id string, used int) Usage {
		return Usage{Agent: id, Window: "w", UsedPercent: used, ReadAt: now, ResetsAt: now.Add(time.Hour)}
	}
	c := Config{Agents: []Agent{{ID: "a", State: "ready", Roles: []string{"implement", "review"}}, {ID: "b", State: "ready", Roles: []string{"implement"}}}, Usage: []Usage{use("a", 0), use("b", 50)}}
	if d := Choose(c, Task{Reviewers: 1}, now, time.Minute); d.Decision != "run" || d.Implementer != "b" || !slices.Equal(d.Reviewers, []string{"a"}) {
		t.Fatal(d)
	}
	if d := Choose(c, Task{Reviewers: 1, Implementer: "a"}, now, time.Minute); d.Decision != "wait" || !strings.Contains(strings.Join(d.Reasons, ""), "レビュー担当が不足") {
		t.Fatal("指定を変えた", d)
	}
}
