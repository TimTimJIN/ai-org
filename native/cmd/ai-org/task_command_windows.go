package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// taskCommand shows how the scheduler would be registered and changes nothing.
// The command replaces the task of the same name.
func taskCommand(args []string, out io.Writer) error {
	if len(args) != 0 {
		return errors.New("autopilot task-command は登録内容を表示するだけです。登録は利用者が行います。")
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if self, err = filepath.EvalSymlinks(self); err != nil {
		return err
	}
	program, missing := sibling(self, windowProgram)
	if missing == nil {
		_, missing = sibling(self, consoleProgram)
	}
	if missing != nil {
		return missing
	}
	command, err := registration(program)
	if err != nil {
		return err
	}
	e := json.NewEncoder(out)
	e.SetEscapeHTML(false)
	e.SetIndent("", " ")
	return e.Encode(map[string]any{
		"command": command, "uses_installed_version": installedVersion(self),
		"allow_parallel": "$t = Get-ScheduledTask 'ai-org autopilot'; $t.Settings.MultipleInstances = 'Parallel'; $t | Set-ScheduledTask",
		"note":           "表示だけで、登録はしていません。登録すると、予定のある案件で本物の AI が動きます。同じ名前の今のタスクは置き換わります（ログオン中だけ・15分ごと・同時実行しない・電源接続時だけ）。limits の max_parallel を2以上にして複数の案件を同時に動かすときは、登録の後に allow_parallel を PowerShell で実行します。",
	})
}

func registration(program string) (string, error) {
	action := syscall.EscapeArg(program) + " autopilot tick --log"
	if n := len([]rune(action)); !filepath.IsAbs(program) || strings.ContainsAny(program, "\"%\r\n") || n > 261 {
		return "", errors.New("実行ファイルの場所をタスクに登録できません。") // schtasks takes 261 characters.
	}
	words := []string{"schtasks", "/Create", "/TN", "ai-org autopilot", "/SC", "MINUTE", "/MO", "15", "/IT", "/F", "/TR", action}
	for i := range words {
		words[i] = syscall.EscapeArg(words[i])
	}
	return strings.Join(words, " "), nil
}

// installedVersion tells a deployed program from one built in a checkout.
func installedVersion(program string) bool {
	base, err := filepath.EvalSymlinks(filepath.Join(os.Getenv("LOCALAPPDATA"), "ai-org"))
	if err != nil || !filepath.IsAbs(base) {
		return false
	}
	rel, err := filepath.Rel(base, program)
	return err == nil && filepath.IsLocal(rel)
}
