package catalog

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// BoardRow is for display only. Never use the label to authorize an operation.
type BoardRow struct{ Parent, Key, Title, Label string }

var boardNumber = regexp.MustCompile(`(?:^|[^\pL\pN_])P([0-9]{1,4})-([0-9]{1,6})(?:$|[^\pL\pN_])`)
var boardParent = regexp.MustCompile(`^親案件[ ：:]+(case-[a-f0-9]{32})(?:$|[^a-f0-9])`)
var boardDone = regexp.MustCompile(`^完了(?:[（(][^()（）]*[）)])?$`)
var boardAccepted = regexp.MustCompile(`^(?:(?:検証範囲内で)?完了[（(]受入済み[）)]?|受入済み(?:[（(][^()（）]*[）)])?(?: \[Notion\]\(.*)?)$`)
var boardCancelled = regexp.MustCompile(`^中止(?:[（(][^()（）]*[）)])?$`)
var boardMoved = regexp.MustCompile(`^Phase 5 再評価待ち(?:[（(][^()（）]*[）)])?$`)
var acceptancePending = regexp.MustCompile(`^(?:P[0-9]+-[0-9]+ )?隔離検証済み・本番受入未完了$`)
var boardState = regexp.MustCompile(`^状態[:：](.*)$`)

func progress(text string) string {
	for i, line := range strings.SplitN(strings.TrimPrefix(text, "\ufeff"), "\n", 11) {
		if i == 10 || strings.HasPrefix(strings.TrimSpace(line), "## ") {
			break
		}
		m := boardState.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		v := strings.TrimSpace(m[1])
		first, _, _ := strings.Cut(v, "。")
		switch {
		case acceptancePending.MatchString(first):
			return "本番受入待ち"
		case boardDone.MatchString(first), boardAccepted.MatchString(first):
			return "完了"
		case boardCancelled.MatchString(first):
			return "中止"
		case boardMoved.MatchString(first):
			return "再評価待ち"
		case v == "開発版の実装・検証完了" || v == "開発版実装・検証完了":
			return "開発完了"
		case strings.HasPrefix(v, "未着手"):
			return "開始待ち"
		case strings.HasPrefix(v, "進行中"):
			return "進行中"
		default:
			return "要確認"
		}
	}
	return "開始待ち"
}

func boardLabel(root, id string) string {
	s, err := casestore.Open(root, id)
	if err != nil {
		return "要確認"
	}
	defer s.Close()
	v, err := editing.New(s).Observe()
	switch {
	case err != nil:
		return "要確認"
	case v.Phase == "pending":
		return "停止要求中"
	case v.State == "paused":
		return "停止中"
	case v.Owner != nil && v.Needs:
		return "再開待ち"
	case v.Owner != nil:
		return "作業中"
	}
	raw, err := s.SourceText("STATUS.md")
	if err != nil || !utf8.Valid(raw) {
		return "要確認"
	}
	return progress(string(raw))
}

type boardItem struct {
	BoardRow
	project                 string
	priority, phase, number int
}

func makeItem(r Record, label string) boardItem {
	field := func(k string) string { v, _ := r[k].(string); return v }
	b := boardItem{BoardRow: BoardRow{field("parent_case"), field("id"), field("title"), label}, project: field("project_id"), priority: 1, phase: 99999}
	if b.Parent == "" {
		if m := boardParent.FindStringSubmatch(field("objective")); m != nil {
			b.Parent = m[1]
		}
	}
	if b.project == "" {
		b.project = "未分類"
		if p, _, ok := strings.Cut(b.Title, "："); ok && p != "" {
			b.project = p
		}
	}
	switch strings.ToLower(field("priority")) {
	case "高", "high":
		b.priority = 0
	case "低", "low":
		b.priority = 2
	}
	if m := boardNumber.FindStringSubmatch(b.Title); m != nil {
		b.phase, _ = strconv.Atoi(m[1])
		b.number, _ = strconv.Atoi(m[2])
	}
	return b
}

func orderItems(items []boardItem) {
	done := func(s string) bool { return s == "完了" || s == "開発完了" }
	active := func(s string) bool { return s == "作業中" || s == "進行中" }
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if done(a.Label) != done(b.Label) {
			return !done(a.Label)
		}
		if a.priority != b.priority {
			return a.priority < b.priority
		}
		if active(a.Label) != active(b.Label) {
			return active(a.Label)
		}
		if a.phase != b.phase {
			return a.phase < b.phase
		}
		return a.number < b.number
	})
}

// Memoize whole paths. A cycle and any path entering it become standalone.
func roots(items []boardItem) map[string]string {
	links := map[string]string{}
	for _, b := range items {
		links[b.Key] = b.Parent
	}
	result := map[string]string{}
	for _, b := range items {
		id := b.Key
		seen := map[string]bool{}
		for {
			if resolved, ok := result[id]; ok {
				id = resolved
				break
			}
			if seen[id] {
				id = ""
				break
			}
			seen[id] = true
			next := links[id]
			if _, ok := links[next]; !ok {
				break
			}
			id = next
		}
		for key := range seen {
			result[key] = id
		}
	}
	return result
}

func rows(items []boardItem) []BoardRow {
	index := roots(items)
	groups, children := map[string][]boardItem{}, map[string][]boardItem{}
	var names []string
	for _, b := range items {
		if p := index[b.Key]; p != "" && p != b.Key {
			children[p] = append(children[p], b)
			continue
		}
		if _, ok := groups[b.project]; !ok {
			names = append(names, b.project)
		}
		groups[b.project] = append(groups[b.project], b)
	}
	out := []BoardRow{}
	for _, name := range names {
		group := "project:" + name
		start, done := len(out), 0
		out = append(out, BoardRow{Key: group, Title: name})
		orderItems(groups[name])
		for _, c := range groups[name] {
			out = append(out, BoardRow{group, c.Key, strings.TrimPrefix(c.Title, name+"："), c.Label})
			orderItems(children[c.Key])
			for _, t := range children[c.Key] {
				prefix := [3]string{"高 ", "中 ", "低 "}[t.priority]
				out = append(out, BoardRow{c.Key, t.Key, prefix + strings.TrimPrefix(t.Title, name+" 改善 "), t.Label})
			}
		}
		for _, r := range out[start+1:] {
			if r.Label == "完了" {
				done++
			}
		}
		out[start].Label = fmt.Sprintf("%d/%d完了", done, len(out)-start-1)
	}
	return out
}

func (c Catalog) Board() ([]BoardRow, []string, error) {
	data, err := c.Search("")
	if err != nil {
		return nil, nil, err
	}
	var items []boardItem
	for _, r := range data["cases"].([]Record) {
		items = append(items, makeItem(r, boardLabel(c.Cases, r["id"].(string))))
	}
	return rows(items), data["warnings"].([]string), nil
}
