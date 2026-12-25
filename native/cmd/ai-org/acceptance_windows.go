package main

import (
	"ai-org/native/internal/catalog"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
)

var errNotAccepted = errors.New("完成条件のすべてを確認できてはいません。")

// acceptanceCommand shows which conditions of a case have evidence. It changes nothing.
// It fails unless all of them have, so that a caller cannot take the output for a pass.
func acceptanceCommand(args []string, out io.Writer) error {
	f := flag.NewFlagSet("acceptance", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	id := f.String("case", "", "")
	asJSON := f.Bool("json", false, "")
	template := f.Bool("template", false, "")
	if f.Parse(args[1:]) != nil || f.NArg() != 0 || *id == "" || *template && *asJSON {
		return errArguments
	}
	cases, err := dataRoot()
	if err != nil {
		return err
	}
	c := catalog.Catalog{Cases: cases}
	if *template {
		text, err := c.Criteria(*id)
		if err != nil {
			return err
		}
		e := json.NewEncoder(out)
		e.SetEscapeHTML(false) // The text must match TASK.json as it is written there.
		e.SetIndent("", " ")
		return e.Encode(catalog.AcceptanceTemplate(text))
	}
	a, err := c.Acceptance(*id)
	if err != nil {
		return err
	}
	a.Title = cell(a.Title)
	for i := range a.Notes {
		a.Notes[i] = cell(a.Notes[i])
	}
	count := map[string]int{}
	for i := range a.Conditions {
		v := &a.Conditions[i]
		count[v.Verdict]++
		v.Condition, v.Subject = cell(v.Condition), cell(v.Subject)
		for _, list := range [][]string{v.Reasons, v.Files} {
			for j := range list {
				list[j] = cell(list[j])
			}
		}
	}
	if *asJSON {
		err = json.NewEncoder(out).Encode(a)
	} else {
		var b strings.Builder
		fmt.Fprintf(&b, "完成条件の判定：%s（全%d件：達成%d・未達%d・未確認%d）\n%s\n%s\n条件の版：%s\n", a.Verdict, len(a.Conditions),
			count[catalog.Met], count[catalog.Unmet], count[catalog.Unverified], a.Title, a.Case, a.Criteria[:12])
		for _, v := range a.Conditions {
			fmt.Fprintf(&b, "\n［%s］%s\n", v.Verdict, v.Condition)
			for _, r := range v.Reasons {
				fmt.Fprintf(&b, "  理由：%s\n", r)
			}
			if v.Subject != "" {
				fmt.Fprintf(&b, "  確認した版：%s\n", v.Subject)
			}
			for _, r := range v.Files {
				fmt.Fprintf(&b, "  根拠：%s\n", r)
			}
		}
		for _, n := range a.Notes {
			fmt.Fprintf(&b, "\n注意：%s\n", n)
		}
		b.WriteString("\n記録と根拠のファイルの対応だけを調べた結果です。根拠の中身の正しさ、確認した担当の実在、確認した版の後に成果物が変わっていないかは確かめていません。レビューと受入の承認は別に必要です。\n")
		_, err = io.WriteString(out, b.String())
	}
	if err == nil && a.Verdict != catalog.Met {
		return errNotAccepted
	}
	return err
}
