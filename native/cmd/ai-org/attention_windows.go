package main

import (
	"ai-org/native/internal/catalog"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const attentionShown = 20 // Of each kind. The rest is counted, never dropped silently.

func attentionCommand(args []string, out io.Writer) error {
	f := flag.NewFlagSet("attention", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	asJSON := f.Bool("json", false, "")
	if f.Parse(args[1:]) != nil || f.NArg() != 0 {
		return errArguments
	}
	cases, err := dataRoot()
	if err != nil {
		return err
	}
	list, err := (catalog.Catalog{Cases: cases}).Attention(time.Now())
	if err != nil {
		return err
	}
	list = append(list, stops(cases)...)
	catalog.SortAttention(list)
	for i := range list {
		list[i].Title, list[i].Detail = cell(list[i].Title), cell(list[i].Detail)
	}
	if *asJSON {
		return json.NewEncoder(out).Encode(map[string]any{"count": len(list), "items": list})
	}
	var b strings.Builder
	if len(list) == 0 {
		b.WriteString("記録に書かれた範囲では、利用者の対応が必要な事項はありません。\n")
	} else {
		fmt.Fprintf(&b, "利用者の対応が必要な事項：%d件\n", len(list))
	}
	count := map[string]int{}
	for _, a := range list {
		count[a.Kind]++
	}
	seen := map[string]int{}
	for _, a := range list {
		if seen[a.Kind]++; seen[a.Kind] == 1 {
			fmt.Fprintf(&b, "\n■ %s（%d件）\n", a.Kind, count[a.Kind])
		}
		if seen[a.Kind] <= attentionShown {
			fmt.Fprintf(&b, "・%s\n  %s\n", a.Title, a.Detail)
			if id := a.Case + a.Draft; id != "" && id != a.Title {
				fmt.Fprintf(&b, "  %s\n", id)
			}
			fmt.Fprintf(&b, "  次の操作：%s\n", a.Next)
		} else if seen[a.Kind] == attentionShown+1 {
			fmt.Fprintf(&b, "・ほか%d件（--json で全件）\n", count[a.Kind]-attentionShown)
		}
	}
	_, err = io.WriteString(out, b.String())
	return err
}

// stops adds what the automatic run and the relay wait for.
func stops(cases string) (out []catalog.Attention) {
	root := filepath.Join(filepath.Dir(cases), "autopilot")
	exists := func(path string) bool { _, err := os.Lstat(path); return !errors.Is(err, os.ErrNotExist) }
	if exists(filepath.Join(root, "STOP")) {
		out = append(out, catalog.Attention{Rank: catalog.RankStop, Kind: "全体停止", Title: "自動運転", Detail: "自動運転の全体が止まっています。", Next: "再開してよいときは、AIに再開を頼む。"})
	}
	title := func(id string) string {
		if r, err := (catalog.Catalog{Cases: cases}).Read(id); err == nil {
			return r["title"].(string)
		}
		return id
	}
	entries, err := catalog.Entries(filepath.Join(root, "holds"))
	if err != nil {
		out = append(out, catalog.Attention{Rank: catalog.RankRecord, Kind: "記録の確認", Title: "自動運転", Detail: "保留の一覧を読めません。", Next: "AIに、自動運転の記録の確認を頼む。"})
	}
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !exactCase.MatchString(id) {
			continue
		}
		why := "理由の記録を読めません。"
		var hold struct{ At, Reason string }
		if raw, err := os.ReadFile(filepath.Join(root, "holds", e.Name())); err == nil && json.Unmarshal([]byte(strings.TrimPrefix(string(raw), "\ufeff")), &hold) == nil && hold.Reason != "" {
			why = hold.Reason
			if hold.At != "" {
				why = hold.At + " " + why
			}
		}
		out = append(out, catalog.Attention{Rank: catalog.RankHold, Kind: "自動運転の保留", Case: id, Title: title(id), Detail: why, Next: "原因を確認し、解除してよいかをAIに伝える。"})
	}
	folders, _ := os.ReadDir(cases) // Attention has already read this folder.
	for _, e := range folders {
		if exactCase.MatchString(e.Name()) && exists(filepath.Join(cases, e.Name(), "relay", "STOP")) {
			out = append(out, catalog.Attention{Rank: catalog.RankPause, Kind: "中継の停止", Case: e.Name(), Title: title(e.Name()), Detail: "この案件の中継が止まっています。", Next: "再開してよいときは、AIに解除を頼む。"})
		}
	}
	return
}
