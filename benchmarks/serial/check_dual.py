"""Check dual.c UART and C2 captures, including the final short record."""

import sys


def check(path):
    with open(path, "rb") as stream:
        for i in range(200000):
            expected = bytes((48 + (i >> 12), 48 + ((i >> 6) & 63), 48 + (i & 63), 10))
            record = stream.read(4)
            if record != expected:
                raise SystemExit(f"{path} record {i}: got {record!r}, expected {expected!r}")
        if stream.read(3) != b"!\n":
            raise SystemExit(f"{path}: missing end marker or trailing bytes")
    print(f"{path}: 200000 records and end marker verified")


if __name__ == "__main__":
    if len(sys.argv) != 3:
        raise SystemExit("usage: check_dual.py uart.bin c2.bin")
    for path in sys.argv[1:]:
        check(path)
