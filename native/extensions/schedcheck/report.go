package schedcheck

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Limits before any run may be held back. The user set the first four.
const (
	needSpan     = 7 * 24 * time.Hour
	needGo       = 40
	mostUnknown  = 0.05
	leastFound   = 0.80
	matchTime    = 2 * time.Minute
	settleTime   = matchTime + time.Minute // A wait may still turn into work, and its record may be late.
	longestCheck = time.Minute
	staleRecord  = time.Hour      // The runs start every 5 minutes.
	staleRun     = 24 * time.Hour // Of one schedule.
	brokenChecks = 3              // Failed checks in a row.
)

// Health tells whether the check itself works. It needs no record of a run.
type Health struct {
	Records    int        `json:"records"`
	Last       *time.Time `json:"last"`
	Unreadable int        `json:"unreadable"` // Lines of the log.
	Invalid    int        `json:"invalid"`
	Duplicates int        `json:"duplicates"`
	Errors     int        `json:"errors"`
	Working    bool       `json:"working"`
	Problems   []string   `json:"problems"`
}

// sound refuses a verdict that contradicts itself.
func (v Verdict) sound(at time.Time) bool {
	switch v.Verdict {
	case Go:
		return v.Launch != (v.Reason == "second_needs_two")
	case Unknown:
		return v.Launch
	case Hold:
		return !v.Launch
	case Wait:
		return !v.Launch && v.Until != nil && v.Recheck != nil && v.Until.After(at) && v.Recheck.After(at) && !v.Recheck.After(*v.Until)
	}
	return false
}

func (r Record) sound(tasks []string, now time.Time) bool {
	if r.Millis < 0 || r.Millis > longestCheck.Milliseconds() || r.At.IsZero() || r.done().After(now.Add(time.Millisecond)) || len(r.Verdicts) != len(tasks) {
		return false
	}
	for _, task := range tasks {
		i := slices.IndexFunc(r.Verdicts, func(v Verdict) bool { return v.Task == task })
		if i < 0 || !r.Verdicts[i].sound(r.At) || r.Error != "" && r.Verdicts[i].Verdict != Unknown {
			return false
		}
	}
	return true
}

// Examine gives the usable records in order and the health of the check.
func Examine(records []Record, unreadable int, tasks []string, now time.Time) ([]Record, Health) {
	h := Health{Unreadable: unreadable, Problems: []string{}}
	records = slices.Clone(records)
	slices.SortStableFunc(records, func(a, b Record) int { return a.At.Compare(b.At) })
	var good []Record
	failing := 0
	for _, r := range records {
		h.Records++
		if !r.sound(tasks, now) {
			h.Invalid++
			continue
		}
		if len(good) > 0 && good[len(good)-1].At.Equal(r.At) {
			h.Duplicates++
			continue
		}
		failing++
		if r.Error == "" {
			failing = 0
		} else {
			h.Errors++
		}
		good = append(good, r)
	}
	if len(good) > 0 {
		h.Last = &good[len(good)-1].At
	}
	problem := func(bad bool, what string) {
		if bad {
			h.Problems = append(h.Problems, what)
		}
	}
	problem(h.Last == nil, "使える予測がない")
	problem(h.Last != nil && now.Sub(*h.Last) > staleRecord, "予測が1時間以上止まっている")
	problem(failing >= brokenChecks, fmt.Sprintf("判定の失敗が%d回続いている", failing))
	problem(h.Unreadable > 0, fmt.Sprintf("読めない予測%d行", h.Unreadable))
	problem(h.Invalid > 0, fmt.Sprintf("無効な予測%d件", h.Invalid))
	problem(h.Duplicates > 0, fmt.Sprintf("重複した予測%d件", h.Duplicates))
	h.Working = len(h.Problems) == 0
	return good, h
}

