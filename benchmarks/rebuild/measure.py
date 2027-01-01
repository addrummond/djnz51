"""Measure separate CLI processes with an isolated baseline cache per edit."""
import argparse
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
#include <stdint.h>
#define LIMIT 123
extern volatile uint8_t sample, result;
extern const uint8_t table[8];
""")
    units = []
    for start in range(0, count, 16):
        unit = root / f"channels{start}.c"
        units.append(unit)
        code = ['#include "config.h"']
        for i in range(start, min(start + 16, count)):
            code.append(f"""
void channel{i}(void) {{
    uint8_t x = sample + {17 + i % 223};
    if (x < LIMIT) x ^= table[x & 7];
    result = x + {i % 251};
}}""")
        unit.write_text("\n".join(code) + "\n")
    main = root / "main.c"
    declarations = "".join(f"void channel{i}(void);\n" for i in range(count))
    calls = "".join(f"channel{i}();\n" for i in range(count))
    main.write_text("""
#include <stdint.h>
volatile uint8_t sample, result;
const uint8_t table[8] = {1,2,3,4,5,6,7,8};
""" + declarations + "void main(void) { for (;;) {\n" + calls + "} }\n")
    return [main, *units]


def run(binary, root, units, name, home, workers=None, html=False, disabled=False):
    image = root / "image.hex"
    env = dict(os.environ, HOME=str(home), XDG_CACHE_HOME=str(home / "cache"),
               DJNZ51_STATS="1", DJNZ51_CACHE="off" if disabled else "")
    if workers:
        env["GOMAXPROCS"] = workers
    cmd = [binary, "-target", "efm8ub2", "-o", image]
    extensions = ["", ".map", ".lst"]
    if html:
        cmd.append("-html")
        extensions.append(".html")
    cmd.extend(units)
    outputs = [Path(str(image) + ext) for ext in extensions]
    for path in outputs:
        path.unlink(missing_ok=True)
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
    if disabled:
        assert stats["read_bytes"] == stats["cache_bytes"] == 0, name
        assert stats["cache_write"]["calls"] == 0, name
    artifacts = [path.read_bytes() for path in outputs]
    layout = json.loads(artifacts[1])
    stats.update(ram=layout["RAM"], stack=layout["Stack"],
                 flash=sum(int(line[1:3], 16) for line in artifacts[0].splitlines()
                           if line[7:9] == b"00"))
    print(json.dumps(stats), flush=True)
    return artifacts


def measure(binary, root, count, verify, fresh_workers=None, html=False, matrix=False):
    units = firmware(root, count)
    seed = root / "baseline"
    base = run(binary, root, units, "cold", seed, html=html)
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
        got = run(binary, root, units, name, home, html=html)
        if name == "unchanged":
            assert got == base
        elif verify or matrix:
            assert (got[0] == base[0]) == (name == "lines"), name
            for suffix in (("-fresh", "-off") if matrix else ("-fresh",)):
                check = name + suffix
                expected = run(binary, root, units, check, root / check,
                               fresh_workers, html, disabled=suffix == "-off")
                if got != expected:
                    raise AssertionError(check)
        path.write_text(source)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary")
    parser.add_argument("count", type=int)
    parser.add_argument("--verify", action="store_true", help="check against empty cache")
    parser.add_argument("--cache-matrix", action="store_true",
                        help="verify each edit with empty and disabled persistent caches")
    parser.add_argument("--html", action="store_true", help="generate and compare HTML")
    args = parser.parse_args()
    with tempfile.TemporaryDirectory() as tmp:
        measure(args.binary, Path(tmp), args.count, args.verify,
                os.getenv("FRESH_GOMAXPROCS"), args.html, args.cache_matrix)
