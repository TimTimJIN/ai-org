package autopilot

import (
	"strings"
	"testing"
)

func TestReceiptPreventsReplay(t *testing.T) {
	id := "case-" + strings.Repeat("a", 32)
	page := strings.Repeat("b", 32)
	updates := []Update{{"item", id, page, "one", 1}, {"item", id, page, "two", 2}, {"item", id, page, "three", 3}}
	hash := strings.Repeat("c", 64)
	receipt := ChildStatus{"item", id, "ai-org-sync-item-r2", hash, hash}
	first := id + "\n## ai-org-sync-item-r1\n\none\n"
	second := first + "## ai-org-sync-item-r2\n\ntwo\n"
	check := func(status, body, want string) {
		t.Helper()
		o := Observation{"item", id, page, status, body}
		plans, e := AuditHistory(updates, []Observation{o}, []ChildStatus{receipt})
		if e != nil || len(plans) != 1 || plans[0].Action != want {
			t.Fatal(plans, e)
		}
	}
	check("進行中", first, "inspect")
	check("進行中", id, "inspect")
	check("未着手", id, "inspect")
	check("進行中", second, "append")
	receipt.CurrentHash = strings.Repeat("d", 64)
	check("進行中", second, "inspect")
	receipt.CurrentHash = hash
	receipt.Marker = "ai-org-sync-item-r9"
	check("進行中", second, "inspect")
	receipt.Marker = "ai-org-sync-item-r1"
	receipt.Case = "case-" + strings.Repeat("d", 32)
	check("進行中", second, "inspect")
}
