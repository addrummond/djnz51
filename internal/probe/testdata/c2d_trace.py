"""Decode a finite gpiomon capture of the SB1 Timer 2 fixture."""
import statistics
import sys


def decode(frame):
    if [edge for _, edge in frame] != [2, 1] * 32:
        return None
    word = 0
    for bit in range(32):
        width = frame[2 * bit + 1][0] - frame[2 * bit][0]
        if 0.00045 < width < 0.00082:
            word |= 1 << bit
        elif not 0.00009 < width < 0.00034:
            return None
    seq, inv_seq, sample, inv_sample = word.to_bytes(4, "little")
    if seq ^ inv_seq == sample ^ inv_sample == 255:
        return seq, sample
    return None


def report(path):
    with open(path) as f:
        events = [(float(t), int(e)) for t, e in map(str.split, f)]
    starts = [i for i, (t, e) in enumerate(events)
              if i and e == 2 and t - events[i - 1][0] > 0.0015]
    if len(starts) < 2:
        raise SystemExit("No complete frames")
    periods = []
    samples = []
    gaps = 0
    for a, b in zip(starts, starts[1:]):
        periods.append(events[b][0] - events[a][0])
        pair = decode(events[a:b])
        if pair is None:
            continue
        if samples and (pair[0] - samples[-1][0]) % 256 != 1:
            gaps += 1
        samples.append(pair)
    print(path, "valid", len(samples), "of", len(periods),
          "sequence discontinuities", gaps,
          "distinct samples", len({v for _, v in samples}),
          "median ms", statistics.median(periods) * 1000)
    print("First and last (sequence, sample)", samples[:4], samples[-4:])


if __name__ == "__main__":
    for path in sys.argv[1:]:
        report(path)
