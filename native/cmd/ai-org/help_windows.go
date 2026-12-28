package main

import (
	"errors"
	"slices"
)

var errArguments = errors.New("引数を確認してください。使い方は ai-org --help で確認できます。")

// Accept a standalone help request only. In particular, a stray help flag
// appended to a real guard command must never make an ownership check pass.
func commandHelp(args []string) (string, bool) {
	if len(args) < 1 || len(args) > 2 {
		return "", false
	}
	flag := args[len(args)-1]
	if flag != "-h" && flag != "--help" {
		return "", false
	}
	if len(args) == 1 {
		return "使い方: ai-org <コマンド> [引数]\n案件操作: start / status / guard / pause-ack / finish / report / progress / attention / acceptance / template / intake / batch / preview / allocate\n上記の詳細は ai-org <コマンド> --help\nその他: create / queue-draft / draft-status / confirm-draft / search / details / comment / acknowledge / handoff / snapshot / review-note / recover / work-state / confirm-direction / history / knowledge / desktop / chat-relay / autopilot / relay / mcp / dev", true
	}
	const shared = " --case <案件ID> [--token-file <ファイル>]"
	prefix := "使い方: ai-org " + args[0]
	switch args[0] {
	case "start":
		return prefix + shared + " --agent <担当名>", true
	case "status":
		return prefix + shared + " [--json]", true
	case "finish":
		return prefix + shared + " [--status-unchanged] [--turn-done]", true
	case "pause-ack", "guard":
		return prefix + shared, true
	case "report":
		return prefix + " [--out <ファイル>] [--include-status]", true
	case "progress":
		return prefix + " [--all]", true
	case "attention":
		return prefix + " [--json]", true
	case "allocate":
		return prefix + " --file <担当者と利用枠の JSON> [--essential] [--implementer <担当者>] [--previous <前回の担当者>] [--reviewers 1-3] [--max-age 30m] [--codex <Codex の担当者>]", true
	case "batch":
		return prefix + " --request <依頼文のファイル> --record <分割の JSON> [--answers <回答のファイル>] [--queue]", true
	case "preview":
		return prefix + " --case <案件ID> [--file <outputs の中のファイル>]", true
	case "intake":
		return prefix + " --request <依頼文のファイル> --record <整理の JSON> [--answers <回答のファイル>]", true
	case "template":
		return prefix + " list | show (--id <種別> | --file <JSON>) | draft (--id <種別> | --file <JSON>) [--value <名前>=<値>]... [--queue]", true
	case "acceptance":
		return prefix + " --case <案件ID> [--json | --template]", true
	}
	return "", false
}

func mixedHelp(args []string) bool {
	if len(args) < 2 {
		return false
	}
	switch args[0] {
	case "start", "status", "guard", "pause-ack", "finish", "report", "attention", "acceptance", "template", "intake", "batch", "preview", "allocate":
		return slices.Contains(args[1:], "--help") || slices.Contains(args[1:], "-h")
	}
	return false
}
