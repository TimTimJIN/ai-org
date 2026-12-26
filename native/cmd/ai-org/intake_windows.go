package main

import (
	"ai-org/native/internal/intake"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"
)

var errNotReady = errors.New("依頼の整理に、確かめることが残っています。")

// intakeCommand checks how an agent has sorted a request into what the owner said, what
// is assumed and what is open. It reads two files, changes nothing and calls no model.
func intakeCommand(args []string, out io.Writer) error {
	f := flag.NewFlagSet("intake", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	request := f.String("request", "", "")
	record := f.String("record", "", "")
	answers := f.String("answers", "", "")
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
	parsed, err := intake.Parse(raw)
	if err != nil {
		return err
	}
	r := intake.Check(text, parsed)
	var b strings.Builder
	part := func(title string, lines []string) {
		if len(lines) > 0 {
			fmt.Fprintf(&b, "\n■ %s（%d件）\n", title, len(lines))
		}
		for _, line := range lines {
			b.WriteString("・" + line + "\n")
		}
	}
	impact := map[string]string{"high": "大", "medium": "中", "low": "小"}
	open := func(list []intake.Open) (lines []string) {
		for _, o := range list {
			line := "［影響" + impact[o.Impact] + "］" + cell(o.Question)
			if strings.TrimSpace(o.Default) != "" {
				line += "（既定の案：" + cell(o.Default) + "）"
			}
			lines = append(lines, line)
		}
		return lines
	}
	cells := func(list []string) (lines []string) {
		for _, s := range list {
			lines = append(lines, cell(s))
		}
		return lines
	}
	if r.Ready {
		b.WriteString("依頼の整理：確認待ちなし\n")
	} else {
		b.WriteString("依頼の整理：確認が必要\n")
	}
	part("利用者に確かめること", open(r.Ask))
	if len(r.Ask) > 0 {
		b.WriteString("利用者の回答は、質問と組にして別のファイルに書き、明示条件として引用し、--answers で渡してもう一度調べる。依頼文は書き換えない。\n")
	}
	part("整理の誤り", cells(r.Problems))
	part("依頼文のうち、整理に出てこない文", cells(r.Uncovered))
	part("確かめずに進めること", open(r.Proceed))
	b.WriteString("\n引用と区分だけを調べた結果です。整理の意味が依頼と合うか、影響の大小が妥当か、回答が利用者本人のものかは、担当が確かめてください。\n")
	if _, err = io.WriteString(out, b.String()); err == nil && !r.Ready {
		return errNotReady
	}
	return err
}

// requestText joins the request and the owner's answers, each from its own file.
func requestText(paths ...string) (text string, err error) {
	for _, path := range paths {
		if path == "" {
			continue
		}
		b, err := readSmall(path)
		if err != nil {
			return "", err
		}
		if !utf8.Valid(b) || strings.TrimSpace(string(b)) == "" {
			return "", errors.New("依頼文か回答が空、または UTF-8 ではありません。")
		}
		text += strings.TrimPrefix(string(b), "\ufeff") + "\n"
	}
	return text, nil
}

func readSmall(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	const limit = 256 << 10
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err == nil && len(b) > limit {
		err = errors.New("ファイルが 256KB を超えています。")
	}
	return b, err
}
