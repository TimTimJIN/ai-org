// Command launch-routes labels scheduled task actions given as JSON on stdin.
// It never queries or changes a scheduler. A script hides what it starts, so
// only native routes pass; everything else enabled is left for a person.
package main

import (
	"ai-org/native/extensions/autopilot"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
)

type action struct {
	Name, Execute, Arguments string
	Enabled                  *bool
}

type label struct {
	Name, Route string
	Enabled     bool
}

// report omits the commands themselves, which can hold local paths.
func report(in io.Reader, out io.Writer) (clear bool, err error) {
	const limit = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(in, limit+1))
	if err != nil || len(raw) > limit {
		return false, errors.New("invalid input")
	}
	var actions []action
	if json.Unmarshal(raw, &actions) != nil || len(actions) == 0 {
		return false, errors.New("invalid input")
	}
	labels := make([]label, 0, len(actions))
	enabled := 0
	blocked := false
	for _, a := range actions {
		if a.Name == "" || a.Enabled == nil {
			return false, errors.New("invalid action")
		}
		l := label{a.Name, autopilot.LaunchRoute(a.Execute, a.Arguments), *a.Enabled}
		if l.Enabled {
			enabled++
			blocked = blocked || l.Route != "native"
		}
		labels = append(labels, l)
	}
	// Nothing enabled proves nothing about the routes.
	return enabled > 0 && !blocked, json.NewEncoder(out).Encode(labels)
}

func main() {
	clear, err := report(os.Stdin, os.Stdout)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if !clear {
		os.Exit(1)
	}
}
