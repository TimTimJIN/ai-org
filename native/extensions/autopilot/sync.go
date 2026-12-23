package autopilot

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The connector reads Notion immediately before planning. The planner has no
// credentials or network access. Ack only after a fresh read shows the marker.
type Update struct {
	ID, Case, Page, Note string
	Revision             int
}
type Observation struct{ ID, Case, Page, Status, Body string }
type SyncPlan struct{ ID, Page, Action, Marker string }

var pageID = regexp.MustCompile("^[a-f0-9]{32}$")

// A reference must be a whole field in the management section, never
// a substring of another identifier or a later progress note.
func mentionsCase(body, id string) bool {
	before, _, _ := strings.Cut(body, "## ai-org-sync-")
	before = strings.ReplaceAll(before, "<br />", "\n")
	count := 0
	for _, line := range strings.Split(before, "\n") {
		value := strings.TrimSpace(line)
		if caseID.MatchString(value) && value != id {
			return false
		}
		if value == id {
			count++
		}
	}
	return count == 1
}

func PlanSync(updates []Update, observations []Observation) ([]SyncPlan, error) {
	pages := map[string]Observation{}
	ids, cases := map[string]bool{}, map[string]bool{}
	for _, o := range observations {
		if !pageID.MatchString(o.Page) || pages[o.Page].Page != "" || ids[o.ID] || cases[o.Case] {
			return nil, invalid
		}
		pages[o.Page] = o
		ids[o.ID] = true
		cases[o.Case] = true
	}
	var plans []SyncPlan
	ids = map[string]bool{}
	usedPages, usedCases := map[string]bool{}, map[string]bool{}
	for _, u := range updates {
		if usedPages[u.Page] || usedCases[u.Case] {
			return nil, invalid
		}
		usedPages[u.Page], usedCases[u.Case] = true, true
		if !caseID.MatchString(u.Case) || !pageID.MatchString(u.Page) || !stepID.MatchString(u.ID) || u.Revision < 1 || ids[u.ID] || strings.TrimSpace(u.Note) == "" || strings.ContainsAny(u.Note, "\r\n") || strings.Contains(u.Note, "ai-org-sync-") {
			return nil, invalid
		}
		ids[u.ID] = true
		marker := fmt.Sprintf("ai-org-sync-%s-r%d", u.ID, u.Revision)
		p := SyncPlan{u.ID, u.Page, "inspect", marker}
		o, ok := pages[u.Page]
		if !ok {
			p.Action = "refetch"
		} else if o.ID == u.ID && o.Case == u.Case && mentionsCase(o.Body, u.Case) {
			var err error
			p, err = u.match(o, p)
			if err != nil {
				return nil, err
			}
		}
		plans = append(plans, p)
	}
	return plans, nil
}

// PlanHistory checks all revisions before proposing at most one write per
// page. After any write the caller must fetch the page and plan again.
func PlanHistory(updates []Update, observations []Observation) ([]SyncPlan, error) {
	group := map[string][]Update{}
	var order []string
	for _, u := range updates {
		if len(group[u.ID]) == 0 {
			order = append(order, u.ID)
		}
		group[u.ID] = append(group[u.ID], u)
	}
	var heads []Update
	for _, id := range order {
		list := group[id]
		slices.SortFunc(list, func(a, b Update) int {
			if a.Revision < b.Revision {
				return -1
			}
			if a.Revision > b.Revision {
				return 1
			}
			return 0
		})
		for i, u := range list {
			if u.Revision != i+1 || u.Case != list[0].Case || u.Page != list[0].Page {
				return nil, invalid
			}
			if _, err := PlanSync([]Update{u}, nil); err != nil {
				return nil, err
			}
		}
		heads = append(heads, list[len(list)-1])
	}
	plans, err := PlanSync(heads, observations)
	if err != nil {
		return nil, err
	}
	for _, o := range observations {
		if len(group[o.ID]) == 0 {
			return nil, invalid
		}
	}
	for i, p := range plans {
		if p.Action == "refetch" {
			continue
		}
		list := group[p.ID]
		idx := slices.IndexFunc(observations, func(o Observation) bool { return o.Page == p.Page })
		o := observations[idx]
		// Match the complete prefix, including notes, not just the last marker.
		lines := strings.Split(o.Body, "\n")
		next := 0
		for j, line := range lines {
			if !strings.Contains(line, "ai-org-sync-") {
				continue
			}
			if next >= len(list) || line != fmt.Sprintf("## ai-org-sync-%s-r%d", p.ID, next+1) || j+2 >= len(lines) || lines[j+1] != "" || lines[j+2] != list[next].Note {
				next = -1
				break
			}
			next++
		}
		if next < 0 {
			plans[i].Action = "inspect"
			continue
		}
		if next < len(list) {
			one, e := PlanSync([]Update{list[next]}, []Observation{o})
			if e != nil {
				return nil, e
			}
			plans[i] = one[0]
		}
	}
	return plans, nil
}

