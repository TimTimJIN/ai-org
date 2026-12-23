package main

import (
	"ai-org/native/internal/knowledge"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

var knowledgeUsage = errors.New("knowledge [--store <絶対パス>] add|seed|export|handoff を指定してください。")

func knowledgeCommand(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("knowledge", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	root := fs.String("store", "", "")
	if fs.Parse(args) != nil || fs.NArg() < 2 {
		return knowledgeUsage
	}
	if fs.NFlag() == 0 {
		cases, e := dataRoot()
		if e != nil {
			return e
		}
		*root = filepath.Join(filepath.Dir(cases), "data", "knowledge")
	}
	if !filepath.IsAbs(*root) || filepath.Clean(*root) != *root {
		return knowledgeUsage
	}
	op, value := fs.Arg(0), fs.Arg(1)
	if op == "handoff" {
		return knowledgeHandoff(*root, fs.Args()[1:], out)
	}
	if fs.NArg() != 2 {
		return knowledgeUsage
	}
	switch op {
	case "add", "seed":
		return knowledgeWrite(*root, op, value, out)
	case "export":
		n, e := knowledge.Export(*root, value)
		if e != nil {
			return e
		}
		_, e = fmt.Fprintln(out, n)
		return e
	}
	return knowledgeUsage
}

func knowledgeHandoff(root string, args []string, out io.Writer) error {
	share := len(args) == 2
	if share && args[0] == "--for-sharing" {
		args = []string{args[1], args[0]}
	}
	if len(args) > 2 || share && args[1] != "--for-sharing" {
		return knowledgeUsage
	}
	records, e := knowledge.Records(root)
	if e != nil {
		return e
	}
	text, e := knowledge.Handoff(records, args[0], time.Now().UTC().Format("2006-01-02T15:04:05.000000+00:00"), share)
	if e != nil {
		return e
	}
	_, e = fmt.Fprintln(out, text)
	return e
}

func knowledgeWrite(root, op, input string, out io.Writer) error {
	f, e := os.Open(input)
	if e != nil {
		return e
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() {
		return knowledgeUsage
	}
	const limit = 8 << 20
	raw, e := io.ReadAll(io.LimitReader(f, limit+1))
	if e != nil {
		return e
	}
	if len(raw) > limit {
		return knowledge.ErrLimit
	}
	if op == "seed" {
		n, e := knowledge.Seed(root, raw)
		if e != nil {
			return e
		}
		_, e = fmt.Fprintln(out, "Recorded", n, "items")
		return e
	}
	r, e := knowledge.Add(root, raw)
	if e != nil {
		return e
	}
	_, e = fmt.Fprintln(out, r.ID())
	return e
}
