package main

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/catalog"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func casesCommand(args []string, out io.Writer) error {
	cmd := args[0]
	flags := flag.NewFlagSet(cmd, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var id, key, agent, plan, query, path, message, note, comment string
	var fixed bool
	switch cmd {
	case "queue-draft", "create":
		flags.StringVar(&path, "file", "", "")
	case "search":
		flags.StringVar(&query, "query", "", "")
	case "draft-status", "confirm-draft":
		flags.StringVar(&key, "draft", "", "")
	default:
		flags.StringVar(&id, "case", "", "")
	}
	if cmd == "confirm-draft" || cmd == "acknowledge" {
		flags.StringVar(&agent, "agent", "", "")
	}
	if cmd == "confirm-draft" || cmd == "create" {
		flags.StringVar(&plan, "plan", "codex-implements", "")
		flags.BoolVar(&fixed, "no-alternate", false, "")
	}
	if cmd == "comment" {
		flags.StringVar(&message, "message", "", "")
	}
	if cmd == "acknowledge" {
		flags.StringVar(&comment, "comment", "", "")
		flags.StringVar(&note, "note", "", "")
	}
	if flags.Parse(args[1:]) != nil || flags.NArg() != 0 {
		return errors.New("引数を確認してください。")
	}
	root, e := dataRoot()
	if e != nil {
		return e
	}
	c := catalog.Catalog{Cases: root}
	var r catalog.Record
	switch cmd {
	case "queue-draft", "create":
		input := os.Stdin
		if path != "" {
			input, e = os.Open(path)
			if e != nil {
				return e
			}
			defer input.Close()
		}
		b, err := io.ReadAll(io.LimitReader(input, casestore.MaxBytes+1))
		if err != nil {
			return err
		}
		if cmd == "queue-draft" {
			d, err := c.Queue(b)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(out, d)
			return err
		}
		r, e = c.Create(b, plan, !fixed)
	case "draft-status":
		r, e = c.DraftStatus(key)
	case "confirm-draft":
		r, e = c.Confirm(key, agent, plan, !fixed)
		if e == nil {
			r = catalog.Record{"case_id": r["id"], "title": r["title"], "status": "created", "folder": filepath.Join(root, r["id"].(string))}
		}
	case "search":
		r, e = c.Search(query)
	case "comment":
		r, e = c.Feedback(id, message)
	case "acknowledge":
		r, e = c.Acknowledge(id, comment, agent, note)
	case "details":
		r, e = c.Details(id)
	case "handoff":
		if _, e = c.Read(id); e != nil {
			return e
		}
		_, e = fmt.Fprintf(out, "このPCの案件フォルダーで作業してください：\n%s\n\nAGENTS.md、TASK.json、STATUS.md、feedback 内の全JSONを読み、最新の依頼と修正指示を確認してください。編集前に ai-org start で編集権を取得し、着手前と区切りでは status と guard で停止要求と再開方針を確認してください。レビューは snapshot のコピーを使い、成果物は outputs、進捗は STATUS.md へ。接続できない場合は実行済みとせず、その旨を伝えてください。\n", filepath.Join(root, id))
		return e
	}
	if e != nil {
		return e
	}
	return json.NewEncoder(out).Encode(r)
}