func (u Update) match(o Observation, p SyncPlan) (SyncPlan, error) {
	marker := p.Marker
	count, latest := 0, 0
	ordered := true
	prefix := "## ai-org-sync-" + u.ID + "-r"
	for _, line := range strings.Split(o.Body, "\n") {
		if suffix, ok := strings.CutPrefix(strings.TrimSpace(line), prefix); ok {
			n, err := strconv.Atoi(suffix)
			if err != nil || n < 1 || strconv.Itoa(n) != suffix {
				return SyncPlan{}, invalid
			}
			if n != latest+1 {
				ordered = false
			}
			latest = n
		} else if strings.Contains(line, "ai-org-sync-") {
			ordered = false
		}
		if strings.TrimSpace(line) == "## "+marker {
			count++
		}
	}
	switch {
	case !ordered || latest > u.Revision || latest > 0 && o.Status != "進行中":
		p.Action = "inspect"
	case count == 1 && strings.Contains("\n"+o.Body+"\n", "\n## "+marker+"\n\n"+u.Note+"\n"):
		p.Action = "ack"
	case count != 0 || strings.Contains(o.Body, marker) || latest != u.Revision-1:
		p.Action = "inspect"
	case o.Status == "進行中":
		p.Action = "append"
	case o.Status == "未着手":
		p.Action = "start"
	}
	return p, nil
}

// ChildStatus compares the last verified child STATUS with a fresh read.
// A Notion acknowledgement alone cannot establish three-way agreement.
type ChildStatus struct{ ID, Case, Marker, Hash, CurrentHash string }

var statusDigest = regexp.MustCompile("^[a-fA-F0-9]{64}$")

func AuditHistory(updates []Update, observations []Observation, children []ChildStatus) ([]SyncPlan, error) {
	// A previously completed, explicitly scoped task may only be acknowledged.
	// Never reopen it, request a write, or infer release or acceptance.
	current := slices.Clone(observations)
	closed := map[string]bool{}
	for i, o := range current {
		if o.Status == "完了" {
			closed[o.ID] = true
			current[i].Status = "進行中"
		}
	}
	plans, err := PlanHistory(updates, current)
	if err != nil {
		return nil, err
	}
	byID := map[string]ChildStatus{}
	known := map[string]Update{}
	for _, u := range updates {
		known[fmt.Sprintf("ai-org-sync-%s-r%d", u.ID, u.Revision)] = u
	}
	for _, c := range children {
		if _, ok := byID[c.ID]; ok || !stepID.MatchString(c.ID) {
			return nil, invalid
		}
		byID[c.ID] = c
	}
	for i, p := range plans {
		child, ok := byID[p.ID]
		delete(byID, p.ID)
		if !ok {
			if p.Action == "ack" {
				plans[i].Action = "read_child"
			}
			continue
		}
		if p.Action != "ack" && p.Action != "append" && p.Action != "start" {
			continue
		}
		prior, found := known[child.Marker]
		if !found || prior.ID != p.ID || prior.Case != child.Case || !statusDigest.MatchString(child.Hash) || !statusDigest.MatchString(child.CurrentHash) || !strings.EqualFold(child.Hash, child.CurrentHash) {
			plans[i].Action = "inspect"
		} else if p.Action != "ack" {
			// A verified receipt means the page once contained at least this
			// revision. A missing prefix may reflect deletion or a stale read.
			// Do not replay an earlier revision or reopen the page automatically.
			if prior.Revision >= known[p.Marker].Revision {
				plans[i].Action = "inspect"
			}
		} else if p.Marker != child.Marker {
			plans[i].Action = "refresh_child"
		}
	}
	for i, p := range plans {
		if !closed[p.ID] {
			continue
		}
		scope, explicit := strings.CutPrefix(known[p.Marker].Note, "検証範囲内で完了。")
		if p.Action != "ack" || !explicit || strings.TrimSpace(scope) == "" {
			plans[i].Action = "inspect"
		}
	}
	if len(byID) > 0 {
		return nil, invalid
	}
	return plans, nil
}
