// Package intake checks how a request was sorted into what is said, assumed and open.
package intake

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Record struct {
	SchemaVersion int        `json:"schema_version"`
	Explicit      []Explicit `json:"explicit"`
	Assumed       []Assumed  `json:"assumed"`
	Open          []Open     `json:"open"`
}

type Explicit struct {
	Text  string `json:"text"`
	Quote string `json:"quote"`
}

type Assumed struct {
	Text   string `json:"text"`
	Basis  string `json:"basis"`
	Impact string `json:"impact"`
}

type Open struct {
	Question   string `json:"question"`
	Impact     string `json:"impact"`
	Default    string `json:"default"`
	Reversible bool   `json:"reversible"`
}

type Report struct {
	Problems     []string
	Ask, Proceed []Open
	Uncovered    []string
	Ready        bool
}

// Read exact keys before decoding values. A missing field differs from a zero value.
func object(d *json.Decoder, fields map[string]func() error) error {
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return fmt.Errorf("オブジェクトが必要です")
	}
	for d.More() {
		tok, err := d.Token()
		key, ok := tok.(string)
		if err != nil || !ok {
			return fmt.Errorf("項目名が不正です")
		}
		read, ok := fields[key]
		if !ok {
			return fmt.Errorf("未知または重複した項目 %q", key)
		}
		if err := read(); err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
		delete(fields, key)
	}
	if tok, err := d.Token(); err != nil || tok != json.Delim('}') {
		return fmt.Errorf("オブジェクトが閉じていません")
	}
	if len(fields) > 0 {
		return fmt.Errorf("必須項目が不足しています")
	}
	return nil
}

func scalar[T string | bool | int](d *json.Decoder, dst *T) func() error {
	return func() error {
		var v *T
		if err := d.Decode(&v); err != nil || v == nil {
			return fmt.Errorf("値の型が不正です")
		}
		*dst = *v
		return nil
	}
}

func impact(d *json.Decoder, dst *string) func() error {
	return func() error {
		if err := scalar(d, dst)(); err != nil || priority(*dst) == 0 {
			return fmt.Errorf("影響度は high・medium・low のいずれかです")
		}
		return nil
	}
}

func array[T any](d *json.Decoder, dst *[]T, fields func(*T) map[string]func() error) func() error {
	return func() error {
		if tok, err := d.Token(); err != nil || tok != json.Delim('[') {
			return fmt.Errorf("配列が必要です")
		}
		*dst = []T{}
		for d.More() {
			var v T
			if err := object(d, fields(&v)); err != nil {
				return fmt.Errorf("%d件目: %w", len(*dst)+1, err)
			}
			*dst = append(*dst, v)
		}
		if tok, err := d.Token(); err != nil || tok != json.Delim(']') {
			return fmt.Errorf("配列が閉じていません")
		}
		return nil
	}
}

func Parse(raw []byte) (Record, error) {
	if len(raw) > 256*1024 {
		return Record{}, fmt.Errorf("入力が256KBを超えています")
	}
	if !utf8.Valid(raw) {
		return Record{}, fmt.Errorf("UTF-8が不正です")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	var r Record
	err := object(d, map[string]func() error{
		"schema_version": scalar(d, &r.SchemaVersion),
		"explicit": array(d, &r.Explicit, func(v *Explicit) map[string]func() error {
			return map[string]func() error{"text": scalar(d, &v.Text), "quote": scalar(d, &v.Quote)}
		}),
		"assumed": array(d, &r.Assumed, func(v *Assumed) map[string]func() error {
			return map[string]func() error{"text": scalar(d, &v.Text), "basis": scalar(d, &v.Basis), "impact": impact(d, &v.Impact)}
		}),
		"open": array(d, &r.Open, func(v *Open) map[string]func() error {
			return map[string]func() error{"question": scalar(d, &v.Question), "impact": impact(d, &v.Impact), "default": scalar(d, &v.Default), "reversible": scalar(d, &v.Reversible)}
		}),
	})
	if err != nil {
		return Record{}, err
	}
	if r.SchemaVersion != 1 {
		return Record{}, fmt.Errorf("schema_version は1が必要です")
	}
	if _, err := d.Token(); err != io.EOF {
		return Record{}, fmt.Errorf("末尾に余分な内容があります")
	}
	return r, nil
}

func priority(s string) int {
	switch s {
	case "high":
		return 3
	case "medium":
		return 2
	case "low":
		return 1
	}
	return 0
}

func Check(request string, r Record) Report {
	var out Report
	seen := make(map[string]string)
	track := func(text, section string) {
		text = strings.TrimSpace(text)
		if prev, ok := seen[text]; !ok {
			seen[text] = section
		} else if prev != "" && prev != section {
			out.Problems = append(out.Problems, "複数の区分にある文: "+text)
			seen[text] = ""
		}
	}
	var quotes []string
	for _, v := range r.Explicit {
		track(v.Text, "explicit")
		if utf8.RuneCountInString(strings.TrimSpace(v.Quote)) < 2 {
			out.Problems = append(out.Problems, "引用が空白または2文字未満です: "+v.Text)
		} else if !strings.Contains(request, v.Quote) {
			out.Problems = append(out.Problems, "依頼文に一致する引用がありません: "+v.Text)
		} else if i := strings.Index(request, v.Quote); strings.Contains(request[i+1:], v.Quote) {
			out.Problems = append(out.Problems, "引用が依頼文に複数あります。前後を含めて1か所に決めてください: "+v.Text)
		} else {
			quotes = append(quotes, v.Quote)
		}
	}
	for _, v := range r.Assumed {
		track(v.Text, "assumed")
		if strings.TrimSpace(v.Basis) == "" {
			out.Problems = append(out.Problems, "推測の根拠がありません: "+v.Text)
		}
		// The agent itself says how much an assumption matters, so none goes unseen.
		o := Open{Question: v.Text + "（推測。根拠：" + v.Basis + "）", Impact: v.Impact}
		if v.Impact == "high" {
			out.Ask = append(out.Ask, o)
		} else {
			out.Proceed = append(out.Proceed, o)
		}
	}
	for _, v := range r.Open {
		track(v.Question, "open")
		if v.Impact == "high" || !v.Reversible || strings.TrimSpace(v.Default) == "" {
			out.Ask = append(out.Ask, v)
		} else {
			out.Proceed = append(out.Proceed, v)
		}
	}
	slices.SortStableFunc(out.Ask, func(a, b Open) int { return priority(b.Impact) - priority(a.Impact) })
	out.Uncovered = uncovered(request, quotes)
	out.Ready = len(out.Problems)+len(out.Ask)+len(out.Uncovered) == 0
	return out
}

// uncovered lists the sentences that the quotes do not cover from end to end. It goes by
// position, so a short sentence is not covered by the same words in another one.
func uncovered(request string, quotes []string) (out []string) {
	covered := make([]bool, len(request))
	for _, q := range quotes {
		if i := strings.Index(request, q); i >= 0 {
			for j := range len(q) {
				covered[i+j] = true
			}
		}
	}
	start, open := 0, false
	flush := func(end int) {
		if open {
			out = append(out, strings.TrimSpace(request[start:end]))
		}
		open = false
	}
	for i, r := range request {
		if r == '。' || r == '\n' || r == '\r' {
			flush(i)
			start = i + utf8.RuneLen(r)
		} else if !covered[i] && !unicode.IsSpace(r) {
			open = true
		}
	}
	flush(len(request))
	return out
}
