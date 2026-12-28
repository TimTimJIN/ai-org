package main

import (
	"fmt"
	"io"
	"strings"
	"testing"
)

func TestStandaloneResults(t *testing.T) {
	const pass = `{"Action":"pass","Package":"ai-org/native/cmd/forward","Test":"TestVersionRoundTrip"}`
	skip := strings.Replace(pass, "pass", "skip", 1)
	plan := map[string]string{"cmd/forward/TestVersionRoundTrip": "pass"}
	for _, raw := range []string{"", pass + pass, skip, pass + strings.Replace(skip, "forward", "other", 1), pass + "{", strings.Replace(pass, "forward", "other", 1), `{"Action":"output","Output":"--- PASS: TestVersionRoundTrip (1s)"}`} {
		if checkEvents(strings.NewReader(raw), io.Discard, plan) == nil {
			t.Fatal(raw)
		}
	}
	if err := checkEvents(strings.NewReader(pass), io.Discard, plan); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"", "1"} {
		p := standalonePlan(func(string) string { return value })
		count := 0
		for _, v := range p {
			if v == "skip" {
				count++
			}
		}
		if len(p) != 92 || (value == "" && count != 29) || (value == "1" && count != 26) {
			t.Fatal(value, count)
		}
	}
}

func TestOptionalPlans(t *testing.T) {
	for mask := 0; mask < 8; mask++ {
		env := map[string]string{}
		for bit, name := range []string{"AI_ORG_TEST_UPGRADE", "AI_ORG_TEST_UIA", "PHASE_TEST_DRIVER"} {
			if mask&(1<<bit) != 0 {
				env[name] = "1"
			}
		}
		p := standalonePlan(func(name string) string { return env[name] })
		for bit, key := range []string{"cmd/forward/TestVersionRoundTrip", "extensions/desktop/TestNativeEditNames", "cmd/phase-report/TestDashboardBrowser"} {
			want := "skip"
			if mask&(1<<bit) != 0 {
				want = "pass"
			}
			if p[key] != want {
				t.Fatal(mask, key)
			}
		}
	}
}

func TestEachExpectedResult(t *testing.T) {
	for _, value := range []string{"", "1"} {
		plan := standalonePlan(func(string) string { return value })
		for target := range plan {
			for _, change := range []string{"normal", "omit", "fail", "invert", "rename"} {
				var raw strings.Builder
				for key, action := range plan {
					i := strings.Index(key, "/Test")
					pkg, name := "ai-org/native", key
					if i >= 0 {
						pkg += "/" + key[:i]
						name = key[i+1:]
					}
					if key == target {
						switch change {
						case "omit":
							continue
						case "fail":
							action = "fail"
						case "invert":
							if action == "pass" {
								action = "skip"
							} else {
								action = "pass"
							}
						case "rename":
							name += "Other"
						}
					}
					fmt.Fprintf(&raw, `{"Package":%q,"Test":%q,"Action":%q}`, pkg, name, action)
				}
				err := checkEvents(strings.NewReader(raw.String()), io.Discard, plan)
				if (err == nil) != (change == "normal") {
					t.Fatal(target, change, err)
				}
			}
		}
	}
}

func TestRelayAndLauncherEvidence(t *testing.T) {
	for _, group := range []struct{ prefix, tests string }{
		{"cmd/ai-org/TestQueueRelayStep/", "busy-relay pin-impl pin-review reader-remains wait-stop wait-hold wait-relay wait-case wait-review wait-continuous process-stop process-review-stop"},
		{"extensions/autopilot/TestPinRejectsStaleRelay/", "missing replaced edited writer"},
		{"extensions/autopilot/", "TestReleaseRelay TestRelayCheckedHandleBlocksReplacement"},
		{"cmd/ai-org/TestAutopilotDryRun/BoundRelay/", "retasked advanced second stale no-selection pending-selection tick-ok tick-stop tick-cancel tick-denied tick-stale tick-git tick-missing tick-midnight tick-preview-rollover"},
		{"cmd/ai-org/", "TestDevLifecycle/StableGuards TestDevLifecycle/StableFinish TestStableClaudeGuard TestAutopilotDryRun/ScheduleRevoked"},
		{"cmd/measure/", "TestRedaction TestQueueSample TestQueueMetricsContract"},
		{"cmd/forward/", "TestStableLookup/Routine"},
		{"extensions/autopilot/TestPreviewBound/", "unchanged outside next-day limits.json schedule.json runs/2026-12-22.jsonl unreadable"},
		{"cmd/forward/", "TestStableLookup TestForward/Autopilot TestAutopilotDenied"},
	} {
		for _, name := range strings.Fields(group.tests) {
			key := group.prefix + name
			if standalonePlan(func(string) string { return "" })[key] != "pass" {
				t.Errorf("not required: %s", key)
			}
		}
	}
	raw := `{"Package":"ai-org/native/cmd/ai-org/TestQueueRelayStep","Test":"pin-review","Action":"pass"}`
	if checkEvents(strings.NewReader(raw), io.Discard, map[string]string{"cmd/ai-org/TestQueueRelayStep/pin-review": "pass"}) == nil {
		t.Error("package boundary mismatch")
	}
}

func TestMergeParts(t *testing.T) {
	event := func(action, pkg, name string) string {
		return `{"Action":"` + action + `","Package":"` + pkg + `","Test":"` + name + `"}` + "\n"
	}
	part := func(pkg, name string) string {
		return event("start", pkg, "") + event("run", pkg, name) + event("pass", pkg, name) + event("pass", pkg, "")
	}
	s := suiteSnapshot{packages: map[string]bool{slowPackage: true, "other": true}}
	rest := part(slowPackage, "TestA") + part("other", "TestB")
	raw, got := merge(s, rest, part(slowPackage, "TestB"))
	if len(got) != 3 || !got[testID{slowPackage, "TestA"}] || !got[testID{slowPackage, "TestB"}] || !got[testID{"other", "TestB"}] || strings.Count(raw, `"run"`) != 3 {
		t.Fatal(got)
	}
	for name, slow := range map[string]string{
		"both parts":    part(slowPackage, "TestA"),
		"other package": part("other", "TestC"),
		"unfinished":    event("start", slowPackage, "") + event("run", slowPackage, "TestC"),
		"failed":        event("start", slowPackage, "") + event("run", slowPackage, "TestC") + event("fail", slowPackage, "TestC"),
		"empty":         "",
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("accepted")
				}
			}()
			merge(s, rest, slow)
		})
	}
}
