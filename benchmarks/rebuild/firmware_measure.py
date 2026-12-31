"""Measure a private firmware checkout without modifying it or saving its output.

See docs/development/optimization-work/BRIEF.md. Run one measurement at a time.
"""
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


def run(compiler, root, home, label, workers):
    env = dict(os.environ, HOME=str(home), XDG_CACHE_HOME=str(home / "cache"),
               GOMAXPROCS=str(workers))
    out = root / "image.hex"
    cmd = [str(compiler), "-target", "efm8sb10f8g", "-DNDEBUG", "-Iinc",
           "-html", "-o", str(out),
           *[str(p.relative_to(root)) for p in sorted((root / "src").glob("*.c"))]]
    with tempfile.TemporaryFile() as log:
        start = time.monotonic()
        with subprocess.Popen(cmd, cwd=root, env=env, stdout=log, stderr=log) as child:
            _, status, usage = os.wait4(child.pid, 0)
            child.returncode = os.waitstatus_to_exitcode(status)
        elapsed = time.monotonic() - start
        log.seek(0)
        if child.returncode:
            raise RuntimeError(log.read().decode(errors="replace"))
    hashes = {suffix: hashlib.sha256(Path(str(out) + suffix).read_bytes()).hexdigest()
              for suffix in ("", ".map", ".lst")}
    layout = json.loads(Path(str(out) + ".map").read_bytes())
    # Count data records only. Intel HEX includes addresses and checksums.
    flash = sum(int(line[1:3], 16) for line in out.read_bytes().splitlines()
                if line[7:9] == b"00")
    result = dict(case=label, wall_seconds=elapsed,
                  flash_bytes=flash, ram_bytes=layout["RAM"], stack_bytes=layout["Stack"],
                  cpu_seconds=usage.ru_utime + usage.ru_stime,
                  peak_rss_bytes=usage.ru_maxrss * (1 if sys.platform == "darwin" else 1024),
                  hex_sha256=hashes[""])
    print(json.dumps(result), flush=True)
    return hashes


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("compiler", type=Path)
    parser.add_argument("firmware", type=Path)
    parser.add_argument("--edit-file", required=True, help="relative path of a semantic edit")
    parser.add_argument("--old", required=True)
    parser.add_argument("--new", required=True)
    parser.add_argument("--workers", type=int, default=4)
    args = parser.parse_args()
    compiler, firmware = args.compiler.resolve(), args.firmware.resolve()
    if args.old == args.new or not args.old:
        parser.error("the edit must change a nonempty string")
    edit_path = Path(args.edit_file)
    if edit_path.is_absolute() or ".." in edit_path.parts:
        parser.error("edit file must be relative to firmware")
    with tempfile.TemporaryDirectory(prefix="djnz51-firmware-") as tmp:
        root = Path(tmp) / "firmware"
        shutil.copytree(firmware, root, ignore=shutil.ignore_patterns(".git", ".cache"))
        source = root / edit_path
        original = source.read_bytes()
        old, new = args.old.encode(), args.new.encode()
        if original.count(old) != 1:
            parser.error("--old must occur exactly once in the edit file")
        base_home = Path(tmp) / "base"
        base = run(compiler, root, base_home, "cold", args.workers)
        warm = run(compiler, root, base_home, "unchanged", args.workers)
        if base != warm:
            raise RuntimeError("cold and unchanged outputs differ")
        edit_home = Path(tmp) / "edit"
        shutil.copytree(base_home, edit_home)
        source.write_bytes(original.replace(old, new, 1))
        edited = run(compiler, root, edit_home, "edit", args.workers)
        fresh = run(compiler, root, Path(tmp) / "fresh", "edit-fresh", args.workers)
        if edited != fresh:
            raise RuntimeError("incremental and cold edited outputs differ")
        if edited[""] == base[""]:
            raise RuntimeError("edit did not change HEX; choose a live semantic edit")


if __name__ == "__main__":
    main()
