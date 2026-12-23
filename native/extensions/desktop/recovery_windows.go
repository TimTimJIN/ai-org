package desktop

import (
	"ai-org/native/internal/casestore"
	"ai-org/native/internal/editing"
	"fmt"
	"strings"
)

func ownerDetails(root, key string) (string, *editing.RecoveryTarget) {
	const failure = "編集権を確認できません。案件の記録を確認してください。"
	s, err := casestore.Open(root, key)
	if err != nil {
		return failure, nil
	}
	defer s.Close()
	target, err := editing.New(s).InspectOwner()
	if err != nil {
		return failure, nil
	}
	if target == nil {
		return "編集権を持つAIなし", nil
	}
	clean := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	return fmt.Sprintf("編集権を持つAI　%s\r\n取得日時　%s\r\n編集権ID　%s\r\n作業中とは限りません。復旧前に旧担当の停止を確認してください。",
		clean(target.Agent), clean(target.Since), clean(target.Claim)), target
}
