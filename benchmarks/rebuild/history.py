"""Compare a rolling build cache with fresh links across combined edits."""
import argparse
from pathlib import Path
import random
import tempfile

from measure import firmware, run


def history(reference, binary, root, channels, workers, seed):
    units = firmware(root, channels)
    # Exercise instruction renumbering, equality with an existing operand,
    # a new operand, a table patch, and line-only and inactive source edits.
    edits = [
        (units[1], "x < LIMIT", "x < LIMIT && x > 10"),
        (units[1], "sample + 17;", "sample + 18;"),
        (units[-1], "sample + ", "sample + 251 + "),
        (units[0], "6,7,8", "6,7,9"),
        (units[1], "void channel0", "\nvoid channel0"),
        (root / "config.h", "LIMIT 123", "LIMIT 115"),
        (units[0], "void main", "#if 0\nint ignored;\n#endif\nvoid main"),
    ]
    originals = {path: path.read_text() for path, _, _ in edits}
    order = list(range(1, 1 << len(edits)))
    random.Random(seed).shuffle(order)
    # Revisit some old inputs after many unrelated writes to the same cache.
    order = [0, *order, 0, *order[:7]]
    for step, mask in enumerate(order):
        sources = originals.copy()
        for i, (path, old, new) in enumerate(edits):
            if mask & (1 << i):
                if old not in sources[path]:
                    raise ValueError(f"edit {i} missing from {path.name}")
                sources[path] = sources[path].replace(old, new, 1)
        for path, text in sources.items():
            path.write_text(text)
        n = workers[step % len(workers)]
        case = f"step-{step}-mask-{mask}"
        with tempfile.TemporaryDirectory(dir=root) as fresh:
            want = run(reference, root, units, case + "-fresh", Path(fresh), "4", html=True)
        got = run(binary, root, units, f"{case}-workers-{n}", root / "history", str(n), html=True)
        for suffix, a, b in zip((".hex", ".map", ".lst", ".html"), want, got):
            if a != b:
                raise AssertionError(f"{case} with {n} workers changed {suffix}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("reference", help="compiler for fresh links")
    parser.add_argument("binary", help="compiler using the rolling cache")
    parser.add_argument("--channels", type=int, default=96)
    parser.add_argument("--workers", type=int, nargs="+", default=[1, 4, 8])
    parser.add_argument("--seed", type=int, default=8051)
    args = parser.parse_args()
    if args.channels < 17 or min(args.workers) <= 0:
        parser.error("use at least 17 channels and positive worker counts")
    with tempfile.TemporaryDirectory() as tmp:
        history(args.reference, args.binary, Path(tmp), args.channels, args.workers, args.seed)
