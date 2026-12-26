package main

import (
	"slices"
	"strings"
)

// A local checklist only. Never authorize a release, transmit inputs or
// suppress the two independent reviews based on a risk classification.
type reviewPlan struct {
	Risk          string
	Required      [2]string
	SyntheticOnly bool
	Focus         []string
}

func reviewTargets(targets []string) reviewPlan {
	p := reviewPlan{Risk: "standard", Required: [2]string{"Claude Code", "Gemini"}, SyntheticOnly: true}
	focus := map[string]bool{"behavior-and-regression": true, "missing-evidence": true}
	unknown, known := false, false
	for _, target := range targets {
		if target == module {
			continue
		}
		name, ok := strings.CutPrefix(target, module+"/")
		if !ok {
			unknown = true
			continue
		}
		known = true
		switch name {
		case "cmd/measure", "cmd/complexity", "cmd/complexity/funcsize", "cmd/impact", "cmd/runstats":
			focus["measurement-validity"] = true
			continue
		case "cmd/phase-report", "cmd/watch-report":
			focus["evidence-and-freshness"] = true
			focus["accessible-status"] = true
		case "extensions/desktop":
			focus["accessible-status"] = true
			focus["confirmation-and-recovery"] = true
		case "internal/editing", "internal/casestore", "internal/catalog", "internal/knowledge", "internal/policy":
			focus["ownership-and-persistence"] = true
		case "extensions/autopilot", "extensions/relay", "cmd/codex-watch", "cmd/phase-next":
			focus["stop-retry-and-concurrency"] = true
		case "cmd/ai-org", "cmd/forward", "extensions/dev", "cmd/check":
			focus["compatibility-and-release-gates"] = true
		case "cmd/sync-plan":
			focus["duplicate-and-replay"] = true
		default:
			unknown = true
			continue
		}
		p.Risk = "high"
	}
	if unknown || !known {
		p.Risk = "full"
		focus["all-domains"] = true
		focus["manual-scope-check"] = true
	}
	for key := range focus {
		p.Focus = append(p.Focus, key)
	}
	slices.Sort(p.Focus)
	return p
}
