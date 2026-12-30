"""Measure separate CLI processes with an isolated baseline cache per edit."""
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import time


def firmware(root, count):
    # Independent sensor channels with shared configuration and single-use
    # helpers exercise inlining, code sharing and page placement together.
    (root / "config.h").write_text("""
#define LIMIT 123
extern volatile unsigned char sample, result;
extern const unsigned char table[8];
""")
    units = []
    for start in range(0, count, 16):
        unit = root / f"channels{start}.c"
        units.append(unit)
        code = ['#include "config.h"']
        for i in range(start, min(start + 16, count)):
            code.append(f"""
void channel{i}(void) {{
    unsigned char x = sample + {17 + i % 223};
    if (x < LIMIT) x ^= table[x & 7];
    result = x + {i % 251};
}}""")
        unit.write_text("\n".join(code) + "\n")
    main = root / "main.c"
    declarations = "".join(f"void channel{i}(void);\n" for i in range(count))
    calls = "".join(f"channel{i}();\n" for i in range(count))
    main.write_text("""
volatile unsigned char sample, result;
const unsigned char table[8] = {1,2,3,4,5,6,7,8};
""" + declarations + "void main(void) { for (;;) {\n" + calls + "} }\n")
    return [main, *units]


def run(binary, root, units, name, home, workers=None):
    image = root / "image.hex"
    env = dict(os.environ, HOME=str(home), XDG_CACHE_HOME=str(home / "cache"),
               DJNZ51_STATS="1")
    if workers:
        env["GOMAXPROCS"] = workers
    cmd = [binary, "-target", "efm8ub2", "-o", image, *units]
    with tempfile.TemporaryFile() as log:
        start = time.monotonic()
        with subprocess.Popen(cmd, env=env, stderr=log) as child:
            _, status, usage = os.wait4(child.pid, 0)
            child.returncode = os.waitstatus_to_exitcode(status)
        elapsed = time.monotonic() - start
        log.seek(0)
        lines = log.read().decode()
    if child.returncode:
        raise RuntimeError(lines)
    stats = json.loads(lines.splitlines()[-1])
    if name in ("unchanged", "lines", "table"):
        assert stats["candidates"] == 0, name
    if "probe_hits" in stats:
        outcomes = ("emitted", "probe_hits", "pruned", "failed")
        assert stats["candidates"] == sum(stats[k] for k in outcomes)
    stats.update(case=name, seconds=elapsed, cpu=usage.ru_utime + usage.ru_stime,
                 cache_bytes=sum(f.stat().st_size for f in home.rglob("*.cache")),
                 rss_bytes=usage.ru_maxrss * (1 if sys.platform == "darwin" else 1024),
                 sha256=hashlib.sha256(image.read_bytes()).hexdigest())
    print(json.dumps(stats), flush=True)
    return [Path(str(image) + ext).read_bytes() for ext in ("", ".map", ".lst")]


def measure(binary, root, count, verify, fresh_workers=None):
    units = firmware(root, count)
    seed = root / "baseline"
    base = run(binary, root, units, "cold", seed)
    cases = [
        ("unchanged", units[0], "", ""),
        ("lines", units[1], "void channel0", "\nvoid channel0"),
        ("table", units[0], "6,7,8", "6,7,9"),
        # One new immediate and one that already occurs in another channel.
        ("distinct", units[1], "sample + 17;", "sample + 251;"),
        ("constant", units[1], "sample + 17;", "sample + 18;"),
        ("body", units[1], "x < LIMIT", "x < LIMIT && x > 10"),
        ("header", root / "config.h", "LIMIT 123", "LIMIT 115"),
    ]
    for name, path, old, new in cases:
        source = path.read_text()
        assert old in source
        path.write_text(source.replace(old, new, 1))
        home = root / name
        shutil.copytree(seed, home)
        got = run(binary, root, units, name, home)
        if name == "unchanged":
            assert got == base
        elif verify:
            assert (got[0] == base[0]) == (name == "lines"), name
            assert got == run(binary, root, units, name + "-fresh",
                              root / (name + "-fresh"), fresh_workers), name
        path.write_text(source)


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as tmp:
        measure(sys.argv[1], Path(tmp), int(sys.argv[2]), "--verify" in sys.argv,
                os.getenv("FRESH_GOMAXPROCS"))
