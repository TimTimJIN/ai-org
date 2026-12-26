// Package batch checks how one request was split into several cases.
package batch

import (
	"ai-org/native/internal/intake"
	"fmt"
	"strings"
)

type Report struct {
	Items     []Result
	Order     []string
	Uncovered []string
	Ready     bool
}

type Result struct {
	Key      string
	Decision string
	Reasons  []string
}

func (r *Result) ask(reason string) {
	r.Decision = "ask"
	r.Reasons = append(r.Reasons, reason)
}

func Check(request string, b Batch) Report {
	n := len(b.Items)
	r := Report{Items: make([]Result, n), Ready: n > 0}
	byKey := map[string][]int{}
	titles, cases := map[string]int{}, map[string]int{}
	for i, x := range b.Items {
		byKey[x.Key] = append(byKey[x.Key], i)
		titles[strings.TrimSpace(x.Title)]++
		cases[x.ExistingCase]++
	}
	deps := make([][]int, n)
	blocked := make([]bool, n)
	var quotes []string
	for i, x := range b.Items {
		out := &r.Items[i]
		out.Key, out.Decision = x.Key, "ready"
		if first := strings.Index(request, x.Quote); strings.TrimSpace(x.Quote) == "" || first < 0 {
			out.ask("引用が空白か依頼文と一致しません")
		} else if strings.Contains(request[first+1:], x.Quote) {
			out.ask("引用が依頼文に複数あります。前後を含めて1か所に決めてください")
		} else if sharedQuote(b.Items, i) {
			out.ask("引用がほかの件と重なっています")
		} else {
			quotes = append(quotes, x.Quote)
		}
		title := strings.TrimSpace(x.Title)
		switch x.Action {
		case "create":
			if title == "" {
				out.ask("新規案件の題名が空白です")
			}
			if strings.TrimSpace(x.Acceptance) == "" {
				out.ask("新規案件の受け入れ条件が空白です")
			}
			if x.ExistingCase != "" {
				out.ask("新規案件に既存の案件IDがあります")
			}
		case "stop", "update":
			if x.ExistingCase == "" {
				out.ask("対象の案件IDがありません")
			}
			if x.Action == "stop" {
				out.ask("停止には利用者の確認が必要です")
			}
		default:
			out.ask("操作が不正です")
		}
		if len(byKey[x.Key]) > 1 {
			out.ask("キーが重複しています")
			blocked[i] = true
		}
		if x.ExistingCase != "" && cases[x.ExistingCase] > 1 {
			out.ask("案件IDが重複しています")
		}
		if title != "" && titles[title] > 1 {
			out.ask("題名が重複しています")
		}
		seen := map[string]bool{}
		for _, key := range x.DependsOn {
			if seen[key] {
				continue
			}
			seen[key] = true
			switch ids := byKey[key]; len(ids) {
			case 0:
				out.ask("依存先がありません（" + key + "）")
				blocked[i] = true
			case 1:
				if ids[0] == i {
					out.ask("自分自身に依存しています")
					blocked[i] = true
				} else {
					deps[i] = append(deps[i], ids[0])
				}
			default:
				out.ask("依存先のキーが重複しています（" + key + "）")
				blocked[i] = true
			}
		}
	}
	r.Order = order(b.Items, deps, blocked)
	propagate(r.Items, deps)
	for _, item := range r.Items {
		if item.Decision == "ask" {
			r.Ready = false
		}
	}
	r.Uncovered = intake.Uncovered(request, quotes)
	r.Ready = r.Ready && len(r.Uncovered) == 0
	return r
}

// Visit each reachable item once per source, even for diamonds and cycles.
func propagate(items []Result, deps [][]int) {
	reachable := make([][]int, len(items))
	for i := range items {
		seen := map[int]bool{}
		queue := append([]int(nil), deps[i]...)
		for len(queue) > 0 {
			j := queue[0]
			queue = queue[1:]
			if seen[j] {
				continue
			}
			seen[j] = true
			if j == i {
				items[i].ask("依存関係が循環しています")
				continue
			}
			reachable[i] = append(reachable[i], j)
			queue = append(queue, deps[j]...)
		}
	}
	base := make([][]string, len(items))
	for i, x := range items {
		base[i] = x.Reasons
	}
	for i, ids := range reachable {
		for _, j := range ids {
			if len(base[j]) > 0 {
				items[i].ask(fmt.Sprintf("依存先 %s の確認が必要です（%s）", items[j].Key, strings.Join(base[j], "、")))
			}
		}
	}
}

// Select the earliest eligible item after each emission.
func order(items []Item, deps [][]int, blocked []bool) []string {
	var keys []string
	done := make([]bool, len(items))
	for {
		next := -1
	candidates:
		for i := range items {
			if done[i] || blocked[i] {
				continue
			}
			for _, j := range deps[i] {
				if !done[j] {
					continue candidates
				}
			}
			next = i
			break
		}
		if next < 0 {
			return keys
		}
		done[next] = true
		keys = append(keys, items[next].Key)
	}
}

// sharedQuote reports that another item rests on the same words, whole or in part.
func sharedQuote(items []Item, i int) bool {
	for j, x := range items {
		if j != i && strings.TrimSpace(x.Quote) != "" && (strings.Contains(x.Quote, items[i].Quote) || strings.Contains(items[i].Quote, x.Quote)) {
			return true
		}
	}
	return false
}
