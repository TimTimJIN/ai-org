package autopilot

import (
	"strings"
	"testing"
)

func TestLaunchRoute(t *testing.T) {
	for _, v := range []struct{ execute, arguments, want string }{
		{`C:\tools\watch.exe`, `watch "C:\some data" x`, "native"},
		{`"C:\my tools\watch.exe"`, "", "native"},
		{`c:/tools/WATCH.EXE`, "", "native"},
		{`C:\tools\python-free.exe`, "copy", "native"},
		{`C:\py\python.exe`, "job", "python"},
		{"PYTHONW", "", "python"},
		{`C:\py\python3.14.exe`, "", "python"},
		{`C:\tools\promote.exe`, `tick "C:\data" "C:\py dir\Python.exe"`, "python"},
		{`C:\tools\run.exe`, `C:/work/job.PY --log`, "python"},
		{"powershell.exe", `-File "C:\a\s.ps1" -Python "C:\py\python.exe"`, "python"},
		{"cmd", "/c x", "script"},
		{`"C:\data\tick.cmd"`, "", "script"},
		{`C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`, `-File "C:\a b\watch.ps1"`, "script"},
		{"", "", "unknown"}, {`""`, "", "unknown"}, {"watch.exe", "", "unknown"}, {`C:watch.exe`, "", "unknown"},
		{`\\host\share\watch.exe`, "", "unknown"}, {`C:\tools\watch`, "", "unknown"},
		{`C:\tools\watch.exe`, `"open`, "unknown"}, {"C:\\tools\\watch.exe\x00", "", "unknown"},
		{`C:\tools\watch.exe`, "a\tb", "unknown"}, {`C:\tools\watch.exe`, "\xff", "unknown"},
		{`C:\tools\watch.exe`, strings.Repeat("a", 8193), "unknown"},
		{`C:\py\python3.x.exe`, "", "native"},
	} {
		if got := LaunchRoute(v.execute, v.arguments); got != v.want {
			t.Errorf("%q %.40q: %s, want %s", v.execute, v.arguments, got, v.want)
		}
	}
}
