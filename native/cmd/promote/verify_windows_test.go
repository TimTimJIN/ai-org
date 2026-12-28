package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestOneFullCheck(t *testing.T) {
	b, e := os.ReadFile("../../../.ai-org.json")
	must(t, e)
	var p struct{ Check []string }
	must(t, json.Unmarshal(b, &p))
	if !reflect.DeepEqual(p.Check, fullCheck) {
		t.Fatal("finish and promote run different checks:", p.Check)
	}
	if _, e = os.Stat(filepath.Join("../../..", fullCheck[len(fullCheck)-1])); e != nil {
		t.Fatal(e)
	}
}

// The real script stops before any test when a tool is not where the file says.
func TestVerifyMissingTool(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	root, e := filepath.Abs("../../..")
	must(t, e)
	file := filepath.Join(home, "file")
	must(t, os.WriteFile(file, nil, 0600))
	all := map[string]string{"go": file, "java": file, "z3": file, "tla": file, "corpus": home}
	run := func() string {
		cmd := exec.CommandContext(t.Context(), fullCheck[0], fullCheck[1:]...)
		cmd.Dir = root
		data, e := cmd.CombinedOutput()
		out := string(data)
		if e == nil {
			t.Fatal("passed: " + out)
		}
		return out
	}
	run() // No file at all.
	must(t, os.Mkdir(filepath.Join(home, ".ai-org"), 0700))
	for name := range all {
		for _, bad := range []string{"", "relative", filepath.Join(home, "none")} {
			v := map[string]string{}
			for k, p := range all {
				v[k] = p
			}
			v[name] = bad
			b, e := json.Marshal(v)
			must(t, e)
			must(t, os.WriteFile(filepath.Join(home, ".ai-org", "verify.json"), b, 0600))
			if out := run(); strings.TrimSpace(out) != "verify: missing tool: "+name {
				t.Fatal(name, bad, out)
			}
		}
	}
}

func TestStarts(t *testing.T) {
	home := t.TempDir()
	exe := filepath.Join(home, "ai-org.exe")
	build := func(body string) {
		t.Helper()
		src := filepath.Join(home, "main.go")
		must(t, os.WriteFile(src, []byte("package main\nimport (\"fmt\";\"os\";\"strings\")\nfunc main(){ a := strings.Join(os.Args[1:len(os.Args)-1], \" \"); if a != \"\" { a += \" \" }; _ = a; "+body+"; fmt.Print(); os.Exit(0) }"), 0600))
		if _, e := command(home, "go", "build", "-o", exe, src); e != nil {
			t.Fatal(e)
		}
	}
	help := filepath.Join(home, "native", "cmd", "ai-org", "help_windows.go")
	must(t, os.MkdirAll(filepath.Dir(help), 0700))
	must(t, os.WriteFile(help, nil, 0600))
	build(`fmt.Println("使い方: ai-org " + a + "<x>")`)
	if e := starts(home, exe); e != nil {
		t.Fatal(e)
	}
	for _, bad := range []string{`os.Exit(1)`, `fmt.Println("other")`, `if a == "finish " { os.Exit(1) }; fmt.Println("使い方: ai-org " + a + "<x>")`} {
		build(bad)
		if starts(home, exe) == nil {
			t.Fatal(bad)
		}
	}
	// Without Go help the Python entry points decide, and there are none here.
	must(t, os.Remove(help))
	build(`fmt.Println("使い方: ai-org " + a + "<x>")`)
	if starts(home, exe) == nil {
		t.Fatal("an old version passed without its entry points")
	}
}
