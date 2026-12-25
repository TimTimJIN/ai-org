package autopilot

import (
	"fmt"
	"strings"
	"testing"
)

func TestStepApproval(t *testing.T) {
	digest := strings.Repeat("a", 64)
	raw := fmt.Sprintf(`{"digest":"%s","index":2,"approved":true}`, digest)
	replace := func(from, to string) string { return strings.Replace(raw, from, to, 1) }
	for _, v := range []string{raw, raw + strings.Repeat(" ", 4096-len(raw)), replace("approved", `\u0061pproved`)} {
		if !VerifyStepApproval([]byte(v), digest, 2) {
			t.Fatal("valid refused")
		}
	}
	for _, v := range []string{"", "null", "[]", raw + "{}", raw + strings.Repeat(" ", 4097-len(raw)), replace("true", "false"), replace("true", "null"), replace("true", `"true"`), replace("true", `true,"x":1`), replace("approved", "Approved"), replace("true", `true,"\u0061pproved":true`), replace("2", "2.0"), replace("2", "2e0"), replace("2", "3"), replace("2", "-0"), replace("2", `2,"index":2`), replace("2", "null"), replace(digest, strings.Repeat("b", 64)), replace("digest", string([]byte{255})), replace(`,"approved":true`, "")} {
		if VerifyStepApproval([]byte(v), digest, 2) {
			t.Fatal("invalid accepted", v)
		}
	}
	for _, d := range []string{"", digest[:63], digest + "a", strings.ToUpper(digest), strings.Repeat("z", 64)} {
		if VerifyStepApproval([]byte(replace(digest, d)), d, 2) {
			t.Fatal("invalid digest")
		}
	}
	if VerifyStepApproval([]byte(replace("2", "-1")), digest, -1) {
		t.Fatal("negative")
	}
}
