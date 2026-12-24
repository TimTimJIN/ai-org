package main

import (
	"encoding/json"
	"strings"
)

// Replay interrupted synchronization without credentials, network calls
// or changes to either ledger. All pages and receipts are synthetic.
func auditRoutes(id string, call func(string, string, string, ...string), reject func(string, string, int, ...string)) {
	page := strings.Repeat("a", 32)
	digest := strings.Repeat("b", 64)
	update := func(n int, note string) map[string]any {
		return map[string]any{"ID": "a", "Case": id, "Page": page, "Revision": n, "Note": note}
	}
	first := id + "\n## ai-org-sync-a-r1\n\none\n"
	second := first + "## ai-org-sync-a-r2\n\ntwo\n"
	receipt := map[string]string{"ID": "a", "Case": id, "Marker": "ai-org-sync-a-r1", "Hash": digest, "CurrentHash": digest}
	check := func(body, want string) {
		payload, e := json.Marshal(map[string]any{
			"History":      true,
			"Updates":      []any{update(2, "two"), update(1, "one")},
			"Observations": []any{map[string]string{"ID": "a", "Case": id, "Page": page, "Status": "進行中", "Body": body}},
			"Children":     []any{receipt},
		})
		if e != nil {
			panic(e)
		}
		call("sync-plan", string(payload), `"Action":"`+want+`"`)
	}
	check(first, "append")
	check(second, "refresh_child")
	receipt["Marker"] = "ai-org-sync-a-r2"
	check(second, "ack")
	check(first, "inspect")
	receipt["CurrentHash"] = strings.Repeat("c", 64)
	check(second, "inspect")

	const pair = `{"Item":"example","Full":{"Model":"M","Accepted":true,"Uncached":10,"CacheRead":40,"CacheWrite":50,"Output":20},"Delta":{"Model":"M","Accepted":true,"Uncached":10,"CacheRead":0,"CacheWrite":60,"Output":20}}`
	call("runstats", pair, `"TokenSavingPercent":25,`, "-review-pair")
	call("runstats", strings.Replace(pair, `"CacheRead":0,`, "", 1), `"TokenSavingPercent":null`, "-review-pair")
	batch := `{"one":` + pair + `,"two":` + strings.Replace(pair, `"CacheWrite":50`, `"CacheWrite":110`, 1) + `}`
	call("runstats", batch, `"TokenSavingPercent":40,`, "-review-batch")
	call("runstats", strings.Replace(batch, "true", "false", 1), `"TokenSavingPercent":null`, "-review-batch")
	reject("runstats", strings.Replace(batch, "two", "ONE", 1), 1, "-review-batch")
	reject("runstats", batch, 2, "-review-batch", "-review-pair")
	reject("runstats", batch, 2, "-review-batch", "-from-run", "one")
	const request = `{"ID":"P1-1","Revision":3,"Author":"Codex","Priority":1,"Age":0,"Blocked":false,"Claude":"sent","Gemini":"unsent"}`
	queue := "[" + request + "]"
	call("runstats", queue, `[{"ID":"P1-1","Revision":3}]`, "-review-queue", "Gemini")
	call("runstats", queue, "[]", "-review-queue", "Claude")
	reject("runstats", "["+request+","+request+"]", 1, "-review-queue", "Gemini")
	reject("runstats", queue, 2, "-review-queue=")
	reject("runstats", queue, 2, "-review-queue", "unknown")
	reject("runstats", queue, 2, "-review-queue", "Gemini", "-review-queue", "Claude")
	reject("runstats", queue, 2, "-review-queue", "Gemini", "-from-run=")
	reject("runstats", queue, 2, "-review-queue", "Gemini", "-review-pair=false")
	reject("runstats", `{"event":"end","Event":"start","case":"one","run_id":"one","at":"2026-01-01T00:00:00Z"}`, 1)
}
