#!/usr/bin/env python3
"""Time real stdio round trips on disposable projects. Requires Linux /proc."""
import argparse
from collections import defaultdict
import json
import math
from pathlib import Path
import shutil
import signal
import statistics
import subprocess
import tempfile
import time


def timeout(*_):
    raise TimeoutError("no matching response within 15 seconds")


class Client:
    def __init__(self, process, path, text, timings):
        self.process = process
        self.uri = path.as_uri()
        self.text = text
        self.timings = timings

    def send(self, method, params, number=None):
        msg = dict(jsonrpc="2.0", method=method, params=params)
        if number is not None:
            msg["id"] = number
        body = json.dumps(msg).encode()
        self.process.stdin.write(f"Content-Length: {len(body)}\r\n\r\n".encode() + body)
        self.process.stdin.flush()

    def receive(self, match):
        stream = self.process.stdout
        signal.alarm(15)
        try:
            while True:
                headers = {}
                while True:
                    line = stream.readline()
                    if not line:
                        raise RuntimeError("unexpected EOF")
                    if line == b"\r\n":
                        break
                    key, value = line.decode().split(":", 1)
                    headers[key.lower()] = value.strip()
                msg = json.loads(stream.read(int(headers["content-length"])))
                if "error" in msg:
                    raise RuntimeError(msg["error"])
                if match(msg):
                    return msg
        finally:
            signal.alarm(0)

    def rpc(self, method, params):
        self.send(method, params, 1)
        return self.receive(lambda msg: msg.get("id") == 1)["result"]

    def record(self, name, start):
        self.timings[name].append((time.monotonic_ns() - start) / 1e6)

    def diagnostics(self, version, broken=False):
        msg = self.receive(lambda m: m.get("method") == "textDocument/publishDiagnostics"
                           and m["params"]["uri"] == self.uri
                           and m["params"].get("version") == version)
        issues = msg["params"]["diagnostics"]
        if broken:
            if len(issues) == 1 and issues[0]["source"] == "djnz51" and issues[0]["severity"] == 1:
                return
        elif not issues:
            return
        raise RuntimeError(f"unexpected diagnostics {issues}")

    def edit(self, version, broken):
        # Force the entire frontend through type checking, including the headers.
        source = self.text
        if broken:
            source += "\nint lsp_probe(void) { return missing_name; }\n"
        start = time.monotonic_ns()
        self.send("textDocument/didChange", dict(textDocument=dict(uri=self.uri, version=version),
                  contentChanges=[dict(text=source)]))
        self.diagnostics(version, broken)
        self.record("edit to error" if broken else "edit to clear", start)

    def exercise(self, samples, marker):
        offset = self.text.rindex(marker) + len(marker) // 2
        before = self.text[:offset]
        col = len(before.split("\n")[-1].encode("utf-16-le")) // 2
        pos = dict(line=before.count("\n"), character=col)
        params = dict(textDocument=dict(uri=self.uri), position=pos)
        rss = []
        for i in range(samples):
            self.edit(2*i+2, True)
            self.edit(2*i+3, False)
            for method in ("hover", "completion"):
                start = time.monotonic_ns()
                result = self.rpc("textDocument/" + method, params)
                self.record(method, start)
                if method == "hover":
                    found = result and marker in result["contents"]["value"]
                else:
                    found = result and any(item["label"] == marker for item in result)
                if not found:
                    raise RuntimeError(f"{method} did not find {marker}")
            status = Path(f"/proc/{self.process.pid}/status").read_text().splitlines()
            rss.append(next(int(s.split()[1]) for s in status if s.startswith("VmRSS:")) / 1024)
        window = max(1, samples // 5)
        medians = [statistics.median(rss[i:i+window]) for i in range(0, samples, window)]
        print(f"RSS MiB after {samples*2} edits, medians per {window} pairs",
              " ".join(f"{value:.1f}" for value in medians), f"peak {max(rss):.1f}")


def measure(args, root, entry, config, marker):
    print(entry, flush=True)
    (root / "djnz51.toml").write_text(config)
    path = root / entry
    text = path.read_text()
    timings = defaultdict(list)
    for trial in range(args.cold):
        start = time.monotonic_ns()
        with subprocess.Popen([args.server.resolve()], cwd=root,
                              stdin=subprocess.PIPE, stdout=subprocess.PIPE) as proc:
            try:
                client = Client(proc, path, text, timings)
                client.rpc("initialize", dict(processId=None, rootUri=root.as_uri(), capabilities={}))
                client.record("launch to initialize", start)
                client.send("initialized", {})
                client.send("textDocument/didOpen", dict(textDocument=dict(
                    uri=client.uri, version=1, languageId="c", text=text)))
                client.diagnostics(1)
                client.record("launch to diagnostics", start)
                if trial == args.cold - 1:
                    client.exercise(args.samples, marker)
                client.rpc("shutdown", None)
                client.send("exit", None)
                if proc.wait(timeout=5):
                    raise RuntimeError("unclean exit")
            finally:
                if proc.poll() is None:
                    proc.kill()
    for label, values in timings.items():
        p95 = sorted(values)[math.ceil(.95*len(values))-1]
        print(f"{label} n={len(values)} median={statistics.median(values):.3f}ms p95={p95:.3f}ms")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("server", type=Path)
    parser.add_argument("--cold", type=int, default=30)
    parser.add_argument("--samples", type=int, default=100)
    args = parser.parse_args()
    if min(args.cold, args.samples) < 1:
        parser.error("use positive sample counts")
    signal.signal(signal.SIGALRM, timeout)
    with tempfile.TemporaryDirectory(prefix="lsp benchmark ") as temp:
        root = Path(temp).resolve()
        for sub in ("pixels", "threads", "common"):
            shutil.copytree(Path(__file__).resolve().parents[1] / sub, root / sub)
        measure(args, root, "pixels/main.c",
                'target="efm8sb1"\nsources=["pixels/main.c","pixels/pixels.c"]\n', "command")
        measure(args, root, "threads/digits.c",
                'target="efm8bb3"\nmax-threads=2\nsources=["threads/digits.c"]\n', "max_places")


if __name__ == "__main__":
    main()
