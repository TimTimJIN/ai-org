import sys

sys.stdout.buffer.write(bytes(48 if not x & 1 else 49 if not x & 2 else 50 if x & 4 else 48
                              for x in sys.stdin.buffer.read()))
