package main

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"strings"
)

// Match terminal events, never text emitted by a test or its children.
func standalonePlan(env func(string) string) map[string]string {
	plan := map[string]string{
		"TestBoundaries":                                      "pass",
		"internal/policy/TestContracts":                       "pass",
		"internal/editing/TestCorpus":                         "pass",
		"internal/editing/TestCorpusParallel":                 "pass",
		"internal/editing/TestDeathUnderGate":                 "pass",
		"internal/editing/TestProcessClaim":                   "pass",
		"extensions/desktop/TestDesktopInterruptedOwnerChild": "skip",
		"extensions/mcp/TestMCPPipeChild":                     "skip",
		"internal/casestore/TestWithLockExcludesPythonHub":    "skip",
		"internal/catalog/TestLegacyCatalog":                  "skip",
		"internal/editing/TestLegacyAuditInterop":             "skip",
		"internal/editing/TestLegacyRoundTrip":                "skip",
	}
	for _, name := range []string{"TestRedaction", "TestQueueSample", "TestQueueMetricsContract"} {
		plan["cmd/measure/"+name] = "pass"
	}
	// Parent tests start these as separate programs. Run directly they skip.
	for _, name := range strings.Fields("QueueSyntheticChild GrantSyntheticIssuer StaleChild HiddenChild RelayChild FakeRelay") {
		plan["cmd/ai-org/Test"+name] = "skip"
	}
	for _, mode := range strings.Fields("retasked advanced second stale no-selection pending-selection tick-ok tick-stop tick-cancel tick-denied tick-stale tick-git tick-missing tick-midnight tick-preview-rollover") {
		plan["cmd/ai-org/TestAutopilotDryRun/BoundRelay/"+mode] = "pass"
	}
	plan["cmd/ai-org/TestDevLifecycle/StableGuards"] = "pass"
	plan["cmd/ai-org/TestDevLifecycle/StableFinish"] = "pass"
	plan["cmd/forward/TestStableLookup/Routine"] = "pass"
	plan["cmd/ai-org/TestStableClaudeGuard"] = "pass"
	plan["cmd/ai-org/TestAutopilotDryRun/ScheduleRevoked"] = "pass"
	for _, mode := range strings.Fields("unchanged outside next-day limits.json schedule.json runs/2026-12-22.jsonl unreadable") {
		plan["extensions/autopilot/TestPreviewBound/"+mode] = "pass"
	}
	plan["cmd/forward/TestStableLookup"] = "pass"
	plan["cmd/forward/TestForward/Autopilot"] = "pass"
	plan["cmd/forward/TestAutopilotDenied"] = "pass"
	for _, mode := range strings.Fields("busy-relay pin-impl pin-review reader-remains wait-stop wait-hold wait-relay wait-case wait-review wait-continuous process-stop process-review-stop") {
		plan["cmd/ai-org/TestQueueRelayStep/"+mode] = "pass"
	}
	for _, mode := range strings.Fields("missing replaced edited writer") {
		plan["extensions/autopilot/TestPinRejectsStaleRelay/"+mode] = "pass"
	}
	plan["extensions/autopilot/TestReleaseRelay"] = "pass"
	plan["extensions/autopilot/TestRelayCheckedHandleBlocksReplacement"] = "pass"
	for _, mode := range strings.Fields("ok interrupt review-interrupt exit review-exit truncated") {
		plan["cmd/ai-org/TestQueueRelayStep/process-"+mode] = "pass"
	}
	for _, name := range strings.Fields("AccessFixture Audit Confirm Control Evidence CodeExchange Job Pending Publish Register Report Research ReadService Worker") {
		plan["extensions/mcp/TestLegacy"+name] = "skip"
	}
	for key, enabled := range map[string]bool{
		"cmd/forward/TestVersionRoundTrip":       env("AI_ORG_TEST_UPGRADE") == "1",
		"extensions/desktop/TestNativeEditNames": env("AI_ORG_TEST_UIA") == "1",
		"cmd/phase-report/TestDashboardBrowser":  env("PHASE_TEST_DRIVER") != "" || env("PHASE_TEST_CHROME") != "",
	} {
		plan[key] = "skip"
		if enabled {
			plan[key] = "pass"
		}
	}
	return plan
}

