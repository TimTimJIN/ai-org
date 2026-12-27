package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"

	"ai-org/native/cmd/complexity/funcsize"
)

const (
	policyFile = "cmd/complexity/functions.json"
	// The old increases are listed once. Raising this needs a code review.
	legacyMax = 64
)

// policy is the reviewed record of accepted function sizes and increases.
type policy struct {
	Caps           []funcsize.Limit
	Exceptions     []funcsize.Exception
	Ledger, Legacy []funcsize.Entry
}

// functionReport is advisory. The caller must not read it as an approval.
type functionReport struct {
	AdvisoryOnly   bool
	BasePolicy     bool
	Functions      int
	Over20         int
	ViolationCount int
	funcsize.Report
}

func readPolicy(fsys fs.FS) (policy, error) {
	var p policy
	b, err := fs.ReadFile(fsys, policyFile)
	if err != nil {
		return p, err
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&p); err != nil {
		return p, errors.New("関数の上限の一覧を読めません")
	}
	if _, err := d.Token(); err != io.EOF {
		return p, errors.New("関数の上限の一覧の後に余分な内容があります")
	}
	return p, nil
}

// functions compares the tree in dir with the tree of the comparison commit.
func functions(dir, baseDir, today string) (functionReport, error) {
	var out functionReport
	nowFS, baseFS := os.DirFS(dir), os.DirFS(baseDir)
	now, err := funcsize.Scan(nowFS)
	if err != nil {
		return out, err
	}
	base, err := funcsize.Scan(baseFS)
	if err != nil {
		return out, err
	}
	current, err := readPolicy(nowFS)
	if err != nil {
		return out, err
	}
	// Commits before the list existed have no caps, so every cap is new.
	old, err := readPolicy(baseFS)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return out, err
	}
	out.BasePolicy = err == nil
	packages, err := packageIncreases(dir, baseDir)
	if err != nil {
		return out, err
	}
	out.Report, err = funcsize.Check(funcsize.Input{
		Now: now, Base: base, Caps: current.Caps, BaseCaps: old.Caps,
		Exceptions: current.Exceptions, BaseExceptions: old.Exceptions, Ledger: current.Ledger, Legacy: current.Legacy, BaseLegacy: old.Legacy,
		LegacyMax: legacyMax, PackageIncreases: packages, Today: today,
	})
	if err != nil {
		return out, err
	}
	out.AdvisoryOnly = true
	out.Functions, out.ViolationCount = len(now), len(out.Violations)
	for _, f := range now {
		if f.Value > funcsize.ListLimit {
			out.Over20++
		}
	}
	return out, nil
}

func packageIncreases(dir, baseDir string) ([]funcsize.Increase, error) {
	now, err := scan(dir)
	if err != nil {
		return nil, err
	}
	base, err := scan(baseDir)
	if err != nil {
		return nil, err
	}
	var out []funcsize.Increase
	for _, x := range increases(now, base) {
		out = append(out, funcsize.Increase{Package: x.Package, Metric: x.Metric, Detail: x.Dependency, Before: x.Before, After: x.After})
	}
	return out, nil
}

func functionCommand(stdout, stderr io.Writer, dir, baseDir, today string, enforce bool) int {
	report, err := functions(dir, baseDir, today)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if enforce && !report.BasePolicy {
		fmt.Fprintln(stderr, "比較元の上限一覧がありません")
		return 2
	}
	report.AdvisoryOnly = !enforce
	if err := json.NewEncoder(stdout).Encode(report); err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if enforce && report.ViolationCount != 0 {
		return 1
	}
	return 0
}
