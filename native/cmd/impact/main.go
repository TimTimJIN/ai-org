// Command impact selects tests for explicit module-relative changes.
// Unknown inputs fall back to the full suite. Release checks never call this command.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"slices"
	"sort"
	"strings"
)

type pkg struct {
	ImportPath                         string
	GoFiles, TestGoFiles, XTestGoFiles []string
	Imports, TestImports, XTestImports []string
}

const module = "ai-org/native"

func selectTests(pkgs []pkg, files []string) []string {
	all := []string{"./..."}
	if len(files) == 0 {
		return all
	}
	owners := map[string]string{}
	reverse := map[string][]string{}
	for _, p := range pkgs {
		if p.ImportPath != module && !strings.HasPrefix(p.ImportPath, module+"/") {
			return all
		}
		dir := strings.TrimPrefix(strings.TrimPrefix(p.ImportPath, module), "/")
		for _, list := range [][]string{p.GoFiles, p.TestGoFiles, p.XTestGoFiles} {
			for _, name := range list {
				owners[path.Join(dir, name)] = p.ImportPath
			}
		}
		for _, list := range [][]string{p.Imports, p.TestImports, p.XTestImports} {
			for _, dep := range list {
				reverse[dep] = append(reverse[dep], p.ImportPath)
			}
		}
	}
	queue := []string{module}
	for _, file := range files {
		name := owners[strings.ReplaceAll(file, "\\", "/")]
		if name == "" || name == module || strings.HasPrefix(name, module+"/cmd/check") {
			return all
		}
		queue = append(queue, name)
	}
	seen := map[string]bool{}
	var tests []string
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		if seen[name] {
			continue
		}
		seen[name] = true
		tests = append(tests, name)
		queue = append(queue, reverse[name]...)
	}
	sort.Strings(tests)
	return tests
}

func main() {
	if data, err := os.ReadFile("go.mod"); err != nil || strings.TrimSpace(strings.SplitN(string(data), "\n", 2)[0]) != "module "+module {
		fmt.Fprintln(os.Stderr, "run from the native module root")
		os.Exit(2)
	}
	raw, err := exec.Command("go", "list", "-json", "./...").Output()
	var pkgs []pkg
	if err == nil {
		dec := json.NewDecoder(bytes.NewReader(raw))
		for {
			var p pkg
			err = dec.Decode(&p)
			if err == io.EOF {
				break
			}
			if err != nil {
				pkgs = nil
				break
			}
			pkgs = append(pkgs, p)
		}
	}
	files := os.Args[1:]
	if len(files) == 1 && files[0] == "-cohort" {
		if !printCohort(pkgs) {
			os.Exit(1)
		}
		return
	}
	paired := len(files) > 0 && (files[0] == "-paired" || files[0] == "-paired-reverse")
	reverse := len(files) > 0 && (files[0] == "-compare-reverse" || files[0] == "-paired-reverse")
	measure := paired || reverse || len(files) > 0 && files[0] == "-compare"
	iterate := len(files) > 0 && files[0] == "-iterate"
	repeat := len(files) > 0 && files[0] == "-repeat"
	reuse := len(files) > 0 && files[0] == "-reuse"
	if iterate || measure || repeat || reuse {
		files = files[1:]
	}
	if len(files) == 1 && files[0] == "-changed" {
		files = changedFiles()
	}
	targets := selectTests(pkgs, files)
	if repeat || reuse {
		if !printRepeat(targets, pkgs, reuse) {
			os.Exit(1)
		}
		return
	}
	if measure {
		printComparison(files, targets, pkgs, reverse, paired)
		return
	}
	fmt.Println("packages", strings.Join(targets, " "))
	if !exercise(targets, iterate, os.Getenv("AI_ORG_LAST_FAILURE"), func(args []string) bool {
		cmd := exec.Command("go", args...)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		return cmd.Run() == nil
	}) {
		os.Exit(1)
	}
}

// Only allow a previous failure to reorder an already selected package.
// Repeat an unsuccessful run uncached for diagnosis, never to turn it green.
func exercise(targets []string, iterate bool, last string, run func([]string) bool) bool {
	fresh := []string{"test", "-count=1", "-timeout=5m"}
	if !iterate || slices.Contains(targets, "./...") {
		return run(append(fresh, targets...))
	}
	ok := true
	if last != "" && slices.Contains(targets, last) {
		ok = run(append(fresh, last))
	}
	if !run(append([]string{"test", "-timeout=5m"}, targets...)) {
		ok = false
	}
	if !ok && run(append(fresh, targets...)) {
		fmt.Fprintln(os.Stderr, "inconsistent test results; investigate before release")
	}
	return ok
}
