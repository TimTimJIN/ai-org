package funcsize

import (
	"strings"
	"unicode"
)

func (x Increase) valid() bool {
	return strings.TrimSpace(x.Package) != "" && x.Index >= 0 && x.Before >= 0 && x.After > 0 &&
		((x.Metric != "Function" && x.Key == (Key{})) || strings.TrimSpace(x.Key.Package) != "")
}

func (x Increase) identity() Increase {
	x.Before, x.After = 0, 0
	return x
}

func (x Increase) finding(rule string) Finding {
	key, detail := x.Key, x.Detail
	if x.Metric != "Function" {
		if key.Package == "" {
			key.Package = x.Package
		}
		detail = strings.TrimSpace(x.Metric + " " + detail)
	}
	return Finding{rule, key, x.Index, x.Before, x.After, detail}
}

func missingReason(e Entry) bool {
	reason := strings.TrimFunc(e.Reason, func(c rune) bool { return unicode.IsSpace(c) || c == '。' })
	return strings.TrimSpace(e.Change) == "" || reason == "" || reason == "機能追加" || reason == "機能の追加"
}

func (r *Report) ledger(in Input) bool {
	if len(in.Legacy) > in.LegacyMax {
		r.Violations = append(r.Violations, Finding{"legacy-over", Key{}, 0, in.LegacyMax, len(in.Legacy), ""})
	}
	known := map[Entry]int{}
	for _, e := range in.BaseLegacy {
		known[e]++
	}
	chains := map[Increase][]Increase{}
	for _, x := range r.Increases {
		if !x.valid() {
			return false
		}
		chains[x.identity()] = nil
	}
	for group, entries := range [][]Entry{in.Legacy, in.Ledger} {
		for _, e := range entries {
			x := e.Increase
			if !x.valid() {
				return false
			}
			if group == 1 && missingReason(e) {
				r.Violations = append(r.Violations, x.finding("ledger-reason"))
			}
			id := x.identity()
			_, used := chains[id]
			if group == 0 {
				if known[e] == 0 {
					r.Notes = append(r.Notes, x.finding("legacy-added"))
				} else {
					known[e]--
					// It was written before the comparison commit, so a person must check whether it really
					// explains this increase. If a new Ledger entry explains it, remove this one: left in
					// place, the two overlap and Check rejects the chain.
					if used {
						r.Notes = append(r.Notes, x.finding("legacy-reused"))
					}
				}
			}
			if !used {
				r.Notes = append(r.Notes, x.finding("ledger-unused"))
				continue
			}
			chains[id] = append(chains[id], x)
			if group == 1 {
				r.Notes = append(r.Notes, x.finding("needs-approval"))
			}
		}
	}
	for _, x := range r.Increases {
		chain := chains[x.identity()]
		if len(chain) == 0 {
			r.Violations = append(r.Violations, x.finding("ledger-missing"))
			continue
		}
		if duplicateStep(chain) {
			r.Violations = append(r.Violations, x.finding("ledger-duplicate"))
		} else if !connected(x, chain) {
			r.Violations = append(r.Violations, x.finding("ledger-gap"))
		}
	}
	return true
}

func duplicateStep(chain []Increase) bool {
	seen := map[Increase]bool{}
	for _, x := range chain {
		if seen[x] {
			return true
		}
		seen[x] = true
	}
	return false
}

// connected reports whether the steps, each of them an increase, lead from x.Before to x.After.
func connected(x Increase, chain []Increase) bool {
	want := x.Before
	for _, step := range chain {
		if step.Before != want || step.After <= step.Before {
			return false
		}
		want = step.After
	}
	return want == x.After
}
