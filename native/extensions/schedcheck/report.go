package schedcheck

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Limits before any run may be held back. The user set them.
const (
	needSpan   = 7 * 24 * time.Hour
	needGo     = 40
	mostWrong  = 0.05 // UNKNOWN, or no prediction at all.
	leastFound = 0.80
	matchTime  = 2 * time.Minute
)

type Compared struct {
	Task string `json:"task"`
	Runs int    `json:"runs"`
	// Pairs counts "prediction>outcome".
	Pairs       map[string]int `json:"pairs"`
	Missed      int            `json:"missed"` // WAIT or HOLD although the run found work.
	NotShown    int            `json:"outcome_not_shown"`
	GoRuns      int            `json:"go_runs"`
	SpanHours   float64        `json:"span_hours"`
	UnknownRate *float64       `json:"unknown_rate"`
	FoundRate   *float64       `json:"wait_found_rate"`
	Passed      bool           `json:"passed"`
	Open        []string       `json:"open"`
}

func rate(n, all int) *float64 {
	if all == 0 {
		return nil
	}
	v := float64(n) / float64(all)
	return &v
}

// Compare pairs each run with the last prediction before it. Runs from before
// the first prediction are left out, later runs without one count as unknown.
func Compare(records []Record, runs []Actual) (out []Compared) {
	records = slices.Clone(records)
	slices.SortStableFunc(records, func(a, b Record) int { return a.At.Compare(b.At) })
	if len(records) == 0 {
		return
	}
	by := map[string][]Actual{}
	for _, r := range runs {
		if !r.At.Before(records[0].At) {
			by[r.Task] = append(by[r.Task], r)
		}
	}
	for task, list := range by {
		c := Compared{Task: task, Pairs: map[string]int{}, Open: []string{}}
		slices.SortFunc(list, func(a, b Actual) int { return a.At.Compare(b.At) })
		shown, unknown, waits, found := 0, 0, 0, 0
		var first, last time.Time
		for _, r := range list {
			c.Runs++
			if r.Outcome == "" {
				c.NotShown++
				continue
			}
			shown++
			said := "NONE"
			i, _ := slices.BinarySearchFunc(records, r.At, func(p Record, at time.Time) int {
				if p.At.After(at) {
					return 1
				}
				return -1
			})
			if i > 0 && r.At.Sub(records[i-1].At) <= matchTime {
				for _, v := range records[i-1].Verdicts {
					if v.Task == task {
						said = v.Verdict
					}
				}
				if first.IsZero() {
					first = r.At
				}
				last = r.At
			}
			c.Pairs[said+">"+r.Outcome]++
			if said == Unknown || said == "NONE" {
				unknown++
			}
			switch r.Outcome {
			case Go:
				c.GoRuns++
				if said == Wait || said == Hold {
					c.Missed++
				}
			case Wait:
				waits++
				if said == Wait {
					found++
				}
			}
		}
		c.SpanHours = last.Sub(first).Hours()
		c.UnknownRate, c.FoundRate = rate(unknown, shown), rate(found, waits)
		need := func(ok bool, what string) {
			if !ok {
				c.Open = append(c.Open, what)
			}
		}
		need(last.Sub(first) >= needSpan, "7日未満")
		need(c.GoRuns >= needGo, fmt.Sprintf("実GO %d/%d件", c.GoRuns, needGo))
		need(c.Missed == 0, fmt.Sprintf("見逃し%d件", c.Missed))
		need(c.UnknownRate != nil && *c.UnknownRate <= mostWrong, "不明が5%超")
		need(c.FoundRate != nil && *c.FoundRate >= leastFound, "待機検出が8割未満か実績なし")
		need(c.NotShown == 0, fmt.Sprintf("実績の読めない回%d件", c.NotShown))
		c.Passed = len(c.Open) == 0
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b Compared) int { return cmp.Compare(a.Task, b.Task) })
	return
}

// Tokens keeps the four kinds apart, because they cost differently.
type Tokens struct {
	CacheRead  int64 `json:"cache_read"`
	CacheWrite int64 `json:"cache_write"`
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
}

func (t *Tokens) Add(o Tokens) {
	t.CacheRead += o.CacheRead
	t.CacheWrite += o.CacheWrite
	t.Input += o.Input
	t.Output += o.Output
}

// Weighted uses the factors of token-baseline.md. It is not the official use.
func (t Tokens) Weighted() float64 {
	return float64(t.CacheRead)*0.1 + float64(t.CacheWrite)*2 + float64(t.Input) + float64(t.Output)*5
}

// Session is one scheduled conversation with its use.
type Session struct {
	Actual
	End    time.Time
	Tokens Tokens
}

