package main

import (
	"ai-org/native/internal/allocate"
	"encoding/json"
	"flag"
	"io"
	"slices"
	"time"
)

// allocateCommand suggests who works next. It changes no role and starts nothing.
func allocateCommand(args []string, out io.Writer) error {
	f := flag.NewFlagSet("allocate", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	file := f.String("file", "", "")
	codex := f.String("codex", "", "")
	age := f.Duration("max-age", 30*time.Minute, "")
	var task allocate.Task
	f.BoolVar(&task.Essential, "essential", false, "")
	f.StringVar(&task.Implementer, "implementer", "", "")
	f.StringVar(&task.Previous, "previous", "", "")
	f.IntVar(&task.Reviewers, "reviewers", 1, "")
	if f.Parse(args[1:]) != nil || f.NArg() != 0 || *file == "" || *age <= 0 || task.Reviewers < 1 || task.Reviewers > 3 {
		return errArguments
	}
	raw, err := readSmall(*file)
	if err != nil {
		return err
	}
	c, err := allocate.Parse(raw)
	if err != nil {
		return err
	}
	if *codex != "" {
		home, err := codexHome()
		if err != nil {
			return err
		}
		rows, err := codexUsage(home, *codex)
		if err != nil {
			return err
		}
		if c, err = allocate.Merge(c, rows); err != nil {
			return err
		}
	}
	now := time.Now()
	stamp := func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.Format(time.RFC3339)
	}
	type agent struct {
		ID        string `json:"id"`
		Level     string `json:"level"`
		Remaining int    `json:"remaining_percent"` // -1 is unknown.
		ResetsAt  string `json:"resets_at,omitempty"`
		Reason    string `json:"reason"`
	}
	var agents []agent
	for _, s := range allocate.Assess(c, now, *age) {
		agents = append(agents, agent{s.ID, s.Level, s.Remaining, stamp(s.ResetsAt), s.Reason})
	}
	d := allocate.Choose(c, task, now, *age)
	e := json.NewEncoder(out)
	e.SetEscapeHTML(false)
	e.SetIndent("", " ")
	return e.Encode(struct {
		Decision    string   `json:"decision"`
		Implementer string   `json:"implementer"`
		Reviewers   []string `json:"reviewers"`
		Reasons     []string `json:"reasons"`
		RetryAt     string   `json:"retry_at,omitempty"`
		Agents      []agent  `json:"agents"`
	}{d.Decision, d.Implementer, append([]string{}, d.Reviewers...), slices.Concat([]string{}, d.Reasons), stamp(d.RetryAt), agents})
}
