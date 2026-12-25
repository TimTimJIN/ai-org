package autopilot

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Launch inventory. Invalid input is rejected first, then the rules apply in the order
// python, script, native, unknown. A bare interpreter name such as python or cmd
// therefore keeps its interpreter label, while other relative programs are unknown.
// Quotes in arguments simply toggle grouping; backslash does not escape a quote.
// Quotes inside the program path, beyond one surrounding pair, are unknown.
// The label is not evidence that a route is free of an interpreter.
const maxLaunchBytes = 8192

// LaunchRoute returns native, script, python or unknown for one task action.
// It only inspects the given strings and never runs or opens anything.
func LaunchRoute(execute, arguments string) string {
	if !validLaunch(execute) || !validLaunch(arguments) {
		return "unknown"
	}
	program := execute
	if len(program) >= 2 && program[0] == '"' && program[len(program)-1] == '"' {
		program = program[1 : len(program)-1]
	}
	if strings.Trim(program, " ") == "" || strings.Contains(program, `"`) {
		return "unknown"
	}
	tokens, ok := splitArguments(arguments)
	if !ok {
		return "unknown"
	}

	program = lowerASCII(program)
	name := baseName(program)
	if isPython(name) {
		return "python"
	}
	for _, token := range tokens {
		token = lowerASCII(token)
		if isPython(baseName(token)) || strings.HasSuffix(token, ".py") || strings.HasSuffix(token, ".pyw") {
			return "python"
		}
	}

	switch strings.TrimSuffix(name, ".exe") {
	case "powershell", "pwsh", "cmd", "wscript", "cscript":
		return "script"
	}
	for _, ext := range []string{".cmd", ".bat", ".ps1", ".vbs", ".js"} {
		if strings.HasSuffix(name, ext) {
			return "script"
		}
	}

	if hasDrive(program) && len(program) > 2 && isSlash(program[2]) && strings.HasSuffix(name, ".exe") {
		return "native"
	}
	return "unknown"
}

func validLaunch(s string) bool {
	return len(s) <= maxLaunchBytes && utf8.ValidString(s) && strings.IndexFunc(s, unicode.IsControl) < 0
}

// splitArguments splits on spaces outside double quotes and drops the quotes.
// It reports false when a quote is left open. Tabs were already rejected.
func splitArguments(s string) ([]string, bool) {
	var tokens []string
	var current strings.Builder
	quoted, started := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"':
			quoted = !quoted
			started = true
		case c == ' ' && !quoted:
			if started {
				tokens = append(tokens, current.String())
				current.Reset()
				started = false
			}
		default:
			current.WriteByte(c)
			started = true
		}
	}
	if started {
		tokens = append(tokens, current.String())
	}
	return tokens, !quoted
}

// lowerASCII folds only A-Z, so non-ASCII lookalikes never match a known name.
func lowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

// baseName expects lowercased input and also drops a drive-relative prefix.
func baseName(s string) string {
	if hasDrive(s) {
		s = s[2:]
	}
	return s[strings.LastIndexAny(s, `/\`)+1:]
}

func hasDrive(s string) bool {
	return len(s) >= 2 && s[0] >= 'a' && s[0] <= 'z' && s[1] == ':'
}

func isSlash(c byte) bool {
	return c == '/' || c == '\\'
}

func isPython(name string) bool {
	name = strings.TrimSuffix(name, ".exe")
	switch name {
	case "python", "pythonw", "py", "pyw", "python3":
		return true
	}
	const prefix = "python3."
	if !strings.HasPrefix(name, prefix) || len(name) == len(prefix) {
		return false
	}
	for i := len(prefix); i < len(name); i++ {
		if name[i] < '0' || name[i] > '9' {
			return false
		}
	}
	return true
}
