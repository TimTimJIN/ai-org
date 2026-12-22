package main

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
)

func auditCommand(args []string, out io.Writer) error {
	cmd := args[0]
	f := flag.NewFlagSet(cmd, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	id := f.String("case", "", "")
	var agent, claim, reason, review, note, path, request string
	var confirmed bool
	if cmd == "recover" || cmd == "review-note" {
		f.StringVar(&agent, "agent", "", "")
	}
	if cmd == "snapshot" || cmd == "confirm-direction" {
		f.StringVar(&path, "token-file", os.Getenv("AI_ORG_TOKEN_FILE"), "")
	}
	switch cmd {
	case "recover":
		f.StringVar(&claim, "claim", "", "")
		f.StringVar(&reason, "reason", "", "")
		f.BoolVar(&confirmed, "confirmed-stopped", false, "")
	case "review-note":
		f.StringVar(&review, "review", "", "")
		f.StringVar(&note, "note", "", "")
	case "confirm-direction":
		f.StringVar(&request, "request", "", "")
	}
	if f.Parse(args[1:]) != nil || *id == "" || (cmd == "snapshot") != (f.NArg() > 0) {
		return errors.New("引数を確認してください。")
	}
	root, e := dataRoot()
	if e != nil {
		return e
	}
	s, e := casestore.Open(root, *id)
	if e != nil {
		return e
	}
	defer s.Close()
	m := editing.New(s)
	var result string
	switch cmd {
	case "snapshot":
		result, e = m.Review(readToken(path), f.Args())
	case "review-note":
		entry, n, err := m.ReviewNote(review, agent, note)
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(map[string]any{"entry": entry, "changed": n})
	case "recover":
		if !confirmed {
			return errors.New("前の担当の停止確認が必要です。")
		}
		result, e = m.Recover(claim, agent, reason)
	case "work-state", "confirm-direction":
		var b []byte
		if cmd == "work-state" {
			b, e = m.View()
		} else {
			b, e = m.ConfirmDirection(readToken(path), request)
		}
		result = string(b)
	case "history":
		h, err := m.History()
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(h)
	}
	if e != nil {
		return e
	}
	_, e = fmt.Fprintln(out, result)
	return e
}
