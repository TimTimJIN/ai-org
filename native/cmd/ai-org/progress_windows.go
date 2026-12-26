package main

import (
	"ai-org/native/extensions/progress"
	"ai-org/native/internal/allocate"
	"flag"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

var (
	caseIDs = regexp.MustCompile(`case-[a-f0-9]{32}`)
	folders = regexp.MustCompile(`(?:[A-Za-z]:[\\/]|\\\\|/(?:home|mnt|Users|c)/)[^\s、。（）「」]*`)
)

// progressClean hides secrets, case IDs and folders. The text is shown as is,
// so nothing is escaped.
func progressClean(s string) string {
	s = folders.ReplaceAllString(s, "［場所］")
	s = caseIDs.ReplaceAllString(s, "［案件］")
	return secrets.ReplaceAllString(s, "［伏せ字］")
}

func progressSource(cases string) *progress.Source {
	s := &progress.Source{Cases: cases, Clean: progressClean, Now: time.Now}
	claude := os.Getenv("CLAUDE_CONFIG_DIR")
	if home, err := os.UserHomeDir(); err == nil && !filepath.IsAbs(claude) {
		claude = filepath.Join(home, ".claude")
	}
	if filepath.IsAbs(claude) {
		s.Claude = filepath.Join(claude, "projects")
	}
	home, err := codexHome()
	if err == nil {
		s.Codex = home
	}
	s.CodexUsage = func() ([]allocate.Usage, error) {
		if err != nil {
			return nil, err
		}
		return codexUsage(home, "codex")
	}
	return s
}

func progressCommand(args []string, out io.Writer) error {
	f := flag.NewFlagSet("progress", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	all := f.Bool("all", false, "")
	if f.Parse(args[1:]) != nil || f.NArg() != 0 {
		return errArguments
	}
	cases, err := dataRoot()
	if err != nil {
		return err
	}
	r, err := progressSource(cases).Read()
	if err != nil {
		return err
	}
	_, err = io.WriteString(out, r.Text(*all))
	return err
}

// progressOverview keeps the source between calls, so only changed logs are read again.
func progressOverview(cases string) func() string {
	s := progressSource(cases)
	return func() string {
		r, err := s.Read()
		if err != nil {
			return "進捗を集計できません。案件の記録を確認してください。自動で読み直します。"
		}
		return r.Text(false)
	}
}