type Group struct {
	Day     string  `json:"day"`
	Agent   string  `json:"agent"`
	Name    string  `json:"name"` // An outcome, or an item.
	Runs    int     `json:"runs"`
	Minutes float64 `json:"minutes"`
	Tokens  Tokens  `json:"tokens"`
	// Overlaps counts runs of an item that began before another run of it ended.
	Overlaps int `json:"overlaps"`
	Failed   int `json:"failed"`
	Waited   int `json:"waited"`
}

type DayTotal struct {
	Day      string   `json:"day"`
	Agent    string   `json:"agent"`
	Runs     int      `json:"runs"`
	Work     int      `json:"work"`
	WaitRate *float64 `json:"wait_rate"` // Of the runs with a known outcome.
	Tokens   Tokens   `json:"tokens"`
	Weighted float64  `json:"weighted"`
	PerWork  *float64 `json:"weighted_per_work"`
	Changed  bool     `json:"changed"` // Worth a mutual review.
}

type Daily struct {
	Days     []DayTotal `json:"days"`
	Outcomes []Group    `json:"outcomes"`
	Items    []Group    `json:"items"`
}

// Logged is one line of the run log. Quality is taken only from its first word.
type Logged struct {
	Item, Summary string
	Start         time.Time
}

func agentOf(task string) string {
	if task == CodexTask {
		return "Codex"
	}
	return "Claude Code"
}

func Summarize(sessions []Session, log []Logged, zone *time.Location) Daily {
	sessions = slices.Clone(sessions)
	slices.SortStableFunc(sessions, func(a, b Session) int { return a.At.Compare(b.At) })

	totals, known := map[key]*DayTotal{}, map[key]int{}
	outcomes, items := map[key]*Group{}, map[key]*Group{}
	add := func(m map[key]*Group, k key, s Session) *Group {
		if m[k] == nil {
			m[k] = &Group{Day: k.day, Agent: k.agent, Name: k.name}
		}
		g := m[k]
		g.Runs++
		g.Minutes += max(0, s.End.Sub(s.At).Minutes())
		g.Tokens.Add(s.Tokens)
		return g
	}
	ended := map[string]time.Time{}
	for _, s := range sessions {
		k := key{s.At.In(zone).Format("2006-01-02"), agentOf(s.Task), ""}
		t := totals[k]
		if t == nil {
			t = &DayTotal{Day: k.day, Agent: k.agent}
			totals[k] = t
		}
		t.Runs++
		t.Tokens.Add(s.Tokens)
		name := s.Outcome
		if name == "" {
			name = "不明"
		} else {
			known[k]++
		}
		add(outcomes, key{k.day, k.agent, name}, s)
		if s.Outcome != Go {
			continue
		}
		t.Work++
		if s.Item == "" {
			continue
		}
		g := add(items, key{k.day, k.agent, s.Item}, s)
		if s.At.Before(ended[s.Item]) {
			g.Overlaps++
		}
		if s.End.After(ended[s.Item]) {
			ended[s.Item] = s.End
		}
	}
	for _, l := range log {
		if g := items[key{l.Start.In(zone).Format("2006-01-02"), "Claude Code", l.Item}]; g != nil {
			if strings.HasPrefix(l.Summary, "失敗") {
				g.Failed++
			} else if strings.HasPrefix(l.Summary, "待ち") {
				g.Waited++
			}
		}
	}
	d := Daily{Days: []DayTotal{}, Outcomes: groups(outcomes), Items: groups(items)}
	for k, t := range totals {
		t.WaitRate = rate(known[k]-t.Work, known[k])
		t.Weighted = t.Tokens.Weighted()
		if t.Work > 0 {
			v := t.Weighted / float64(t.Work)
			t.PerWork = &v
		}
		d.Days = append(d.Days, *t)
	}
	slices.SortFunc(d.Days, func(a, b DayTotal) int { return cmp.Or(cmp.Compare(a.Agent, b.Agent), cmp.Compare(a.Day, b.Day)) })
	for i := range d.Days {
		t := &d.Days[i]
		t.Changed = t.Work > 0
		if i > 0 && d.Days[i-1].Agent == t.Agent && t.WaitRate != nil && d.Days[i-1].WaitRate != nil {
			gap := *t.WaitRate - *d.Days[i-1].WaitRate
			t.Changed = t.Changed || max(gap, -gap) >= 0.05
		}
	}
	return d
}

type key struct{ day, agent, name string }

func groups(m map[key]*Group) []Group {
	out := []Group{}
	for _, g := range m {
		out = append(out, *g)
	}
	slices.SortFunc(out, func(a, b Group) int {
		return cmp.Or(cmp.Compare(a.Day, b.Day), cmp.Compare(a.Agent, b.Agent), cmp.Compare(a.Name, b.Name))
	})
	return out
}