func checkEvents(raw io.Reader, out io.Writer, plan map[string]string) error {
	d := json.NewDecoder(raw)
	seen := map[string]bool{}
	skips := 0
	for {
		var e struct{ Action, Package, Test, Output string }
		err := d.Decode(&e)
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if e.Action == "output" {
			fmt.Fprint(out, e.Output)
		}
		if e.Action == "fail" || e.Action == "build-fail" {
			return fmt.Errorf("failure in %s %s", e.Package, e.Test)
		}
		if e.Test == "" || (e.Action != "skip" && e.Action != "pass") {
			continue
		}
		key, ok := strings.CutPrefix(e.Package+"/"+e.Test, "ai-org/native/")
		if !ok {
			return fmt.Errorf("unexpected package: %s", e.Package)
		}
		// A subtest belongs to the test name, never to the package path.
		if plan[key] != "" {
			name := key
			if i := strings.Index(key, "/Test"); i >= 0 {
				name = key[i+1:]
			}
			if e.Test != name {
				return fmt.Errorf("unexpected package/test boundary: %s", key)
			}
		}
		if seen[key] {
			return fmt.Errorf("duplicate result: %s", key)
		}
		seen[key] = true
		if want := plan[key]; (want != "" && want != e.Action) || (want == "" && e.Action == "skip") {
			return fmt.Errorf("unexpected %s: %s", e.Action, key)
		}
		if e.Action == "skip" {
			skips++
		}
	}
	for key := range plan {
		if !seen[key] {
			return fmt.Errorf("missing result: %s", key)
		}
	}
	fmt.Fprintln(out, "Skipped test records:", skips)
	return nil
}

// The slowest tests of one package run beside the rest, each part within the
// limit of five minutes. The comparison with the listing finds a test that ran
// in no part, and merge refuses one that ran in both.
const (
	slowPackage = "ai-org/native/cmd/ai-org"
	slowTests   = "^(TestAutopilotDryRun|TestDevLifecycle|TestDevBranch)$"
)

func runParts(s suiteSnapshot) (string, map[testID]bool) {
	slow := make(chan string)
	go func() {
		slow <- run("", "", 0, "go", "test", "-json", "-count=1", "-timeout=5m", "-run", slowTests, slowPackage)
	}()
	rest := run("", "", 0, "go", "test", "-json", "-count=1", "-timeout=5m", "-skip", slowTests, "./...")
	return merge(s, rest, <-slow)
}

func merge(s suiteSnapshot, rest, slow string) (string, map[testID]bool) {
	got, err := s.parents(strings.NewReader(rest), false)
	if err != nil {
		panic(err)
	}
	only := suiteSnapshot{packages: map[string]bool{slowPackage: true}}
	more, err := only.parents(strings.NewReader(slow), false)
	if err != nil {
		panic(err)
	}
	for id := range more {
		if _, twice := got[id]; twice {
			panic("test ran in two parts: " + id.name)
		}
		got[id] = true
	}
	return rest + slow, got
}

func standaloneTests() {
	snapshot := func() suiteSnapshot {
		raw := run("", "", 0, "go", "list", "-json=ImportPath,Dir,TestGoFiles,XTestGoFiles", "./...")
		s, err := snapshotSuites(strings.NewReader(raw))
		if err != nil {
			panic(err)
		}
		return s
	}
	before := snapshot()
	list := run("", "", 0, "go", "test", "-json", "-count=1", "-timeout=5m", "-list", "^(Test|Fuzz)", "./...")
	want, err := before.parents(strings.NewReader(list), true)
	if err != nil {
		panic(err)
	}
	raw, got := runParts(before)
	if !before.same(snapshot()) {
		panic("test sources or packages changed during validation")
	}
	if !maps.Equal(want, got) {
		panic("listed and executed top-level tests differ")
	}
	if err := checkEvents(strings.NewReader(raw), os.Stdout, standalonePlan(os.Getenv)); err != nil {
		panic(err)
	}
	empty := 0
	for _, has := range before.packages {
		if !has {
			empty++
		}
	}
	fmt.Printf("Verified %d top-level results in %d packages (%d without tests), %d test files unchanged\n", len(got), len(before.packages), empty, len(before.files))
}
