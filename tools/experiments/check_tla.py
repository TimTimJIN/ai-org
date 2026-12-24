"""Run TLC in disposable directories. Require each seeded defect to be detected."""
from pathlib import Path
import re
import subprocess
import sys
import tempfile


def verify(jar):
    source = Path(__file__).parent
    config = (source / "Claims.cfg").read_text(encoding="utf8")
    for mutant, code, message in [
        ("none", 0, "No error has been found"),
        ("race", 12, "Invariant Exclusive is violated"),
        ("early", 12, "Invariant Rotation is violated"),
        ("pause", 13, "Action property NoNew is violated"),
    ]:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "Claims.tla").write_bytes((source / "Claims.tla").read_bytes())
            (root / "Claims.cfg").write_text(config.replace('"none"', f'"{mutant}"'), encoding="utf8")
            result = subprocess.run(["java", "-cp", str(jar.resolve()), "tlc2.TLC",
                                     "-workers", "1", "Claims"], cwd=root, stdout=subprocess.PIPE,
                                    stderr=subprocess.STDOUT, timeout=90)
            log = result.stdout.decode("utf8", errors="replace")
            if result.returncode != code or message not in log:
                raise RuntimeError(log)
            if mutant == "none" and ", 16 distinct states found," not in log:
                raise RuntimeError(log)
            if mutant != "none":
                states = re.split(r"(?m)^State [0-9]+:", log)[1:]
                if len(states) != 3:
                    raise RuntimeError(log)
                last = states[-1]
                if mutant == "race" and not re.search(r'owners = \{"A", "B"\}|owners = \{"B", "A"\}', last):
                    raise RuntimeError(log)
                if mutant == "early" and not all(value in last for value in (
                        'owners = {}', 'turn = "B"', 'expected = "A"')):
                    raise RuntimeError(log)
                if mutant == "pause" and ('phase = "held"' not in last or 'owners = {}' in last):
                    raise RuntimeError(log)
            print(mutant, message)
            for line in log.splitlines():
                if "states generated," in line or line.startswith("State "):
                    print(line)


if __name__ == "__main__":
    verify(Path(sys.argv[1]))
