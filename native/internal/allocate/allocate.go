// Package allocate picks who implements and who reviews from recorded usage limits.
// It knows no product, reads no file and calls no model.
package allocate

import (
	"slices"
	"time"
)

type Standing struct {
	ID        string
	Level     string
	Remaining int
	ResetsAt  time.Time
	Reason    string
}

type Task struct {
	Essential   bool
	Implementer string
	Reviewers   int
	Previous    string
}

type Choice struct {
	Decision    string
	Implementer string
	Reviewers   []string
	Reasons     []string
	RetryAt     time.Time
}

func Assess(c Config, now time.Time, maxAge time.Duration) []Standing {
	out := make([]Standing, len(c.Agents))
	for i, a := range c.Agents {
		s := Standing{ID: a.ID, Remaining: 101}
		invalid := false
		for _, u := range c.Usage {
			if u.Agent != a.ID {
				continue
			}
			if u.ReadAt.After(now) || now.After(u.ReadAt.Add(maxAge)) || !now.Before(u.ResetsAt) || u.UsedPercent < 0 || u.UsedPercent > 100 {
				invalid = true
				continue
			}
			if u.UsedPercent == 100 && (s.Remaining != 0 || u.ResetsAt.After(s.ResetsAt)) {
				s.ResetsAt = u.ResetsAt
			}
			s.Remaining = min(s.Remaining, 100-u.UsedPercent)
		}
		switch {
		case s.Remaining == 0:
			s.Level, s.Reason = "exhausted", "利用枠を使い切りました"
		case invalid || s.Remaining > 100:
			s.Level, s.Remaining, s.Reason = "unknown", -1, "有効な記録が揃わず枠が不明です"
		case s.Remaining <= 10:
			s.Level, s.Reason = "critical", "残りが10%以下です"
		case s.Remaining <= 30:
			s.Level, s.Reason = "saving", "残りが30%以下です"
		default:
			s.Level, s.Reason = "ample", "残りが30%を超えています"
		}
		out[i] = s
	}
	return out
}

func Choose(c Config, task Task, now time.Time, maxAge time.Duration) Choice {
	wait := Choice{Decision: "wait"}
	standings := Assess(c, now, maxAge)
	var candidates []int
	retrySet := false
	for i, a := range c.Agents {
		s := standings[i]
		switch {
		case a.State != "ready":
			wait.Reasons = append(wait.Reasons, a.ID+" は状態が "+a.State+" のため対象外です")
		case s.Level == "exhausted":
			if !retrySet || s.ResetsAt.Before(wait.RetryAt) {
				wait.RetryAt = s.ResetsAt
				retrySet = true
			}
			wait.Reasons = append(wait.Reasons, a.ID+" は利用枠を使い切りました")
		case s.Level == "critical" && !task.Essential:
			wait.Reasons = append(wait.Reasons, a.ID+" は必須作業に限ります")
		default:
			candidates = append(candidates, i)
		}
	}
	if task.Reviewers < 1 || task.Reviewers > 3 {
		wait.Reasons = append(wait.Reasons, "レビュー担当は1〜3人必要です")
		return wait
	}
	// Remaining also orders the levels, with unknown last.
	slices.SortStableFunc(candidates, func(i, j int) int {
		x, y := standings[i], standings[j]
		if x.Remaining != y.Remaining {
			return y.Remaining - x.Remaining
		}
		if (x.ID == task.Previous) == (y.ID == task.Previous) {
			return 0
		}
		if x.ID == task.Previous {
			return 1
		}
		return -1
	})
	// The first implementer who leaves enough reviewers wins, so one who is also
	// needed for the review does not block a pair that would work.
	id, able := "", false
	var reviewers []string
	for _, i := range candidates {
		a := c.Agents[i]
		if task.Implementer != "" && a.ID != task.Implementer || !slices.Contains(a.Roles, "implement") {
			continue
		}
		able = true
		if reviewers = reviewersFor(c, candidates, i, task.Reviewers); reviewers != nil {
			id = a.ID
			break
		}
	}
	if id == "" {
		reason := "レビュー担当が不足しています"
		if !able {
			reason = "実装できる担当者がいません"
			if task.Implementer != "" {
				reason = "指定された " + task.Implementer + " は実装候補に含まれません"
			}
		}
		wait.Reasons = append(wait.Reasons, reason)
		return wait
	}
	run := Choice{Decision: "run", Implementer: id, Reviewers: reviewers, Reasons: wait.Reasons}
	for _, s := range standings {
		if s.Level == "unknown" && (s.ID == id || slices.Contains(reviewers, s.ID)) {
			run.Reasons = append(run.Reasons, s.ID+" は枠が不明です")
		}
	}
	return run
}

// reviewersFor takes the first n candidates that may review besides the implementer.
func reviewersFor(c Config, candidates []int, implementer, n int) []string {
	var ids []string
	for _, i := range candidates {
		if i != implementer && slices.Contains(c.Agents[i].Roles, "review") {
			if ids = append(ids, c.Agents[i].ID); len(ids) == n {
				return ids
			}
		}
	}
	return nil
}
