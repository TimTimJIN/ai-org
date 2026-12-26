package main

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/preview"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// previewCommand lists the outputs of a case, or sums one up from its first bytes.
func previewCommand(args []string, out io.Writer) error {
	f := flag.NewFlagSet("preview", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	id := f.String("case", "", "")
	file := f.String("file", "", "")
	if f.Parse(args[1:]) != nil || f.NArg() != 0 || *id == "" {
		return errArguments
	}
	cases, err := dataRoot()
	if err != nil {
		return err
	}
	s, err := casestore.Open(cases, *id)
	if err != nil {
		return err
	}
	defer s.Close()
	var b strings.Builder
	if *file == "" {
		if err := listOutputs(filepath.Join(cases, *id), &b); err != nil {
			return err
		}
	} else {
		name, h, err := s.OpenSource("outputs/" + *file)
		if err != nil {
			return err
		}
		defer h.Close()
		info, err := h.Stat()
		if err != nil {
			return err
		}
		head, err := io.ReadAll(io.LimitReader(h, 64<<10))
		if err != nil {
			return err
		}
		p := preview.Make(name, info.Size(), head)
		fmt.Fprintf(&b, "%s（%s、%d バイト）\n", cell(name), p.Kind, info.Size())
		if p.Note != "" {
			b.WriteString("注意：" + p.Note + "\n")
		}
		for _, line := range p.Lines {
			b.WriteString("  " + line + "\n")
		}
		if p.Truncated {
			b.WriteString("（続きは省略）\n")
		}
	}
	_, err = io.WriteString(out, b.String())
	return err
}

func listOutputs(folder string, b *strings.Builder) error {
	root, err := os.OpenRoot(folder)
	if err != nil {
		return err
	}
	defer root.Close()
	n := 0
	err = fs.WalkDir(root.FS(), "outputs", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if n++; n > 200 {
			b.WriteString("（201件目からは省略）\n")
			return fs.SkipAll
		}
		info, err := d.Info()
		if err == nil {
			fmt.Fprintf(b, "%s  %d バイト\n", cell(strings.TrimPrefix(path, "outputs/")), info.Size())
		}
		return err
	})
	if err == nil && n == 0 {
		b.WriteString("成果物はありません。\n")
	}
	return err
}
