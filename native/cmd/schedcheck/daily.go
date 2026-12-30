package main

import (
	"ai-org/native/extensions/schedcheck"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type journal struct {
	Log     *prefixMark `json:"log,omitempty"`
	Ledger  *prefixMark `json:"ledger,omitempty"`
	Dated   int         `json:"dated_bad_log,omitempty"`
	Unknown int         `json:"undated_log,omitempty"`

	Source string                 `json:"source"`
	Cache  map[string]observation `json:"cache"`
	Days   []digest               `json:"days"`
}
type digest struct {
	Date         string     `json:"date"`
	Rows         []dailyRow `json:"rows"`
	LegacyBadLog int        `json:"unreadable_log_all_dates"` // Keep old journal checksums readable.
	BadLog       int        `json:"unreadable_log,omitempty"`
	Changed      bool       `json:"changed"`
	Markdown     string     `json:"markdown"`
	Revision     string     `json:"revision"`
	Posted       string     `json:"posted_revision,omitempty"`
	Corrected    bool       `json:"corrected_after_post"`
}

func fingerprint(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func dailyCommand(args []string, out io.Writer, now time.Time) error {
	cmd := args[0]
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dir := fs.String("out", "", "dedicated local directory")
	var o options
	o.now = now
	var period bool
	var config, start, day, revision string
	if cmd == "daily" {
		fs.BoolVar(&period, "new-period", false, "freeze all previous days")
		fs.StringVar(&config, "config", "", "turn settings")
		fs.StringVar(&start, "from", "", "first day")
		fs.StringVar(&o.claude, "claude", "", "Claude projects")
		fs.StringVar(&o.codex, "codex", "", "Codex home")
		fs.StringVar(&o.codexTask, "codex-task", "", "automation")
	} else if cmd != "pending" && cmd != "corrections" {
		fs.StringVar(&day, "date", "", "date")
		if cmd == "posted" || cmd == "corrected" {
			fs.StringVar(&revision, "revision", "", "pending revision")
		}
	}
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *dir == "" || fs.NArg() != 0 {
		return errors.New("specify -out and named arguments")
	}
	if cmd == "daily" {
		if err := os.MkdirAll(*dir, 0700); err != nil {
			return err
		}
	}
	lock, err := lockDaily(filepath.Join(*dir, "daily.lock"))
	if err != nil {
		return err
	}
	defer lock.Close()
	path := filepath.Join(*dir, "daily.json")
	var j journal
	raw, err := os.ReadFile(path)
	if err == nil {
		var envelope struct {
			Journal  journal `json:"journal"`
			Checksum string  `json:"checksum"`
		}
		if json.Unmarshal(raw, &envelope) != nil || envelope.Checksum != fingerprint(envelope.Journal) {
			return errors.New("invalid daily journal")
		}
		j = envelope.Journal
	} else if cmd != "daily" || !os.IsNotExist(err) {
		return err
	}
	if cmd == "daily" {
		if len(j.Days) > 0 && j.Days[len(j.Days)-1].Date >= date(now) {
			return errors.New("clock moved backwards")
		}
		from, e := time.ParseInLocation(time.DateOnly, start, time.Local)
		if e != nil || from.Year() < 1970 || from.After(now) || o.claude == "" && o.codex == "" || (o.codex == "") != (o.codexTask == "") || o.codex != "" && !uuid.MatchString(o.codexTask) {
			return errors.New("invalid daily range or sources")
		}
		c, e := schedcheck.ReadConfig(config)
		if e != nil {
			return e
		}
		for _, root := range []*string{&o.claude, &o.codex} {
			if *root != "" {
				*root, e = filepath.Abs(*root)
				if e != nil {
					return e
				}
			}
		}
		source := fingerprint([]any{"v2", start, c.Folder(), tasks(c), o.claude, o.codex, o.codexTask})
		if period {
			if len(j.Days) > 0 && j.Days[len(j.Days)-1].Date != date(from.AddDate(0, 0, -1)) {
				return errors.New("new period must start immediately after the last saved day")
			}
			j = journal{Days: j.Days}
		} else if j.Source != "" && j.Source != source {
			return errors.New("settings changed: use -new-period with -from immediately after the last saved day")
		}
		j.Source = source
		count, e := j.refresh(c, o, from)
		if e != nil {
			return e
		}
		if e = saveJournal(path, j, os.Rename); e != nil {
			return e
		}
		_, e = fmt.Fprintf(out, "集計 %d日、再読込 %dファイル、ログ不正行 日付あり %d・日付不明 %d\n", len(j.Days), count, j.Dated, j.Unknown)
		return e
	}
	for i := range j.Days {
		d := &j.Days[i]
		if cmd == "pending" || cmd == "corrections" {
			if (cmd == "pending" && d.Changed && d.Posted == "") || (cmd == "corrections" && d.Corrected) {
				if _, err = fmt.Fprintf(out, "%s %s\n%s\n", d.Date, d.Revision, d.Markdown); err != nil {
					return err
				}
			}
			continue
		}
		if d.Date != day {
			continue
		}
		if cmd == "markdown" {
			_, err = fmt.Fprintln(out, d.Markdown)
			return err
		}
		if revision != d.Revision || !(cmd == "posted" && d.Changed && d.Posted == "" || cmd == "corrected" && d.Corrected) {
			return errors.New("not pending or stale revision")
		}
		d.Corrected = false
		d.Posted = revision
		return saveJournal(path, j, os.Rename)
	}
	if cmd == "pending" || cmd == "corrections" {
		return nil
	}
	return errors.New("date not found")
}

// All days, the cache and receipts share one commit point.
func saveJournal(path string, j journal, replace func(string, string) error) error {
	f, e := os.CreateTemp(filepath.Dir(path), ".daily-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	e = json.NewEncoder(f).Encode(map[string]any{"journal": j, "checksum": fingerprint(j)})
	if e == nil {
		e = f.Sync()
	}
	if e = errors.Join(e, f.Close()); e != nil {
		return e
	}
	return replace(f.Name(), path)
}

func date(t time.Time) string { return t.In(time.Local).Format(time.DateOnly) }

func (j *journal) refresh(c schedcheck.Config, o options, from time.Time) (int, error) {
	logPath := filepath.Join(c.Folder(), "runlog.jsonl")
	var log []schedcheck.Logged
	bad := map[string]int{}
	if o.claude != "" {
		raw, e := readHistory(logPath, &j.Log)
		if e != nil {
			return 0, e
		}
		log, bad, j.Unknown = dailyLog(raw)
		j.Dated = 0
		for _, n := range bad {
			j.Dated += n
		}
	}
	names := tasks(c)
	if o.claude == "" {
		names = names[len(names)-1:]
	} else if o.codex == "" {
		names = names[:len(names)-1]
	}
	cache, runs, lost, n, e := j.gather(o, names, from.AddDate(0, 0, -1), c)
	if e != nil {
		return 0, e
	}
	rows := summaries(names, runs, log, lost, bad)
	saved := map[string]digest{}
	for _, d := range j.Days {
		saved[d.Date] = d
	}
	j.Cache = cache
	previous := j.Days
	j.Days = nil
	cutoff := date(o.now.AddDate(0, 0, -7))

	for _, d := range previous {
		if d.Date < date(from) {
			j.Days = append(j.Days, d)
		}
	}
	for at := from; date(at) < date(o.now); at = at.AddDate(0, 0, 1) {
		old, exists := saved[date(at)]
		if exists && old.Date < cutoff {
			j.Days = append(j.Days, old)
			continue
		}
		d := digest{Date: date(at), BadLog: bad[date(at)]}
		var lines []string
		for i, name := range names {
			key := dayKey{date(at), name}
			row := rows[key]
			if row == nil {
				row = emptyRow(key, i)
			}
			// Anchor the comparison to the actual published series at the freeze boundary.
			if at.After(from) && row.WaitLeast != nil {
				prev := j.Days[len(j.Days)-1].Rows[i]
				row.Changed = row.Work > 0 || prev.WaitLeast != nil && math.Abs(*prev.WaitLeast-*row.WaitLeast) >= 0.05
			}
			d.Rows = append(d.Rows, *row)
			d.Changed = d.Changed || row.Changed
			lines = append(lines, row.line())
		}
		label := "変化なし"
		if d.Changed {
			label = "変化あり"
		}
		header := fmt.Sprintf("### %s %s（当日のログ読取不能 %d）", d.Date, label, d.BadLog)
		if len(lines) > 9 {
			lines = append(lines[:8], strings.Join(lines[8:], " ／ "))
		}
		d.Markdown = header + "\n" + strings.Join(lines, "\n")
		d.Revision = fingerprint(d)
		d.Posted = old.Posted
		d.Corrected = d.Posted != "" && d.Posted != d.Revision
		j.Days = append(j.Days, d)
	}
	return n, nil
}
