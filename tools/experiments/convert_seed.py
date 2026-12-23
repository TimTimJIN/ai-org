"""One-time, offline extraction of a legacy seed into a new private JSON file.

Never import or execute the input. Only the two literal assignments from the
old seed format are data. The Go executable consumes the resulting array.
"""
import ast
import json
from pathlib import Path
import sys


def fields(node):
    if not (isinstance(node, ast.Call) and isinstance(node.func, ast.Name)
            and node.func.id == "dict" and not node.args):
        raise ValueError("Expected a literal dict call")
    result = {}
    for field in node.keywords:
        if field.arg is None or field.arg in result:
            raise ValueError("Unsupported field")
        value = ast.literal_eval(field.value)
        if not (isinstance(value, str) or
                isinstance(value, list) and all(isinstance(x, str) for x in value)):
            raise ValueError("Expected text or a list of text")
        result[field.arg] = value
    return result


def extract(source):
    values = {}
    for statement in ast.parse(source).body:
        if not isinstance(statement, ast.Assign) or len(statement.targets) != 1:
            continue
        target = statement.targets[0]
        if not isinstance(target, ast.Name) or target.id not in {"base", "items"}:
            continue
        if target.id in values:
            raise ValueError("Repeated assignment")
        values[target.id] = statement.value
    items = values.get("items")
    if "base" not in values or not isinstance(items, ast.List) or not items.elts:
        raise ValueError("Missing seed definitions")
    common = fields(values["base"])
    return [dict(common, **fields(item)) for item in items.elts]


def convert(source, destination):
    with source.open("rb") as stream:
        raw = stream.read((8 << 20) + 1)
    if len(raw) > 8 << 20:
        raise ValueError("Source too large")
    records = extract(raw.decode("utf-8-sig"))
    output = json.dumps(records, ensure_ascii=False).encode("utf8")
    if len(output) > 8 << 20:
        raise ValueError("Seed too large")
    with destination.open("xb") as stream:
        stream.write(output)
    return len(records)


if __name__ == "__main__":
    if len(sys.argv) != 3:
        sys.exit("Usage: convert_seed.py seed_knowledge.py new-file.json")
    try:
        count = convert(Path(sys.argv[1]), Path(sys.argv[2]))
    except (SyntaxError, ValueError, TypeError, OSError, RecursionError):
        sys.exit("Conversion failed. Check the input format and use a new destination.")
    print("Converted", count, "items")
