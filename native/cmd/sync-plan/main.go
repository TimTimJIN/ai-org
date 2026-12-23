// Command sync-plan emits decisions only. It cannot write to Notion.
package main

import (
	"ai-org/native/extensions/autopilot"
	"encoding/json"
	"io"
	"os"
)

func main() {
	var x struct {
		History      bool
		Children     *[]autopilot.ChildStatus
		Updates      []autopilot.Update
		Observations []autopilot.Observation
	}
	d := json.NewDecoder(os.Stdin)
	d.DisallowUnknownFields()
	if d.Decode(&x) != nil || d.Decode(new(any)) != io.EOF {
		os.Exit(2)
	}
	plan := autopilot.PlanSync
	if x.History {
		plan = autopilot.PlanHistory
	}
	var plans []autopilot.SyncPlan
	var err error
	if x.Children != nil {
		if !x.History {
			os.Exit(2)
		}
		plans, err = autopilot.AuditHistory(x.Updates, x.Observations, *x.Children)
	} else {
		plans, err = plan(x.Updates, x.Observations)
	}
	if err != nil || json.NewEncoder(os.Stdout).Encode(plans) != nil {
		os.Exit(1)
	}
}
