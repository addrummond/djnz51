"""Check a raw digits.c UART capture starting at reset."""

import math
import re
import sys

# Truncate the host constants to the number of places printed by the board.
expected = {b'e': str(math.e)[:14].encode(), b'pi': str(math.pi)[:14].encode()}
counts = {name: 0 for name in expected}
waits = 0
for number, line in enumerate(sys.stdin.buffer, 1):
    match = re.fullmatch(rb'(e|pi)([0-9])([ *])([0-9]\.[0-9]{12})\r\n', line)
    if not match:
        raise SystemExit(f'Bad framing on line {number}: {line!r}')
    name, seq, separator, digits = match.groups()
    if digits != expected[name] or int(seq) != counts[name] % 10:
        raise SystemExit(f'Wrong digits or sequence on line {number}: {line!r}')
    counts[name] += 1
    waits += separator == b'*'

print(f"e {counts[b'e']}, pi {counts[b'pi']}, contended writes {waits}")
if min(counts.values()) < 2 or not waits:
    raise SystemExit('Need repeated output from both threads and at least one lock wait')
