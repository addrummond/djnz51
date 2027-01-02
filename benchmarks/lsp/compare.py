#!/usr/bin/env python3
"""Compare two local djnz51 binaries on the language server's fixtures."""
import argparse
import hashlib
import math
import os
from pathlib import Path
import signal
import statistics
import subprocess
import tempfile
import time


def timeout(*_):
    raise TimeoutError("compiler did not exit within 120 seconds")


def measure(binaries, name, flags, samples):
    print(name, flush=True)
    times = [[], []]
    env = dict(os.environ, DJNZ51_CACHE="off", GOMAXPROCS="4", SOURCE_DATE_EPOCH="0")
    with tempfile.TemporaryDirectory() as temp:
        image = Path(temp) / (name + ".hex")
        args = ["-o", image, *flags]
        expected = None
        for pair in range(samples + 1):
            for index in ([0, 1] if pair % 2 == 0 else [1, 0]):
                files = [image, Path(str(image) + ".lst"), Path(str(image) + ".map")]
                for file in files:
                    file.unlink(missing_ok=True)
                # Popen.wait(timeout=...) polls in intervals up to 50 ms on
                # POSIX. Use a blocking wait and an independent watchdog.
                command = [binaries[index], *args]
                root = Path(__file__).resolve().parents[2]
                signal.alarm(120)
                try:
                    start = time.monotonic_ns()
                    subprocess.run(command, check=True, env=env, cwd=root)
                    elapsed = (time.monotonic_ns() - start) / 1e6
                finally:
                    signal.alarm(0)
                if pair:  # first pair warms the OS file cache
                    times[index].append(elapsed)
                outputs = {f.name: hashlib.sha256(f.read_bytes()).hexdigest() for f in files}
                if expected is None:
                    expected = outputs
                elif outputs != expected:
                    raise RuntimeError(f"output mismatch {outputs} vs {expected}")
    for path, checksum in expected.items():
        print(path, checksum)
    medians = [statistics.median(samples) for samples in times]
    print(f"median ms over {samples} pairs, baseline {medians[0]:.2f}, "
          f"candidate {medians[1]:.2f}, delta {(medians[1]/medians[0]-1):+.1%}", flush=True)
    # Exact distribution-free confidence interval for the median paired change.
    # The number of observations below the true median is Binomial(n, 1/2).
    deltas = sorted(new / old - 1 for old, new in zip(*times))
    tail = 0
    k = 0
    while tail + math.comb(samples, k) <= 2**samples // 40:
        tail += math.comb(samples, k)
        k += 1
    if k:
        print(f"median paired change {statistics.median(deltas):+.1%}, "
              f"95% interval [{deltas[k-1]:+.1%}, {deltas[-k]:+.1%}]", flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("baseline", type=Path)
    parser.add_argument("candidate", type=Path)
    parser.add_argument("--samples", type=int, default=20)
    args = parser.parse_args()
    if args.samples <= 0:
        parser.error("use a positive sample count")
    signal.signal(signal.SIGALRM, timeout)
    binaries = [args.baseline.resolve(), args.candidate.resolve()]
    measure(binaries, "pixels", ["-target", "efm8sb1", "benchmarks/pixels/main.c",
                                 "benchmarks/pixels/pixels.c"], args.samples)
    measure(binaries, "digits", ["-target", "efm8bb3", "-max-threads", "2",
                                "benchmarks/threads/digits.c"], args.samples)


if __name__ == "__main__":
    main()
