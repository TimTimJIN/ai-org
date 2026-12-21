"""Compare fresh CLI processes, including startup and text I/O. No case data."""
import argparse
import json
import os
from pathlib import Path
import random
import shutil
import statistics
import subprocess
import sys
import tempfile
import time


def commands(folder):
    yield "Python", [sys.executable, "gate.py"]
    for name, tool, args, run in [
        ("TypeScript", "node", [], ["node", "gate.ts"]),
        ("Java", "javac", ["Gate.java"], ["java", "-cp", ".", "Gate"]),
        ("C#", str(Path(os.environ.get("WINDIR", "")) / "Microsoft.NET/Framework64/v4.0.30319/csc.exe"),
         ["/nologo", "/optimize+", "Gate.cs"], [str(folder / "Gate.exe")]),
        ("Go", "go", ["build", "-o", "go-gate.exe", "gate.go"], [str(folder / "go-gate.exe")]),
        ("Rust", "rustc", ["-O", "gate.rs", "-o", "rs-gate.exe"], [str(folder / "rs-gate.exe")]),
        ("PowerShell", "pwsh", [], ["pwsh", "-NoProfile", "-NonInteractive", "-File", "gate.ps1"]),
    ]:
        if not shutil.which(tool):
            print("unavailable", name, file=sys.stderr)
            continue
        if args:
            subprocess.run([tool, *args], cwd=folder, check=True, timeout=180)
        yield name, run


def measure(folder, count, repeats):
    data = bytes(48 + i % 8 for i in range(count))
    # Bits: active, occupied, matching token. Deny=0, acquire=1, resume=2.
    expected = bytes(b"01000102"[i % 8] for i in range(count))
    entries = list(commands(folder))
    samples = {name: [] for name, _ in entries}
    rng = random.Random(42)
    for iteration in range(repeats + 1):
        rng.shuffle(entries)
        for name, cmd in entries:
            start = time.perf_counter()
            actual = subprocess.check_output(cmd, input=data, cwd=folder, timeout=45)
            elapsed = (time.perf_counter() - start) * 1000
            if actual != expected:
                raise ValueError(f"{name}: unexpected output {actual[:20]!r}")
            if iteration:
                samples[name].append(round(elapsed, 2))
    return {name: dict(median_ms=statistics.median(v), samples_ms=v) for name, v in samples.items()}


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--repeat", type=int, default=7)
    args = parser.parse_args()
    if args.repeat < 1:
        parser.error("positive repeat count required")
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)
        for source in Path(__file__).parent.glob("*.*"):
            if source.stem.lower() == "gate":
                shutil.copyfile(source, root / source.name)
        print(json.dumps({n: measure(root, n, args.repeat) for n in [8, 10000]}, indent=2))
