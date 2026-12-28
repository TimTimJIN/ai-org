// Command check runs the Windows native suite from the native module root.
package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

func run(dir, input string, code int, name string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 7*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.CombinedOutput()
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != code || ctx.Err() != nil {
		panic(fmt.Sprintf("%s %v %v\n%s", name, args, err, out))
	}
	return string(out)
}
func read(path string) []byte {
	b, e := os.ReadFile(path)
	if e != nil {
		panic(e)
	}
	return b
}
func model(jar, defect, msg string, code int) {
	dir, e := os.MkdirTemp("", "claim-model")
	if e != nil {
		panic(e)
	}
	defer os.RemoveAll(dir)
	for _, name := range []string{"Claims.cfg", "Claims.tla"} {
		b := read(filepath.Join("..", "tools", "experiments", name))
		if name == "Claims.cfg" {
			b = bytes.ReplaceAll(b, []byte(`"none"`), []byte(`"`+defect+`"`))
		}
		if e = os.WriteFile(filepath.Join(dir, name), b, 0600); e != nil {
			panic(e)
		}
	}
	out := run(dir, "", code, "java", "-cp", jar, "tlc2.TLC", "-workers", "1", "Claims")
	if !strings.Contains(out, msg) {
		panic(out)
	}
	if code == 0 {
		if !strings.Contains(out, ", 16 distinct states found,") {
			panic(out)
		}
	} else {
		trace := regexp.MustCompile(`(?m)^State [0-9]+:`).Split(out, -1)
		if len(trace) != 4 {
			panic(out)
		}
		last := trace[3]
		if defect == "race" && !strings.Contains(last, `owners = {"A", "B"}`) && !strings.Contains(last, `owners = {"B", "A"}`) {
			panic(out)
		}
		if defect == "early" && (!strings.Contains(last, "owners = {}") ||
			!strings.Contains(last, `turn = "B"`) || !strings.Contains(last, `expected = "A"`)) {
			panic(out)
		}
		if defect == "pause" && (!strings.Contains(last, `phase = "held"`) || strings.Contains(last, "owners = {}")) {
			panic(out)
		}
	}
	fmt.Println(defect, msg)
}
func main() {
	if len(os.Args) == 2 && os.Args[1] == "-embedded" {
		checkEmbeddedCheckout()
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "-preflight" {
		os.Exit(preflight(os.Stdout, exec.LookPath))
	}
	if runtime.GOOS == "windows" && len(os.Args) == 2 && os.Args[1] == "-routes" {
		isolatedRoutes()
		return
	}
	if runtime.GOOS != "windows" || !filepath.IsAbs(os.Getenv("CORPUS")) || !filepath.IsAbs(os.Getenv("TLA_JAR")) {
		panic("Windows and absolute CORPUS and TLA_JAR required")
	}
	if len(os.Args) == 2 && os.Args[1] == "-standalone" {
		standalone()
	} else if len(os.Args) != 1 && !(len(os.Args) == 2 && os.Args[1] == "-continuous") {
		panic("unknown check arguments")
	}
	os.Unsetenv("AI_ORG_TEST_LEGACY_HUB")
	os.Setenv("GOTOOLCHAIN", "local")
	os.Setenv("GOPROXY", "off")
	if len(os.Args) == 2 && os.Args[1] == "-continuous" {
		continuousModels(os.Getenv("TLA_JAR"))
		return
	}
	run("", "", 0, "go", "vet", "./...")
	fmt.Print("Structural review: ", run("", "", 0, "go", "run", "./cmd/complexity", "-review", "cmd/complexity/baseline.json"))
	isolatedRoutes()
	model(os.Getenv("TLA_JAR"), "none", "No error has been found", 0)
	model(os.Getenv("TLA_JAR"), "race", "Invariant Exclusive is violated", 12)
	model(os.Getenv("TLA_JAR"), "early", "Invariant Rotation is violated", 12)
	model(os.Getenv("TLA_JAR"), "pause", "Action property NoNew is violated", 13)
	continuousModels(os.Getenv("TLA_JAR"))
	out := run("", string(read("cmd/check/claims.smt2")), 0, "z3", "-in")
	if strings.Join(strings.Fields(out), " ") != "unsat unsat unsat unsat sat sat" {
		panic(out)
	}
	fmt.Println("Z3 6/6")
	mutations()
	if len(os.Args) == 2 {
		standaloneTests()
		return
	}
	out = run("", "", 0, "go", "test", "-v", "-count=1", "-timeout=5m", "./...")
	fmt.Print(out)
	fmt.Println("Skipped test records:", strings.Count(out, "--- SKIP: "))
	for _, test := range []string{"TestCorpus", "TestCorpusParallel", "TestBoundaries", "TestContracts", "TestDeathUnderGate", "TestProcessClaim"} {
		if strings.Count(out, "--- PASS: "+test+" (") != 1 {
			panic("missing test " + test)
		}
	}
}
