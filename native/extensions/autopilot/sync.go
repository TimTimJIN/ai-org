package autopilot

import (
	"fmt"
	"regexp"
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
		} else if o.ID == u.ID && o.Case == u.Case && strings.Contains(o.Body, u.Case) {
			count, latest := 0, 0
			prefix := "## ai-org-sync-" + u.ID + "-r"
			for _, line := range strings.Split(o.Body, "\n") {
				if suffix, ok := strings.CutPrefix(strings.TrimSpace(line), prefix); ok {
					n, err := strconv.Atoi(suffix)
					if err != nil || n < 1 || strconv.Itoa(n) != suffix {
						return nil, invalid
					}
					latest = max(latest, n)
				}
				if strings.TrimSpace(line) == "## "+marker {
					count++
				}
			}
			switch {
			case count == 1 && strings.Contains("\n"+o.Body+"\n", "\n## "+marker+"\n\n"+u.Note+"\n"):
				p.Action = "ack"
			case count != 0 || strings.Contains(o.Body, marker) || latest != u.Revision-1:
				p.Action = "inspect"
			case o.Status == "進行中":
				p.Action = "append"
			case o.Status == "未着手":
				p.Action = "start"
			}
		}
		plans = append(plans, p)
	}
	return plans, nil
}
