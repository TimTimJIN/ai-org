package progress

import (
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestSummary(t *testing.T) {
	no := false
	next := start.Add(time.Second)
	calls := []Call{
		{"a", "z", "claude", start, 2, 10, 0, 1},
		{"b", "a", "claude", next, 1, 0, 0, 0},
		{"a", "a", "claude", start, 1, 0, 3, 2},
		{"b", "z", "claude", next.Add(time.Hour), 0, 0, 0, 1},
		{"a", "x", "codex", next, 1, 0, 0, 0},
	}
	before := slices.Clone(calls)
	runs := []Run{{"a", "c", &no}, {"a", "c", &no}, {"z", "c", nil}, {"z", "d", nil}}
	got, err := Summarize(calls, runs, time.FixedZone("JST", 9*3600))
	first := Sum{1, 2, 10, 3, 2, 19}
	second := Sum{1, 1, 0, 0, 1, 6}
	total := Sum{2, 3, 10, 3, 3, 25}
	other := Sum{1, 1, 0, 0, 0, 1}
	want := Tokens{
		[]SessionSum{{"a", "claude", "c", start, next, 15, &no, total}, {"x", "codex", "", next, next, 1, nil, other}},
		[]CaseSum{{"c", 1, total}, {"", 1, other}},
		[]DaySum{{"2026-12-25", "claude", 1, 1, 15, first, first}, {"2026-12-26", "claude", 0, 0, 0, second, second}, {"2026-12-26", "codex", 1, 0, 1, other, Sum{}}},
	}
	if err != nil || !reflect.DeepEqual(got, want) || !slices.Equal(before, calls) {
		t.Fatal(got, err)
	}
	*got.Sessions[0].Useful = true
	if no {
		t.Fatal("aliased Useful")
	}
}

func TestInvalid(t *testing.T) {
	c := Call{"PRIVATE", "s", "claude", start, 1, 0, 0, 0}
	for _, change := range []func(*Call){
		func(c *Call) { c.Agent = "PRIVATE" }, func(c *Call) { c.ID = "" }, func(c *Call) { c.Session = "" },
		func(c *Call) { c.At = time.Time{} }, func(c *Call) { c.Output = -1 },
		func(c *Call) { c.CacheRead = math.MaxInt64 },
	} {
		bad := c
		change(&bad)
		checkError(t, []Call{bad}, nil, time.UTC)
	}
	big := c
	big.ID = "b"
	big.Input = math.MaxInt64
	checkError(t, []Call{c, big}, nil, time.UTC)
	checkError(t, []Call{c}, []Run{{"s", "PRIVATE", nil}, {"s", "x", nil}}, time.UTC)
	checkError(t, nil, nil, nil)
}
func checkError(t *testing.T, c []Call, r []Run, l *time.Location) {
	t.Helper()
	got, err := Summarize(c, r, l)
	if err == nil || strings.Contains(err.Error(), "PRIVATE") || !reflect.DeepEqual(got, Tokens{}) {
		t.Fatal(got, err)
	}
}

func TestBuild(t *testing.T) {
	rows := []Row{
		{Item: "P10-a", Case: "c", State: "ready", Title: "row"},
		{Item: "P2-a", Case: "d", State: "user", Held: true},
		{Item: "P2-b", State: "done", Held: true},
		{Item: "x", State: "blocked"},
		{Item: "P1-a", Case: "manual", State: "autopilot"},
		{Item: "P1-b", State: "user"},
	}
	done := []Done{{Item: "a", End: start}, {Item: "b", End: start}, {Item: "c", End: start.Add(-time.Hour)}}
	for _, tc := range []struct {
		age  time.Duration
		late bool
	}{{1799 * time.Second, false}, {30 * time.Minute, true}, {-time.Minute, false}} {
		in := Input{Now: start, Rows: rows, Stopped: true, Done: done, Recent: 2,
			Turns:  []Turn{{"P10-a", "c", "agent", start.Add(-time.Hour), start.Add(-tc.age)}},
			Claims: []Claim{{Case: "c"}, {Case: "manual", Title: "claim", Since: start.Add(-time.Minute)}, {Case: "outside", Since: start.Add(-30 * time.Minute)}}}
		v, err := Build(in)
		if err != nil || !v.Stopped || len(v.Working) != 3 || !v.Working[0].Listed || v.Working[0].Title != "row" || v.Working[0].Late != tc.late || v.Working[1].Item != "" || !v.Working[1].Late || v.Working[2].Listed || v.Working[2].Item != "P1-a" || v.Working[2].Title != "claim" {
			t.Fatal(v, err)
		}
		if (len(v.Ready) == 1) != tc.late || len(v.Ordered) != 0 || !slices.Equal(v.Held, rows[1:2]) || !slices.Equal(v.User, rows[5:]) || !slices.Equal(v.Waiting, rows[3:4]) || !slices.Equal(v.Recent, []Done{done[1], done[0]}) || !slices.Equal(v.Phases, []Phase{{"Phase 1", 0, 2}, {"Phase 2", 1, 2}, {"Phase 10", 0, 1}, {"その他", 0, 1}}) {
			t.Fatal(v)
		}
		v.Held[0].Item = ""
		v.Recent[0].Item = ""
		if rows[1].Item != "P2-a" || done[1].Item != "b" || done[0].Item != "a" {
			t.Fatal("input changed")
		}
	}
	for _, in := range []Input{{}, {Now: start, Rows: []Row{{State: "ready"}}}, {Now: start, Rows: []Row{rows[0], rows[0]}}, {Now: start, Rows: []Row{{Item: "a", State: "PRIVATE"}}}} {
		if _, err := Build(in); err == nil || strings.Contains(err.Error(), "PRIVATE") {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		start, last time.Duration
		late        bool
	}{{time.Hour, -30 * time.Minute, true}, {time.Hour, time.Minute, false}, {-time.Hour, time.Minute, false}} {
		v, err := Build(Input{Now: start, Turns: []Turn{{"a", "c", "agent", start.Add(tc.start), start.Add(tc.last)}}})
		if err != nil || v.Working[0].Late != tc.late {
			t.Fatal(tc, v, err)
		}
	}
	unknown, err := Build(Input{Now: start, Rows: []Row{{Item: "P1-a", State: "ready", Title: "row"}},
		Turns: []Turn{{Item: "x", Start: start}}, Claims: []Claim{{Title: "claim", Since: start}}})
	if err != nil || len(unknown.Ready) != 1 || !slices.Equal(unknown.Working, []Work{{Title: "claim", Start: start}, {Item: "x", Start: start, Listed: true}}) {
		t.Fatal(unknown, err)
	}
	v, err := Build(Input{Now: start, Done: done, Recent: -1})
	if err != nil || v.Working == nil || v.Recent == nil || len(v.Recent) != 0 || v.Phases == nil || v.Ready == nil || v.Held == nil || v.Ordered == nil || v.User == nil || v.Waiting == nil {
		t.Fatal(v, err)
	}
}
