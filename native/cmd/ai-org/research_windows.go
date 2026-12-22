package main

import (
	"ai-org/native/extensions/relay"
	"ai-org/native/internal/casestore"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"
)

func researchCommand(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("relay research", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var r relay.Research
	fs.StringVar(&r.Mode, "mode", "", "")
	id := fs.String("case", "", "")
	file := fs.String("token-file", "", "")
	task := fs.String("task", "", "")
	input := fs.String("task-file", "", "")
	provider := func(prefix string, p *relay.Provider) {
		fs.StringVar(&p.Name, prefix+"-provider", "", "")
		fs.StringVar(&p.Model, prefix+"-model", "", "")
		fs.StringVar(&p.KeyEnv, prefix+"-key-env", "", "")
	}
	provider("author", &r.Author)
	provider("reviewer", &r.Reviewer)
	r.Limits = &relay.Budget{}
	fs.IntVar(&r.Limits.MaxCalls, "api-max-calls", 8, "")
	fs.IntVar(&r.Limits.MaxInputChars, "api-max-input-chars", 50000, "")
	fs.IntVar(&r.Limits.MaxOutputTokens, "api-max-output-tokens", 4096, "")
	fs.IntVar(&r.Reviews, "max-reviews", 4, "")
	minutes := fs.Int("max-minutes", 180, "")
	if fs.Parse(args) != nil || fs.NArg() != 0 || r.Mode != "api" || *id == "" || *file == "" || (*task == "") == (*input == "") || *minutes < 1 || *minutes > 1440 {
		return errors.New("research requires explicit --mode api, case, token file, task and both providers/models")
	}
	for _, p := range []*relay.Provider{&r.Author, &r.Reviewer} {
		if p.KeyEnv == "" {
			p.KeyEnv = map[string]string{"gemini": "GEMINI_API_KEY", "anthropic": "ANTHROPIC_API_KEY"}[p.Name]
		}
	}
	root, e := dataRoot()
	if e != nil {
		return e
	}
	store, e := casestore.Open(root, *id)
	if e != nil {
		return e
	}
	defer store.Close()
	token := readToken(*file)
	if token == "" {
		return relay.ErrStopped
	}
	if *input != "" {
		f, err := os.Open(*input)
		if err != nil {
			return relay.ErrStopped
		}
		defer f.Close()
		tokenInfo, e := os.Stat(*file)
		if e != nil {
			return relay.ErrStopped
		}
		info, e := f.Stat()
		if e != nil || !info.Mode().IsRegular() || os.SameFile(info, tokenInfo) {
			return relay.ErrStopped
		}
		data, e := io.ReadAll(io.LimitReader(f, 4000001))
		if e != nil || len(data) > 4000000 {
			return relay.ErrLimit
		}
		*task = strings.TrimPrefix(string(data), "\ufeff")
	}
	if strings.Contains(*task, token) {
		return relay.ErrStopped
	}
	interrupt, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(interrupt, time.Duration(*minutes)*time.Minute)
	defer cancel()
	path, e := r.RunAPI(ctx, store, token, *task)
	if e != nil {
		return e
	}
	_, e = fmt.Fprintln(out, path)
	return e
}
