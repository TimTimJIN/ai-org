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
		Updates      []autopilot.Update
		Observations []autopilot.Observation
	}
	d := json.NewDecoder(os.Stdin)
	d.DisallowUnknownFields()
	if d.Decode(&x) != nil || d.Decode(new(any)) != io.EOF {
		os.Exit(2)
	}
	plans, err := autopilot.PlanSync(x.Updates, x.Observations)
	if err != nil || json.NewEncoder(os.Stdout).Encode(plans) != nil {
		os.Exit(1)
	}
}
