"""Compare synthetic desktop text output with an installed MCP extension.

Only the in-memory doubles below handle navigation and app requests.
"""

import json
from pathlib import Path
import subprocess
import sys
import tempfile
from types import SimpleNamespace
from unittest.mock import MagicMock, patch


def legacy_browser(module, url):
    page = MagicMock()
    page.url = url
    page.locator.return_value.inner_text.return_value = "文😀" * 16000
    browser = MagicMock()
    context = browser.new_context.return_value
    context.new_page.return_value = page
    api = MagicMock()
    api.sync_playwright.return_value.__enter__.return_value.chromium.launch.return_value = browser

    def navigate(target, **kwargs):
        route = MagicMock()
        route.request = SimpleNamespace(url=target, method="GET", resource_type="document")
        route.fetch.return_value = SimpleNamespace(status=200, headers={"content-type": "text/html"})
        context.route.call_args.args[1](route)
        route.fetch.assert_called_once_with(max_redirects=0, timeout=15000)
        route.fulfill.assert_called_once()
        route.abort.assert_not_called()

    page.goto.side_effect = navigate
    with patch.dict(sys.modules, {"playwright.sync_api": api}):
        result = module.browse(url, lambda: None)
    browser.close.assert_called_once()
    return result


TEST = r"""package mcp
import ("context";"os";"testing";"strings";"encoding/json")
func TestCompareDesktop(t *testing.T){
 var expected map[string]string
 b,e:=os.ReadFile(dataPath)
 if e!=nil||json.Unmarshal(b,&expected)!=nil||len(expected)!=6{t.Fatal("expected samples")}
 ask:=appFixture(func(_ context.Context,app,id,task string)(string,error){
  return "RESEARCH_BEGIN "+id+"\n"+app+"\nRELAY: READY_FOR_REVIEW "+id,nil
 })
 for op,want:=range expected{
  var got []byte
  if plan,err:=parsePC("browser",op);err==nil{
   page:=browserSnapshot{plan.URL,"GET","document",plan.URL,"text/html",strings.Repeat("文😀",16000),200,false}
   got,e=page.render(op)
  }else{
   got,e=ask.collect(context.Background(),op,"sample",func()error{return nil})
  }
  if e!=nil||string(got)!=want{t.Fatal(op,e)}
 }
}
"""


def main(extension):
    sys.path.insert(0, str(Path(extension).resolve(strict=True)))
    import pc_tasks
    import pc_documents

    samples = {key: legacy_browser(pc_documents, url).decode()
               for key, url in pc_tasks.SITES.items()}
    relay = SimpleNamespace(READY="READY_FOR_REVIEW")
    with patch.dict(sys.modules, {"relay": relay}), patch.object(
        pc_tasks, "ask_app", lambda app, *_: (app, relay.READY)
    ):
        for op in pc_tasks.RESEARCH:
            samples[op] = pc_tasks.research(op, "sample", lambda: None)

    native = Path(__file__).resolve().parents[2] / "native"
    with tempfile.TemporaryDirectory() as tmp:
        base = Path(tmp)
        data = base / "samples.json"
        data.write_text(json.dumps(samples), encoding="utf8")
        test = base / "compare_desktop_windows_test.go"
        test.write_text(TEST + "\nconst dataPath = " + json.dumps(str(data)), encoding="utf8")
        overlay = base / "overlay.json"
        target = native / "extensions" / "mcp" / test.name
        overlay.write_text(json.dumps({"Replace": {str(target): str(test)}}), encoding="utf8")
        subprocess.run(["go", "test", "-count=1", "-overlay", str(overlay),
                        "-run", "^TestCompareDesktop$", "./extensions/mcp"], cwd=native, check=True)
    print("matched", len(samples), "synthetic text samples")


if __name__ == "__main__":
    main(sys.argv[1])
