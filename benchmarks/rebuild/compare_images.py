"""Compare linked SB1 programs, including startup, across two compiler builds."""
import argparse
import json
from pathlib import Path
import subprocess
import tempfile


BENCHMARKS = Path(__file__).resolve().parents[1]
PROGRAMS = {
    name: [name + ".c"] for name in
    ("debounce", "sampling", "primes", "filter", "temperature", "jpeg_block",
     "png_row", "cubic_midpoint", "fractional_step", "frame_tag", "window_flags",
     "sector_offset", "sample_packet")
}
for name in ("format", "pixels"):
    PROGRAMS[name] = [f"{name}/main.c", f"{name}/{name}.c"]
PROGRAMS["combined"] = ["combined/main.c", "format/format.c", "pixels/pixels.c"]


def measure(compiler, units, out, verify=False):
    includes = sorted({str(Path(unit).parent) for unit in units[1:]})
    flags = ["-semihosting"] if units[0] == "primes.c" else []
    if verify:
        flags.append("-html")
        for artifact in out.parent.glob(out.name + "*"):
            artifact.unlink()
    subprocess.run([compiler, "-target", "efm8sb10f8g", "-o", out,
                    *flags, *["-I" + folder for folder in includes], *units],
                   cwd=BENCHMARKS, check=True)
    layout = json.loads(out.with_suffix(".hex.map").read_bytes())
    flash = sum(int(line[1:3], 16) for line in out.read_bytes().splitlines()
                if line[7:9] == b"00")
    return flash, layout["RAM"], layout["Stack"]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("before", type=Path)
    parser.add_argument("after", type=Path)
    parser.add_argument("--verify", action="store_true",
                        help="require identical HEX, map, listing and HTML")
    args = parser.parse_args()
    print("program,flash_before,flash_after,delta,ram_before,ram_after,stack_before,stack_after")
    with tempfile.TemporaryDirectory() as tmp:
        out = Path(tmp) / "image.hex"
        for name, units in PROGRAMS.items():
            a, ram_a, stack_a = measure(args.before.resolve(), units, out, args.verify)
            if args.verify:
                expected = {p: p.read_bytes() for p in
                            (Path(str(out) + ext) for ext in ("", ".map", ".lst", ".html"))}
            b, ram_b, stack_b = measure(args.after.resolve(), units, out, args.verify)
            if args.verify:
                for path, content in expected.items():
                    if content != path.read_bytes():
                        raise AssertionError(f"{name}: {path.name} changed")
            print(name, a, b, b - a, ram_a, ram_b, stack_a, stack_b, sep=",", flush=True)


if __name__ == "__main__":
    main()
