package progress

import (
	"cmp"
	"errors"
	"slices"
	"strings"
	"time"
)

type Row struct {
	Item, Case, State, Next, Title string
	Held                           bool
}
type Turn struct {
	Item, Case, Agent string
	Start, Last       time.Time
}
type Claim struct {
	Case, Title, Agent string
	Since, Last        time.Time
}
type Done struct {
	Item, Summary string
	End           time.Time
}
type Input struct {
	Now     time.Time
	Stopped bool
	Rows    []Row
	Turns   []Turn
	Claims  []Claim
	Done    []Done
	Recent  int
}
type Work struct {
	Item, Case, Title, Agent string
	Start, Last              time.Time
	Late, Listed             bool
}
type View struct {
	Stopped                             bool
	Working                             []Work
	Ordered, User, Held, Ready, Waiting []Row
	Recent                              []Done
	Phases                              []Phase
}

// Phase counts only current rows. Removed completions are unavailable.
type Phase struct {
	Name        string
	Done, Total int
}

func phaseName(item string) string {
	prefix, _, ok := strings.Cut(item, "-")
	if !ok || len(prefix) < 2 || prefix[0] != 'P' || strings.Trim(prefix[1:], "0123456789") != "" {
		return "その他"
	}
	n := strings.TrimLeft(prefix[1:], "0")
	if n == "" {
		n = "0"
	}
	return "Phase " + n
}

func Build(in Input) (View, error) {
	v := View{Stopped: in.Stopped, Working: []Work{}, Ordered: []Row{}, User: []Row{}, Held: []Row{}, Ready: []Row{}, Waiting: []Row{}, Recent: []Done{}, Phases: []Phase{}}
	if in.Now.IsZero() {
		return View{}, errors.New("現在時刻がありません")
	}
	buckets := map[string]*[]Row{"ready": &v.Ready, "user": &v.User, "blocked": &v.Waiting, "autopilot": &v.Ordered, "done": nil}
	rows := map[string]Row{}
	only := map[string]string{}
	phases := map[string]*Phase{}
	for _, r := range in.Rows {
		_, ok := buckets[r.State]
		if !ok || r.Item == "" || rows[r.Item].Item != "" {
			return View{}, errors.New("順番表の項目が不正です")
		}
		rows[r.Item] = r
		if _, exists := only[r.Case]; exists {
			only[r.Case] = ""
		} else {
			only[r.Case] = r.Item
		}
		name := phaseName(r.Item)
		if phases[name] == nil {
			phases[name] = &Phase{Name: name}
		}
		phases[name].Total++
		if r.State == "done" {
			phases[name].Done++
		}
	}
	for _, p := range phases {
		v.Phases = append(v.Phases, *p)
	}
	slices.SortFunc(v.Phases, func(a, b Phase) int {
		if a.Name == b.Name {
			return 0
		}
		if a.Name == "その他" {
			return 1
		}
		if b.Name == "その他" {
			return -1
		}
		return cmp.Or(cmp.Compare(len(a.Name), len(b.Name)), cmp.Compare(a.Name, b.Name))
	})

	active := map[string]bool{}
	listed := map[string]bool{}
	titles := map[string]string{}
	for _, c := range in.Claims {
		titles[c.Case] = c.Title
	}
	// An empty case is unknown and never matches another one.
	delete(only, "")
	delete(titles, "")
	add := func(w Work) {
		if title := rows[w.Item].Title; title != "" {
			w.Title = title
		}
		last := w.Last
		if last.IsZero() {
			last = w.Start
		}
		w.Late = in.Now.Sub(last) >= 30*time.Minute
		if !w.Late {
			active[w.Item] = true
		}
		v.Working = append(v.Working, w)
	}
	for _, t := range in.Turns {
		listed[t.Case] = t.Case != ""
		add(Work{Item: t.Item, Case: t.Case, Title: titles[t.Case], Agent: t.Agent, Start: t.Start, Last: t.Last, Listed: true})
	}
	for _, c := range in.Claims {
		if !listed[c.Case] {
			add(Work{Item: only[c.Case], Case: c.Case, Title: c.Title, Agent: c.Agent, Start: c.Since, Last: c.Last})
		}
	}
	slices.SortStableFunc(v.Working, func(a, b Work) int {
		return cmp.Or(a.Start.Compare(b.Start), cmp.Compare(a.Case, b.Case), cmp.Compare(a.Item, b.Item))
	})
	for _, r := range in.Rows {
		if active[r.Item] || r.State == "done" {
			continue
		}
		dest := buckets[r.State]
		if r.Held {
			dest = &v.Held
		}
		*dest = append(*dest, r)
	}
	if in.Recent > 0 {
		v.Recent = append(v.Recent, in.Done...)
		slices.Reverse(v.Recent)
		slices.SortStableFunc(v.Recent, func(a, b Done) int { return b.End.Compare(a.End) })
		v.Recent = v.Recent[:min(in.Recent, len(v.Recent))]
	}
	return v, nil
}
