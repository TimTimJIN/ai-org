package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestNativePreview(t *testing.T) {
	r := synthetic(t)
	bin := filepath.Join(r.Base, r.From, "native")
	must(t, os.Mkdir(bin, 0700))
	exe := filepath.Join(bin, "ai-org.exe")
	build := func(src string) {
		t.Helper()
		must(t, exec.Command("go", "build", "-trimpath", "-o", exe, src).Run())
	}
	build("../ai-org")
	want := digest(exe)
	path := os.Getenv("PATH")
	t.Setenv("PATH", t.TempDir())
	t.Setenv("AI_ORG_DATA", t.TempDir())
	stop := filepath.Join(r.Data, "autopilot", "STOP")
	must(t, os.WriteFile(stop, nil, 0600))
	call := func(name, sum string, expected error) {
		t.Helper()
		var buf bytes.Buffer
		err := previewNative(r.Data, r.Base, sum, &buf)
		if err != expected || expected != nil && buf.Len() != 0 || expected == nil && !strings.Contains(buf.String(), `"why":"stop"`) {
			t.Fatalf("%s: %v, %d bytes", name, err, buf.Len())
		}
	}
	call("selected", want, nil)
	id := "case-" + strings.Repeat("a", 32)
	var named bytes.Buffer
	if err := previewNative(r.Data, r.Base, want, &named, "--queue", id); err != nil || !strings.Contains(named.String(), "\"why\":\"stopped\"") || !strings.Contains(named.String(), "\"case\":\""+id+"\"") {
		t.Fatal("named", err, named.String())
	}
	for _, opts := range [][]string{{"--queue"}, {"--queue", "bad"}, {"--queue", id, "--log"}, {"--log", id}, {"--queue", ""}} {
		named.Reset()
		if err := previewNative(r.Data, r.Base, want, &named, opts...); err != invalid || named.Len() != 0 {
			t.Fatal(opts, err)
		}
	}
	call("hash", strings.Repeat("0", 64), invalid)
	call("missing", "", invalid)
	pending := filepath.Join(r.Base, "release-pending.json")
	must(t, os.WriteFile(pending, nil, 0600))
	call("pending", want, busy)
	must(t, os.Remove(pending))
	lock := filepath.Join(r.Base, "release.lock")
	must(t, exclusive(lock, func() error { call("busy", want, busy); return nil }))
	must(t, os.WriteFile(r.pointer(), []byte("relative"), 0600))
	call("pointer", want, invalid)
	must(t, os.WriteFile(r.pointer(), []byte(filepath.Join(r.Base, r.From)), 0600))
	call("restored", want, nil)
	if absent(stop) || !absent(lock) {
		t.Fatal("control changed")
	}
	t.Setenv("PATH", path)
	src := filepath.Join(t.TempDir(), "fixture.go")
	must(t, os.WriteFile(src, []byte(`package main
import ("fmt";"os";"path/filepath")
func main(){
 wd,_:=os.Getwd()
 base:=filepath.Dir(wd)
 if len(os.Args)==6 && os.Args[3]=="--dry-run" && os.Args[4]=="--queue" {
 fmt.Println("{\"action\":\"none\",\"why\":\"held\",\"case\":\"case-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb\"}"); return
 }
 if len(os.Args)!=4 || os.Args[1]!="autopilot" || os.Args[2]!="tick" || os.Args[3]!="--dry-run" || os.Getenv("AI_ORG_TOKEN_FILE")!="" {os.Exit(2)}
 if _,err:=os.Stat(filepath.Join(base,"release.lock"));err!=nil{os.Exit(3)}
 switch os.Getenv("PREVIEW_TEST"){
 case "pointer": if os.WriteFile(filepath.Join(os.Getenv("AI_ORG_DATA"),"ai-org-home.txt"),[]byte(filepath.Join(base,"v1.0.1")),0600)!=nil{os.Exit(4)}
 case "pending": if os.WriteFile(filepath.Join(base,"release-pending.json"),nil,0600)!=nil{os.Exit(5)}
 case "duplicate": fmt.Println("{\"action\":\"none\",\"action\":\"none\",\"why\":\"stop\"}");return
 case "large": fmt.Printf("{\"action\":\"none\",\"why\":\"stop\"}%65536s","");return
 case "invalid": fmt.Println("{}");return
 case "failed": fmt.Println("{\"action\":\"none\",\"why\":\"stop\"}");os.Exit(6)
 }
 fmt.Println("{\"action\":\"none\",\"why\":\"stop\"}")
}`), 0600))
	build(src)
	sum := digest(exe)
	named.Reset()
	if err := previewNative(r.Data, r.Base, sum, &named, "--queue", id); err != invalid || named.Len() != 0 {
		t.Fatal("other case", err)
	}
	t.Setenv("AI_ORG_TOKEN_FILE", "synthetic")
	for _, mode := range []string{"duplicate", "large", "invalid", "failed", "pointer", "pending"} {
		t.Setenv("PREVIEW_TEST", mode)
		if mode == "pointer" || mode == "pending" {
			call(mode, sum, busy)
		} else {
			call(mode, sum, invalid)
		}
		must(t, os.WriteFile(r.pointer(), []byte(filepath.Join(r.Base, r.From)), 0600))
	}
	if absent(pending) || absent(stop) || !absent(lock) {
		t.Fatal("lost control")
	}
}
