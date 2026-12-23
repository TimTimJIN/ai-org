"""Check the default offline contract against the installed server without starting it."""
import ast
import json
from pathlib import Path
import subprocess
import sys


def hints(expr, names):
    if isinstance(expr, ast.Name):
        return names[expr.id]
    if not isinstance(expr, ast.Call) or not isinstance(expr.func, ast.Name) or expr.func.id != "ToolAnnotations":
        raise ValueError("unrecognized tool annotations")
    return {kw.arg: ast.literal_eval(kw.value) for kw in expr.keywords}


def installed(path):
    tree = ast.parse(path.read_text(encoding="utf-8-sig"))
    builder = next(node for node in tree.body if isinstance(node, ast.FunctionDef) and node.name == "build_app")
    names = {}
    for node in builder.body:
        if isinstance(node, ast.Assign) and isinstance(node.targets[0], ast.Name):
            name = node.targets[0].id
            if name in ("read", "write"):
                names[name] = hints(node.value, names)
        if not isinstance(node, ast.AsyncFunctionDef) or not node.decorator_list:
            continue
        deco = node.decorator_list[0]
        if not isinstance(deco, ast.Call) or getattr(deco.func, "attr", None) != "tool":
            continue
        args = node.args.args
        count = len(args) - len(node.args.defaults)
        props = {arg.arg: {"type": {"str": "string", "int": "integer"}[arg.annotation.id]} for arg in args}
        for arg, default in zip(args[count:], node.args.defaults):
            props[arg.arg]["default"] = ast.literal_eval(default)
        schema = dict(type="object", properties=props, required=[a.arg for a in args[:count]])
        annotations = hints(next(kw.value for kw in deco.keywords if kw.arg == "annotations"), names)
        yield dict(name=node.name, inputSchema=schema, annotations=annotations)


def main(source, legacy):
    reference = list(installed(legacy / "extensions" / "mcp" / "server.py"))
    command = ["go", "run", "./cmd/mcp-offline", "tool-contracts"]
    native = json.loads(subprocess.check_output(command, cwd=source / "native", timeout=90))
    for tool in native:
        if tool["inputSchema"].pop("additionalProperties") is not False:
            raise ValueError("unexpected extension fields")
    if len(reference) != 11 or reference != native:
        raise ValueError("default tool signature mismatch")
    print("PASS 11 default tool names, arguments, types, defaults and annotations")


if __name__ == "__main__":
    main(*(Path(arg).resolve() for arg in sys.argv[1:]))
