package main

import (
	"ai-org/native/internal/batch"
	"ai-org/native/internal/catalog"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
)

var errBatchNotReady = errors.New("分割の結果に、確かめることが残っています。")

// batchCommand shows how one request was split into cases, next to the words each part
// rests on. With --queue it leaves drafts, and only when nothing is left to confirm.
func batchCommand(args []string, out io.Writer) error {
	f := flag.NewFlagSet("batch", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	request := f.String("request", "", "")
	record := f.String("record", "", "")
	answers := f.String("answers", "", "")
	queue := f.Bool("queue", false, "")
	if f.Parse(args[1:]) != nil || f.NArg() != 0 || *request == "" || *record == "" {
		return errArguments
	}
	text, err := requestText(*request, *answers)
	if err != nil {
		return err
	}
	raw, err := readSmall(*record)
	if err != nil {
		return err
	}
	parsed, err := batch.Parse(raw)
	if err != nil {
		return err
	}
	cases, err := dataRoot()
	if err != nil {
		return err
	}
	c := catalog.Catalog{Cases: cases}
	r := batch.Check(text, parsed)
	byKey := map[string]batch.Item{}
	var b strings.Builder
	var drafts [][]byte
	names := map[string]string{"create": "新規", "update": "更新", "stop": "停止"}
	for i, x := range parsed.Items {
		byKey[x.Key] = x
		result, target := r.Items[i], ""
		if x.ExistingCase != "" {
			if task, err := c.Read(x.ExistingCase); err != nil {
				result.Reasons = append(result.Reasons, "対象の案件を読み取れません")
			} else {
				target = fmt.Sprintf("　対象：%s（%s）\n", x.ExistingCase, cell(fmt.Sprint(task["title"])))
			}
		}
		if x.Action == "create" {
			draft, err := json.Marshal(map[string]string{"title": x.Title, "objective": x.Objective, "acceptance": x.Acceptance})
			if err != nil {
				return err
			}
			if _, err := catalog.ParseDraft(draft); err != nil {
				result.Reasons = append(result.Reasons, "下書きの形に合いません（題名100字・依頼内容12000字まで、どちらも必須）")
			}
		}
		state := "確認事項なし"
		if len(result.Reasons) > 0 {
			state, r.Ready = "要確認", false
		}
		fmt.Fprintf(&b, "■ %s［%s・%s］%s\n%s　依頼文：「%s」\n", x.Key, names[x.Action], state, cell(x.Title), target, cell(x.Quote))
		for _, reason := range result.Reasons {
			b.WriteString("　・" + cell(reason) + "\n")
		}
	}
	if len(r.Uncovered) > 0 {
		fmt.Fprintf(&b, "■ 依頼文のうち、どの件にも入っていない部分がある文（%d件）\n", len(r.Uncovered))
		for _, s := range r.Uncovered {
			b.WriteString("　・" + cell(s) + "\n")
		}
	}
	b.WriteString("順番：" + strings.Join(r.Order, " → ") + "\n引用・重複・依存だけを調べた結果です。1つの引用に別の依頼が含まれないか、操作と完成条件が引用に合うかは、担当が確かめてください。\n")
	if _, err := io.WriteString(out, b.String()); err != nil {
		return err
	}
	if !r.Ready {
		return errBatchNotReady
	}
	if !*queue {
		return nil
	}
	for _, key := range r.Order {
		x := byKey[key]
		if x.Action != "create" {
			continue
		}
		objective := x.Objective
		for _, need := range x.DependsOn {
			d := byKey[need]
			objective += "\n先に済ませる件：" + strings.TrimSpace(d.Title+" "+d.ExistingCase)
		}
		draft, err := json.Marshal(map[string]string{"title": x.Title, "objective": objective, "acceptance": x.Acceptance})
		if err != nil {
			return err
		}
		if _, err := catalog.ParseDraft(draft); err != nil {
			return fmt.Errorf("%s：先に済ませる件を書き添えると長すぎます: %w", key, err)
		}
		drafts = append(drafts, draft)
	}
	for _, draft := range drafts {
		id, err := c.Queue(draft)
		if err != nil {
			return fmt.Errorf("受信箱に入れる途中で止まりました。表示済みの下書きは残っています: %w", err)
		}
		if _, err := fmt.Fprintln(out, "下書き："+id); err != nil {
			return err
		}
	}
	return nil
}
