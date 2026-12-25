package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestStableLookup(t *testing.T) {
	base := filepath.Join(t.TempDir(), "試験 base")
	root, data := filepath.Join(base, "current"), filepath.Join(base, "data")
	mkdir := func(path string) {
		t.Helper()
		if e := os.MkdirAll(path, 0700); e != nil {
			t.Fatal(e)
		}
	}
	write := func(path, stringValue string) {
		t.Helper()
		if e := os.WriteFile(path, []byte(stringValue), 0600); e != nil {
			t.Fatal(e)
		}
	}
	mkdir(root)
	mkdir(data)
	config := filepath.Join(root, "location.json")
	pointer := filepath.Join(data, "ai-org-home.txt")
	raw, e := json.Marshal(map[string]string{"data": data, "project": base})
	if e != nil {
		t.Fatal(e)
	}
	write(config, string(raw))
	check := func(want string, args ...string) {
		t.Helper()
		var out bytes.Buffer
		e := stableLookup(root, args, &out)
		if (e == nil) != (want != "") || out.String() != want {
			t.Fatalf("args=%v output=%q error=%v", args, out.String(), e)
		}
	}
	for _, tag := range []string{"v1.2.3", "v2.0.0-rc.4"} {
		home := filepath.Join(base, tag)
		bin := filepath.Join(home, "native", "ai-org.exe")
		mkdir(filepath.Dir(bin))
		write(pointer, home+"\r\n")
		check("", "--home")
		write(bin, "fixture")
		check(home+"\n", "--home")
		check("", "--git-dir")
		hooks := filepath.Join(home, "extensions", "dev", "githooks")
		mkdir(hooks)
		check(filepath.ToSlash(hooks)+"\n", "--git-dir")
	}
	home := filepath.Join(base, "v1.2.3")
	for _, v := range []string{"", "v1.2.3", home + "\n" + home, filepath.Join(base, "other"), filepath.Join(base, "v2.0.0"), base + "\\.\\v1.2.3", home + "\x00", "\ufeff" + home} {
		write(pointer, v)
		check("", "--home")
	}
	dev := filepath.Join(root, "dev.exe")
	if _, _, _, e := route(dev, []string{"register"}); e == nil {
		t.Fatal("register without a selected version")
	}
	write(pointer, home)
	if target, d, args, e := route(dev, []string{"register", "--case", "x"}); e != nil || d != data ||
		target != filepath.Join(home, "native", "ai-org.exe") || strings.Join(args, " ") != "dev register --case x" {
		t.Fatal(target, d, args, e)
	}
	for _, args := range [][]string{nil, {"git-guard", "commit"}, {"claude-guard", "x"}, {"other"}} {
		if launch(dev, args) != invalid {
			t.Fatal(args)
		}
	}
	t.Run("Routine", func(t *testing.T) {
		loc, err := resolveInstallation(root)
		if err != nil || afterFinish(root, loc) != nil {
			t.Fatal("missing readiness should be idle")
		}
		ready := filepath.Join(root, "ready.json")
		write(ready, "{}")
		if afterFinish(root, loc) == nil {
			t.Fatal("missing helper")
		}
		// A disposable program records only whether the fixed arguments,
		// working directory and cleared token matched. Never deploy.
		src := filepath.Join(base, "fixture.go")
		write(src, `package main
import ("os";"path/filepath")
func main(){
 wd,_:=os.Getwd()
 if len(os.Args)!=5 || os.Args[1]!="routine" || os.Args[2]!=filepath.Join(wd,"current","ready.json") ||
 os.Args[3]!=filepath.Join(wd,"data") || os.Args[4]!=wd || os.Getenv("AI_ORG_TOKEN_FILE")!="" {os.Exit(2)}
 if os.WriteFile(filepath.Join(wd,"seen"),nil,0600)!=nil{os.Exit(3)}
 if os.Getenv("FIXTURE_FAIL")=="1"{os.Exit(4)}
}`)
		if err := exec.Command("go", "build", "-o", filepath.Join(root, "promote.exe"), src).Run(); err != nil {
			t.Fatal(err)
		}
		t.Setenv("AI_ORG_TOKEN_FILE", "fixture")
		marker := filepath.Join(base, "seen")
		write(pointer, filepath.Join(base, "v2.0.0-rc.4"))
		if afterFinish(root, loc) == nil {
			t.Fatal("release changed")
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatal("unexpected promotion")
		}
		write(pointer, home)
		for _, fail := range []string{"1", "0"} {
			t.Setenv("FIXTURE_FAIL", fail)
			if err := afterFinish(root, loc); (err != nil) != (fail == "1") {
				t.Fatal("wrong helper result")
			}
			if err := os.Remove(marker); err != nil {
				t.Fatal("not called")
			}
		}
	})
	for _, args := range [][]string{nil, {"finish"}, {"--home", "extra"}, {"--git-dir", "--home"}, {"git-guard", "commit"}} {
		check("", args...)
	}
	check(home+"\n", "--home")
	for _, v := range []string{"{}", "null", string(raw) + "{}", string(raw[:len(raw)-1]) + `,"data":"C:\\bad"}`, string(raw[:len(raw)-1]) + `,"other":true}`, string(bytes.Repeat([]byte(" "), 32769)) + string(raw)} {
		write(config, v)
		check("", "--home")
	}
}
