package mcp

import (
	"ai-org/native/internal/catalog"
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// pcPlan is a parsed request, never approval to operate a desktop.
type pcPlan struct {
	Instruction string
	Files       []string
	Rows        [][]string
	URL         string
}

func trimPC(s string) string {
	return strings.TrimFunc(s, func(r rune) bool { return unicode.IsSpace(r) || r >= 28 && r <= 31 })
}

func parsePC(op, task string) (pcPlan, error) {
	text := trimPC(task)
	if text == "" || utf8.RuneCountInString(text) > 12000 || !utf8.ValidString(task) || strings.ContainsRune(task, 0) {
		return pcPlan{}, ErrOperation
	}
	switch op {
	case "excel", "powerpoint":
		return pcTable(task, op == "powerpoint")
	case "browser":
		sites := map[string]string{"python": "https://docs.python.org/3/", "example": "https://example.com/", "microsoft": "https://learn.microsoft.com/ja-jp/"}
		if url := sites[task]; url != "" {
			return pcPlan{URL: url}, nil
		}
	case "codex", "claude_code":
		return pcInstruction(task)
	case "claude_app", "gemini_app", "research":
		p, e := pcInstruction(task)
		if e == nil {
			return researchPlan(p)
		}
	}
	return pcPlan{}, ErrOperation
}

func researchPlan(p pcPlan) (pcPlan, error) {
	if p.Instruction == "connection_check" && len(p.Files) == 0 {
		return pcPlan{Instruction: "接続確認として「接続成功」とだけ本文に書く。"}, nil
	}
	prompts := map[string]string{"summary": "資料の要点をまとめる。", "review": "資料をレビューする。", "brief": "本人がPCで事前に用意した依頼書に沿って原稿を作成する。"}
	p.Instruction = prompts[p.Instruction]
	if p.Instruction == "" || len(p.Files) == 0 {
		return pcPlan{}, ErrOperation
	}
	return p, nil
}

var pcName = regexp.MustCompile(`^[\pL\pN_ -][\pL\pN_ .-]{0,95}\.(txt|md|csv|py|js|ts|json)$`)
var pcDevice = regexp.MustCompile(`(?i)^(CON|PRN|AUX|NUL|(?:COM|LPT)[0-9¹²³])$`)

func validPCName(name string) bool {
	base, _, _ := strings.Cut(name, ".")
	return pcName.MatchString(name) && !strings.Contains(name, "..") && !pcDevice.MatchString(strings.TrimRightFunc(base, unicode.IsSpace)) && filepath.IsLocal(name)
}

func pcInstruction(task string) (pcPlan, error) {
	if !strings.HasPrefix(trimPC(task), "{") {
		return pcPlan{Instruction: task}, nil
	}
	raw := []byte(task)
	if !json.Valid(raw) || !catalog.ValidJSONEscapes(raw) {
		return pcPlan{}, ErrOperation
	}
	f := object(raw, "instruction", "files")
	p := pcPlan{Instruction: f.str("instruction")}
	if trimPC(p.Instruction) == "" || strings.ContainsRune(p.Instruction, 0) {
		return pcPlan{}, ErrOperation
	}
	if b := f["files"]; b != nil {
		if json.Unmarshal(b, &p.Files) != nil || p.Files == nil || len(p.Files) > 5 {
			return pcPlan{}, ErrOperation
		}
		for _, name := range p.Files {
			if !validPCName(name) {
				return pcPlan{}, ErrOperation
			}
		}
	}
	return p, nil
}

var badCell = regexp.MustCompile(`[\x00-\x08\x0b-\x1f]`)

func pcTable(task string, slides bool) (pcPlan, error) {
	var rows [][]*string
	raw := []byte(task)
	if !catalog.ValidJSONEscapes(raw) || json.Unmarshal(raw, &rows) != nil || len(rows) == 0 || len(rows) > 250 || slides && len(rows) > 20 {
		return pcPlan{}, ErrOperation
	}
	p := pcPlan{}
	for _, row := range rows {
		if len(row) == 0 || len(row) > 25 || slides && len(row) != 2 {
			return pcPlan{}, ErrOperation
		}
		var cells []string
		for i, cell := range row {
			if !validPCell(cell, i, slides) {
				return pcPlan{}, ErrOperation
			}
			cells = append(cells, *cell)
		}
		p.Rows = append(p.Rows, cells)
	}
	return p, nil
}

func validPCell(s *string, i int, slides bool) bool {
	limit := 1000
	if slides {
		limit = 330
		if i == 0 {
			limit = 55
		}
	}
	return s != nil && !badCell.MatchString(*s) && utf8.RuneCountInString(*s) <= limit
}
