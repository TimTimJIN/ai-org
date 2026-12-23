package main

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/catalog"
	"ai-org/native/internal/editing"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const marker = "<!-- ai-org report: generated copy, safe to overwrite -->"

var secrets = regexp.MustCompile(`(?:sk-|ghp_|gho_|xox[bap]-|AKIA)[A-Za-z0-9_-]{8,}|[A-Za-z0-9+/=_-]{32,}`)
var exactCase = regexp.MustCompile(`^case-[a-f0-9]{32}$`)

func cell(s string) string {
	s = secrets.ReplaceAllStringFunc(s, func(word string) string {
		if exactCase.MatchString(word) {
			return word
		}
		return "［伏せ字］"
	})
	s = strings.NewReplacer("|", "／", "\n", " ", "\r", " ", "<", "&lt;", ">", "&gt;").Replace(s)
	if r := []rune(s); len(r) > 200 {
		return string(r[:200]) + "…"
	}
	return s
}

var reportField = regexp.MustCompile("^(状態|更新)[：:](.+)$")

func row(s *casestore.Store, title string, include bool) string {
	state, updated := "（載せない設定）", "—"
	if include {
		state = "（STATUS なし）"
	}
	if b, e := s.SourceText("STATUS.md"); e == nil && utf8.Valid(b) {
		seen := map[string]bool{}
		for i, line := range strings.Split(string(b), "\n") {
			if i >= 15 {
				break
			}
			match := reportField.FindStringSubmatch(strings.TrimSpace(line))
			if match == nil || seen[match[1]] {
				continue
			}
			k, v := match[1], strings.TrimSpace(match[2])
			if v == "" {
				continue
			}
			seen[k] = true
			if k == "状態" && include {
				state = v
			}
			if k == "更新" {
				updated = v
			}
		}
	}
	phase, holder, roles := "記録を読めない", "不明", "未設定"
	if v, e := editing.New(s).Observe(); e == nil {
		phase = "進行可"
		if v.State == "paused" {
			phase = "停止中"
		}
		holder = "空き"
		if v.Owner != nil {
			holder = *v.Owner
		}
		if strings.HasPrefix(v.Turn, "担当予定：") {
			roles = strings.Replace(strings.TrimPrefix(strings.SplitN(v.Turn, "。", 2)[0], "担当予定："), " → ", "／", 1)
		}
	}
	count := 0
	names, e := s.List("reviews")
	for _, n := range names {
		if strings.HasSuffix(n, ".json") {
			count++
		}
	}
	notes := fmt.Sprintf("%d 件", count)
	if e != nil {
		notes = "不明"
	}
	return fmt.Sprintf("| %s<br>\x60%s\x60 | %s | %s | %s | %s | %s | %s |\n", cell(title), s.CaseID(), cell(state), phase, cell(holder), cell(roles), cell(updated), notes)
}

func reportCommand(args []string, out io.Writer) error {
	f := flag.NewFlagSet("report", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	path := f.String("out", "", "")
	include := f.Bool("include-status", false, "")
	if f.Parse(args[1:]) != nil || f.NArg() != 0 {
		return errors.New("引数を確認してください。")
	}
	root, e := dataRoot()
	if e != nil {
		return e
	}
	all, e := (catalog.Catalog{Cases: root}).Search("")
	if e != nil {
		return e
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# 案件の一覧（%s 時点の写し）\n%s\n\n正本はデータフォルダーの案件記録。この一覧は写しで、ここを編集しても案件には反映されない。\n\n", time.Now().Format("2006-01-02 15:04"), marker)
	b.WriteString("| 案件 | 状態（STATUS） | 進行 | 編集権 | 担当予定 | STATUS の更新 | レビュー記録 |\n| --- | --- | --- | --- | --- | --- | --- |\n")
	warnings := len(all["warnings"].([]string))
	for _, task := range all["cases"].([]catalog.Record) {
		s, e := casestore.Open(root, task["id"].(string))
		if e != nil {
			warnings++
			continue
		}
		b.WriteString(row(s, task["title"].(string), *include))
		s.Close()
	}
	if warnings > 0 {
		fmt.Fprintf(&b, "\n読み取れなかった案件が %d 件あります（詳細はデータフォルダーで確認）。\n", warnings)
	}
	if *path == "" {
		_, e = io.WriteString(out, b.String())
		return e
	}
	return saveReport(filepath.Dir(root), *path, b.String())
}

func saveReport(data, path, text string) error {
	root, e := filepath.EvalSymlinks(data)
	if e != nil {
		return e
	}
	abs, e := filepath.Abs(path)
	if e != nil {
		return e
	}
	dir, e := filepath.EvalSymlinks(filepath.Dir(abs))
	if e != nil {
		return e
	}
	name := filepath.Base(abs)
	if !filepath.IsLocal(name) || strings.Contains(name, ":") {
		return errors.New("出力名が不正です。")
	}
	dest := filepath.Join(dir, name)
	if rel, err := filepath.Rel(root, dest); err == nil && filepath.IsLocal(rel) {
		return errors.New("データフォルダー内には書き込めません。")
	}
	replace := false
	if info, err := os.Lstat(dest); err == nil {
		if !info.Mode().IsRegular() {
			return errors.New("通常ファイルではありません。")
		}
		file, err := os.Open(dest)
		if err != nil {
			return err
		}
		head, err := io.ReadAll(io.LimitReader(file, 4096))
		file.Close()
		lines := strings.SplitN(string(head), "\n", 3)
		if err != nil || len(lines) < 2 || strings.TrimSpace(lines[1]) != marker {
			return errors.New("report の写し以外は上書きしません。")
		}
		replace = true
	} else if !os.IsNotExist(err) {
		return err
	}
	temp, err := os.CreateTemp(dir, ".report-")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if _, err = temp.WriteString(text); err == nil {
		err = temp.Sync()
	}
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if !replace {
		return os.Link(temp.Name(), dest)
	}
	return os.Rename(temp.Name(), dest)
}