type Compared struct {
	Task string `json:"task"`
	Runs int    `json:"runs"`
	// Pairs counts "prediction>outcome". NONE is a run without a prediction.
	Pairs       map[string]int `json:"pairs"`
	Missed      int            `json:"missed"`   // WAIT or HOLD although the run found work.
	Withheld    int            `json:"withheld"` // Launch false although the run found work, for any reason.
	Missing     int            `json:"missing"`  // Runs without a prediction that still held.
	NotShown    int            `json:"outcome_not_shown"`
	Repeated    int            `json:"repeated"` // Records of the same conversation.
	Running     int            `json:"running"`  // Not judged yet.
	Unreadable  int            `json:"unreadable"`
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

// Evidence is everything a comparison rests on. Records come from Examine.
type Evidence struct {
	Tasks   []string
	Records []Record
	Health  Health
	Runs    []Actual
	// Unreadable counts records of runs that nobody could read, by task.
	Unreadable map[string]int
	// Pending counts those that may still be being written.
	Pending map[string]int
	// Since is the start of the comparison. Zero means the first prediction.
	Since, Now time.Time
}

// Compare pairs each run with the last prediction that was complete before its
// launch, from the start of
// the comparison on. Missing evidence never passes. Work that a withheld run found
// counts against it even if another run might have done it, because no record
// proves that.
func Compare(e Evidence) []Compared {
	out := []Compared{}
	for _, task := range e.Tasks {
		out = append(out, e.compare(task))
	}
	return out
}

// over tells whether it was time to look again.
func (v Verdict) over(at time.Time) bool { return v.Recheck != nil && !v.Recheck.After(at) }

func (r Record) fresh(launch time.Time) bool { return launch.Sub(r.At) <= matchTime }

func (r Record) of(task string) Verdict {
	return r.Verdicts[slices.IndexFunc(r.Verdicts, func(v Verdict) bool { return v.Task == task })]
}

// prediction finds the last one that was complete before a launch. It is -1 if
// there is none, or if another one ran at the same time and said something else,
// because then nobody knows which of them a run would have used.
func (e Evidence) prediction(task string, launch time.Time) int {
	last := -1
	before := func(p Record) bool { return p.done().Before(launch) }
	for i, p := range e.Records {
		if before(p) { // If one that began earlier ended later, both ran at the same time.
			last = i
		}
	}
	if last < 0 {
		return -1
	}
	p := e.Records[last]
	for _, q := range e.Records {
		a, b := p.of(task), q.of(task)
		if before(q) && !q.done().Before(p.At) && (a.Verdict != b.Verdict || a.Launch != b.Launch || a.over(launch) != b.over(launch) || p.fresh(launch) != q.fresh(launch)) {
			return -1
		}
	}
	return last
}

// unsettled tells whether a later look at the record may show something else, or
// whether its times cannot be true yet.
func (a Actual) unsettled(now time.Time) bool {
	switch {
	case a.At.After(now) || a.Shown.After(now):
		return true
	case a.Outcome == "":
		return a.Running
	case a.Outcome == Go:
		return false
	}
	return now.Sub(a.At) <= settleTime
}

func (e Evidence) compare(task string) Compared {
	c := Compared{Task: task, Pairs: map[string]int{}, Open: []string{}, Unreadable: e.Unreadable[task], Running: e.Pending[task]}
	if e.Since.IsZero() && len(e.Records) > 0 {
		e.Since = e.Records[0].At
	}
	var runs []Actual
	seen := map[string]bool{}
	for _, r := range e.Runs {
		if r.Task == task && r.At.IsZero() {
			c.Unreadable++ // Nobody can tell whether it belongs to the comparison.
			continue
		}
		if r.Task != task || e.Since.IsZero() || r.At.Before(e.Since) {
			continue
		}
		if seen[r.Session] {
			c.Repeated++
			continue
		}
		seen[r.Session] = true
		runs = append(runs, r)
	}
	slices.SortFunc(runs, func(a, b Actual) int { return a.At.Compare(b.At) })
	shown, unknown, waits, found, used := 0, 0, 0, 0, map[int]bool{}
	var first, last time.Time
	for _, r := range runs {
		c.Runs++
		if r.unsettled(e.Now) {
			c.Running++
			continue
		}
		if r.Outcome == "" {
			c.NotShown++
			continue
		}
		shown++
		i := e.prediction(task, r.At)
		// Each run needs its own prediction, which still holds at that time.
		var v Verdict
		if i >= 0 && !used[i] && e.Records[i].fresh(r.At) {
			v = e.Records[i].of(task)
			if v.over(r.At) {
				v = Verdict{}
			}
			used[i] = true
		}
		if v.Verdict == "" {
			c.Missing++
			c.Pairs["NONE>"+r.Outcome]++
			continue
		}
		c.Pairs[v.Verdict+">"+r.Outcome]++
		if first.IsZero() {
			first = r.At
		}
		last = r.At
		if v.Verdict == Unknown {
			unknown++
		}
		switch r.Outcome {
		case Go:
			c.GoRuns++
			if v.Verdict == Wait || v.Verdict == Hold {
				c.Missed++
			}
			if !v.Launch {
				c.Withheld++
			}
		case Wait:
			waits++
			if v.Verdict == Wait {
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
	need(e.Health.Working, "判定器の異常: "+strings.Join(e.Health.Problems, "、"))
	need(last.Sub(first) >= needSpan, "7日未満")
	need(!last.IsZero() && e.Now.Sub(last) <= staleRun, "最後の照合から24時間を超えたか、照合がない")
	need(c.GoRuns >= needGo, fmt.Sprintf("実GO %d/%d件", c.GoRuns, needGo))
	need(c.Missed == 0, fmt.Sprintf("見逃し%d件", c.Missed))
	need(c.Withheld == 0, fmt.Sprintf("進められた回の起動見送り%d件（ほかの担当での代替は証明できない）", c.Withheld))
	need(c.Missing == 0, fmt.Sprintf("予測のない回%d件", c.Missing))
	need(c.UnknownRate != nil && *c.UnknownRate <= mostUnknown, "不明が5%超か実績なし")
	need(c.FoundRate != nil && *c.FoundRate >= leastFound, "待機検出が8割未満か実績なし")
	need(c.Running == 0, fmt.Sprintf("まだ確定していない回%d件（10分後に見直す）", c.Running))
	need(c.NotShown == 0, fmt.Sprintf("結果の分からない回%d件", c.NotShown))
	need(c.Unreadable == 0, fmt.Sprintf("読めない実績%d件", c.Unreadable))
	need(c.Repeated == 0, fmt.Sprintf("重複した実績%d件", c.Repeated))
	c.Passed = len(c.Open) == 0
	return c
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
	Day     string `json:"day"`
	Agent   string `json:"agent"`
	Runs    int    `json:"runs"`
	Work    int    `json:"work"`
	Unknown int    `json:"unknown"` // Outcome not shown. Never counted as a wait.
	// The share of waits is between these two, as far as outcomes are unknown.
	WaitLeast *float64 `json:"wait_rate_least"`
	WaitMost  *float64 `json:"wait_rate_most"`
	Tokens    Tokens   `json:"tokens"`
	Weighted  float64  `json:"weighted"`
	PerWork   *float64 `json:"weighted_per_work"`
	Changed   bool     `json:"changed"` // Review trigger among observed runs, not evidence of completion.
}

// ChangedFrom requires a five-point difference even if every unknown
// Codex outcome later resolves in the direction that narrows the gap.
func (t DayTotal) ChangedFrom(prev DayTotal) bool {
	if t.Work > 0 {
		return true
	}
	if prev.WaitLeast == nil || t.WaitLeast == nil {
		return false
	}
	// Compare counts before division: 0.95 - 0.90 rounds below 0.05.
	apart := func(high, low DayTotal) bool {
		minimum := int64(high.Runs - high.Work - high.Unknown)
		maximum := int64(low.Runs - low.Work - low.Unknown)
		if t.Agent == "Codex" {
			maximum += int64(low.Unknown)
		}
		return 20*(minimum*int64(low.Runs)-maximum*int64(high.Runs)) >= int64(high.Runs)*int64(low.Runs)
	}
	if t.Runs <= 0 || prev.Runs <= 0 || t.Agent == "Codex" && (prev.WaitMost == nil || t.WaitMost == nil) {
		return false
	}
	return apart(t, prev) || apart(prev, t)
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

	totals := map[key]*DayTotal{}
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
			t.Unknown++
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
	for _, t := range totals {
		t.WaitLeast, t.WaitMost = rate(t.Runs-t.Work-t.Unknown, t.Runs), rate(t.Runs-t.Work, t.Runs)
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
		if i > 0 && d.Days[i-1].Agent == t.Agent {
			t.Changed = t.ChangedFrom(d.Days[i-1])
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
