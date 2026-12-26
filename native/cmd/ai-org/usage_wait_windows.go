package main

import (
	"ai-org/native/extensions/autopilot"
	"ai-org/native/internal/allocate"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"
)

// criticalUse is the used percentage that allocate calls critical: 10% remains.
const criticalUse = 90

// clockSlack keeps the records just read when the clock is corrected a little.
const clockSlack = 5 * time.Minute

// Every relay needs both, whoever implements.
var relayAgents = []allocate.Agent{
	{ID: "codex", Name: "Codex", State: "ready", Roles: []string{"implement", "review"}},
	{ID: "claude-code", Name: "Claude Code", State: "ready", Roles: []string{"implement", "review"}},
}

func withRelayAgents(agents []allocate.Agent) []allocate.Agent {
	for _, a := range relayAgents {
		if !slices.ContainsFunc(agents, func(b allocate.Agent) bool { return a.ID == b.ID }) {
			agents = append(agents, a)
		}
	}
	return agents
}

func parseAgents(raw []byte) (allocate.Config, error) {
	c, err := allocate.Parse(raw)
	if err != nil {
		return c, fmt.Errorf("%s が壊れています: %w", autopilot.AgentsFile, err)
	}
	return c, nil
}

// usageWait tells until when a relay should not start because an agent it needs
// has almost no usage left. The zero time means that nothing speaks against it:
// unknown usage never waits, and neither does a record whose window was reset.
// codex reads fresher records of Codex. Its failure only leaves them unknown.
func usageWait(root *os.Root, codex func() ([]allocate.Usage, error), clock func() time.Time) (time.Time, error) {
	var until time.Time
	raw, found, err := autopilot.ReadAgents(root)
	if err != nil {
		return until, fmt.Errorf("%s を読めません: %w", autopilot.AgentsFile, err)
	}
	if !found {
		return until, nil
	}
	c, err := parseAgents(raw)
	if err != nil {
		return until, err
	}
	c.Agents = withRelayAgents(c.Agents) // A record of Codex needs its agent.
	rows, unread := codex()
	now := clock()
	// A clock set back leaves future records. Merged, they would hide valid ones.
	future := func(u allocate.Usage) bool { return u.ReadAt.After(now.Add(clockSlack)) }
	c.Usage = slices.DeleteFunc(c.Usage, future)
	if unread == nil {
		if merged, err := allocate.Merge(c, slices.DeleteFunc(rows, future)); err == nil {
			c = merged
		}
	}
	for _, u := range c.Usage {
		needed := slices.ContainsFunc(relayAgents, func(a allocate.Agent) bool { return a.ID == u.Agent })
		if needed && u.UsedPercent >= criticalUse && now.Before(u.ResetsAt) && u.ResetsAt.After(until) {
			until = u.ResetsAt
		}
	}
	return until, nil
}

// setUsage records what someone read from an agent's own display. Only the row
// of the same agent and window is replaced.
func setUsage(root *os.Root, u allocate.Usage) ([]byte, error) {
	if !slices.ContainsFunc(relayAgents, func(a allocate.Agent) bool { return a.ID == u.Agent }) {
		return nil, errors.New("担当は codex か claude-code を指定してください。")
	}
	return autopilot.ChangeAgents(root, func(old []byte) ([]byte, error) {
		c := allocate.Config{SchemaVersion: 1}
		if old != nil {
			var err error
			if c, err = parseAgents(old); err != nil {
				return nil, err
			}
		}
		c.Agents = withRelayAgents(c.Agents)
		c.Usage = append(slices.DeleteFunc(c.Usage, func(v allocate.Usage) bool { return v.Agent == u.Agent && v.Window == u.Window }), u)
		data, err := json.MarshalIndent(c, "", " ")
		if err != nil {
			return nil, err
		}
		_, err = allocate.Parse(data)
		return data, err
	})
}
