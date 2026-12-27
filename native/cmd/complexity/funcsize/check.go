package funcsize

import (
	"cmp"
	"errors"
	"slices"
	"strings"
	"time"
)

const (
	HardLimit = 30
	ListLimit = 20
)

type Limit struct {
	Key   Key
	Value int
}
type Exception struct {
	Key                       Key
	Value                     int
	Reason, Approved, Expires string
}
type Increase struct {
	Package, Metric string
	Key             Key
	Index           int
	Detail          string
	Before, After   int
}
type Entry struct {
	Increase       Increase
	Change, Reason string
}
type Input struct {
	Now, Base                  []Func
	Caps, BaseCaps             []Limit
	Exceptions, BaseExceptions []Exception
	Ledger, Legacy             []Entry
	BaseLegacy                 []Entry
	LegacyMax                  int
	PackageIncreases           []Increase
	Today                      string
}
type Finding struct {
	Rule                 string
	Key                  Key
	Index, Before, After int
	Detail               string
}
type Report struct {
	Violations, Notes []Finding
	Increases         []Increase
}

type ranks map[Key][]int

func (r ranks) at(k Key, i int) int {
	if i >= len(r[k]) {
		return 0
	}
	return r[k][i]
}

func (r ranks) sort() {
	for _, v := range r {
		slices.Sort(v)
		slices.Reverse(v)
	}
}

func valid(k Key, v int) bool { return strings.TrimSpace(k.Package) != "" && v > 0 }

func functions(list []Func) ranks {
	r := ranks{}
	for _, f := range list {
		if !valid(f.Key, f.Value) {
			return nil
		}
		r[f.Key] = append(r[f.Key], f.Value)
	}
	r.sort()
	return r
}

func limits(list []Limit) ranks {
	r := ranks{}
	for _, l := range list {
		if !valid(l.Key, l.Value) {
			return nil
		}
		r[l.Key] = append(r[l.Key], l.Value)
	}
	r.sort()
	return r
}

// Check reports policy findings without deciding approval.
func Check(in Input) (Report, error) {
	invalid := errors.New("照合する入力の形式が正しくありません")
	today, err := time.Parse(time.DateOnly, in.Today)
	now, base := functions(in.Now), functions(in.Base)
	caps, old := limits(in.Caps), limits(in.BaseCaps)
	if err != nil || now == nil || base == nil || caps == nil || old == nil || in.LegacyMax < 0 {
		return Report{}, invalid
	}
	r := Report{[]Finding{}, []Finding{}, append([]Increase{}, in.PackageIncreases...)}
	allowed := r.checkCaps(now, caps, old)
	if !r.exceptions(in.Exceptions, in.BaseExceptions, today, allowed) {
		return Report{}, invalid
	}
	allowed.sort()
	r.compare(now, base, allowed)
	r.sameKey(in.Now, in.Base, now, base)
	if !r.ledger(in) {
		return Report{}, invalid
	}
	slices.SortFunc(r.Increases, func(a, b Increase) int {
		return cmp.Or(
			cmp.Compare(a.Package, b.Package), cmp.Compare(a.Metric, b.Metric),
			compareKey(a.Key, b.Key), cmp.Compare(a.Index, b.Index),
			cmp.Compare(a.Detail, b.Detail), cmp.Compare(a.Before, b.Before),
			cmp.Compare(a.After, b.After),
		)
	})
	slices.SortFunc(r.Violations, compareFinding)
	slices.SortFunc(r.Notes, compareFinding)
	return r, nil
}

func compareFinding(a, b Finding) int {
	return cmp.Or(
		compareKey(a.Key, b.Key), cmp.Compare(a.Index, b.Index),
		cmp.Compare(a.Rule, b.Rule), cmp.Compare(a.Before, b.Before),
		cmp.Compare(a.After, b.After), cmp.Compare(a.Detail, b.Detail),
	)
}

func (r *Report) checkCaps(now, caps, old ranks) ranks {
	allowed := ranks{}
	for k, values := range caps {
		if !k.Literal {
			allowed[k] = slices.Clone(values)
		}
		for i, v := range values {
			prev := old.at(k, i)
			if prev == 0 {
				r.Violations = append(r.Violations, Finding{"cap-new", k, i, 0, v, ""})
			} else if v > prev {
				r.Violations = append(r.Violations, Finding{"cap-raised", k, i, prev, v, ""})
			}
			if k.Literal {
				r.Violations = append(r.Violations, Finding{"literal-exempt", k, i, 0, v, ""})
				continue
			}
			current := now.at(k, i)
			if current <= HardLimit {
				r.Notes = append(r.Notes, Finding{"cap-remove", k, i, v, current, ""})
			} else if current < v {
				r.Notes = append(r.Notes, Finding{"cap-lower", k, i, v, current, ""})
			}
		}
	}
	return allowed
}

func (r *Report) exceptions(list, base []Exception, today time.Time, allowed ranks) bool {
	prior := map[Key]Exception{}
	for _, e := range base {
		prior[e.Key] = e
	}
	seen := map[Key]bool{}
	for _, e := range list {
		start, a := time.Parse(time.DateOnly, e.Approved)
		end, b := time.Parse(time.DateOnly, e.Expires)
		if a != nil || b != nil || !valid(e.Key, e.Value) {
			return false
		}
		n := len(r.Violations)
		fail := func(rule string) { r.Violations = append(r.Violations, Finding{rule, e.Key, 0, 0, e.Value, e.Reason}) }
		if old, ok := prior[e.Key]; seen[e.Key] || (ok && old != e) {
			fail("exception-renewal")
		}
		seen[e.Key] = true
		if e.Key.Literal {
			fail("literal-exempt")
		}
		if strings.TrimSpace(e.Reason) == "" {
			fail("exception-reason")
		}
		if end.Before(start) || end.After(start.AddDate(0, 0, 90)) {
			fail("exception-term")
		}
		if today.After(end) {
			fail("exception-expired")
		}
		if today.Before(start) {
			fail("exception-future")
		}
		if len(r.Violations) == n {
			allowed[e.Key] = append(allowed[e.Key], e.Value)
			r.Notes = append(r.Notes, Finding{"needs-approval", e.Key, 0, 0, e.Value, e.Reason})
		}
	}
	return true
}

func (r *Report) compare(now, base, allowed ranks) {
	for k, values := range now {
		for i, v := range values {
			prev := base.at(k, i)
			if v > ListLimit && v > prev {
				r.Increases = append(r.Increases, Increase{k.Package, "Function", k, i, "", prev, v})
			}
			limit := max(HardLimit, allowed.at(k, i))
			if v > limit {
				rule := "over"
				if k.Literal {
					rule = "literal-over"
				}
				r.Violations = append(r.Violations, Finding{rule, k, i, limit, v, ""})
			}
		}
	}
}
