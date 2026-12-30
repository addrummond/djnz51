"""Check a raw digits.c UART capture starting at reset."""

import argparse
import math
import re
import sys

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument('--places', type=int, choices=range(1, 13), default=12)
limit = parser.parse_args().places

# Truncate the host constants to the number of places printed by the board.
expected = {b'e': str(math.e)[:14].encode(), b'pi': str(math.pi)[:14].encode()}
counts = {name: 0 for name in expected}
capture = sys.stdin.buffer
for number in range(1, 2 * limit + 1):
    line = capture.readline()
    match = re.fullmatch(rb'(e |pi) ([0-9]\.[0-9]{1,12})\r\n', line)
    if not match:
        raise SystemExit(f'Bad framing on line {number}: {line!r}')
    name, digits = match.groups()
    name = name.rstrip()
    places = counts[name] + 1
    if places > limit or digits != expected[name][:2 + places]:
        raise SystemExit(f'Wrong digits or sequence on line {number}: {line!r}')
    counts[name] += 1

    if abs(counts[b'e'] - counts[b'pi']) > 2:
        raise SystemExit(f'Threads more than two places apart on line {number}')

if capture.readline() != b'Done.\r\n' or capture.read(1):
    raise SystemExit('Expected a single final Done. line')
print(f"e {counts[b'e']}, pi {counts[b'pi']}")
