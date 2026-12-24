"""Stable entry point installed outside the replaceable release tree."""
import json
from pathlib import Path
import re
import subprocess
import sys


def resolve(root):
    config = json.loads((root / "location.json").read_text(encoding="utf-8"))
    data = Path(config["data"])
    repo = Path(config["project"])
    pointer = data / "ai-org-home.txt"
    if not data.is_absolute() or not repo.is_absolute() or pointer.is_symlink():
        raise ValueError("invalid location")
    raw = pointer.read_text(encoding="utf-8").strip()
    home = Path(raw)
    if (not re.fullmatch(r"v\d+\.\d+\.\d+(?:-rc\.\d+)?", home.name, re.ASCII)
            or raw != str(root.parent / home.name) or home.resolve(strict=True) != home):
        raise ValueError("invalid version")
    dev = home / "extensions" / "dev" / "dev.py"
    if not dev.is_file() or dev.resolve(strict=True) != dev:
        raise ValueError("invalid entry point")
    return dev, repo, data


def eligible(args, repo):
    if not args or args[0] != "finish" or "--skip-check" in args:
        return False
    if args.count("--project") != 1:
        return False
    return Path(args[args.index("--project") + 1]).resolve() == repo


def launch(root, args):
    dev, repo, data = resolve(root)
    if args == ["--git-dir"]:
        # Git for Windows consumes this as a quoted shell path.
        print(dev.parent.joinpath("githooks").as_posix())
        return 0
    if args == ["--home"]:
        print(dev.parents[2])
        return 0
    code = subprocess.run([sys.executable, str(dev), *args]).returncode
    if code or not eligible(args, repo):
        return code
    # finish has already returned the claim. A deferred deployment must not
    # make the caller repeat finish, or trigger a second release of the claim.
    ready = root / "ready.json"
    try:
        if ready.is_file():
            result = subprocess.run([str(root / "promote.exe"), "routine",
                                     str(ready), str(data), str(root.parent)], cwd=repo)
            if result.returncode:
                print("[ai-org] finish succeeded; release pending, inspect history.", file=sys.stderr)
    except OSError:
        print("[ai-org] finish succeeded; release launcher unavailable.", file=sys.stderr)
    return 0


if __name__ == "__main__":
    try:
        sys.exit(launch(Path(__file__).resolve().parent, sys.argv[1:]))
    except (OSError, ValueError, KeyError, TypeError, RuntimeError):
        print("[ai-org] invalid installation or launcher failure", file=sys.stderr)
        sys.exit(2)
