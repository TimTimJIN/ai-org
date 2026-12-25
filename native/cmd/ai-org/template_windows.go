package main

import (
	"ai-org/native/internal/casetemplate"
	"ai-org/native/internal/catalog"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

// templateCommand makes a draft from a template. Only --queue writes, and only a draft:
// the case itself still has to be confirmed.
func templateCommand(args []string, out io.Writer) error {
	if len(args) < 2 {
		return errArguments
	}
	f := flag.NewFlagSet("template", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	id := f.String("id", "", "")
	file := f.String("file", "", "")
	values := map[string]string{}
	queue := false
	if args[1] == "draft" {
		f.BoolVar(&queue, "queue", false, "")
		f.Func("value", "", func(s string) error {
			key, value, ok := strings.Cut(s, "=")
			if _, twice := values[key]; !ok || twice {
				return errArguments
			}
			values[key] = value
			return nil
		})
	}
	if f.Parse(args[2:]) != nil || f.NArg() != 0 || *id != "" && *file != "" {
		return errArguments
	}
	list := casetemplate.Builtin()
	if args[1] == "list" {
		if f.NFlag() != 0 {
			return errArguments
		}
		for _, t := range list {
			names := make([]string, len(t.Fields))
			for i, v := range t.Fields {
				names[i] = v.Key + "（" + v.Label + "）"
			}
			if _, err := fmt.Fprintf(out, "%s：%s（版%d、完成条件%d件、値：%s）\n", t.ID, t.Name, t.Revision, len(t.Acceptance), strings.Join(names, "、")); err != nil {
				return err
			}
		}
		return nil
	}
	if args[1] != "show" && args[1] != "draft" {
		return errArguments
	}
	t, err := findTemplate(list, *id, *file)
	if err != nil {
		return err
	}
	e := json.NewEncoder(out)
	e.SetEscapeHTML(false)
	if args[1] == "show" {
		e.SetIndent("", " ")
		return e.Encode(t)
	}
	d, err := casetemplate.Apply(t, values)
	if err != nil {
		return err
	}
	// The checks go with the case, so that whoever verifies it finds them.
	objective := d.Objective + fmt.Sprintf("\n\n確認の手順（テンプレート %s 版%d）", d.TemplateID, d.Revision)
	for _, c := range d.Checks {
		objective += "\n- " + c
	}
	if len(d.Checks) == 0 {
		objective += "\n- なし。着手の前に決める。"
	}
	result := map[string]any{"draft": map[string]string{"title": d.Title, "objective": objective, "acceptance": d.Acceptance}, "omitted": append([]string{}, d.Omitted...)}
	if queue {
		cases, err := dataRoot()
		if err != nil {
			return err
		}
		raw, err := json.Marshal(result["draft"])
		if err != nil {
			return err
		}
		if result["draft_id"], err = (catalog.Catalog{Cases: cases}).Queue(raw); err != nil {
			return err
		}
	}
	return e.Encode(result)
}

func findTemplate(list []casetemplate.Template, id, file string) (casetemplate.Template, error) {
	if file != "" {
		f, err := os.Open(file)
		if err != nil {
			return casetemplate.Template{}, err
		}
		defer f.Close()
		raw, err := io.ReadAll(io.LimitReader(f, 64<<10+1))
		if err != nil {
			return casetemplate.Template{}, err
		}
		return casetemplate.Parse(raw)
	}
	for _, t := range list {
		if t.ID == id {
			return t, nil
		}
	}
	return casetemplate.Template{}, fmt.Errorf("テンプレートがありません（%s）。template list で確かめてください。", id)
}
