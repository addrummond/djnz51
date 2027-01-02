#!/usr/bin/env python3
"""Exercise a built extension in a real, isolated Zed on Linux under Xvfb."""

import json
import os
from pathlib import Path
import shlex
import signal
import subprocess
import sys
import tarfile
import tempfile
import threading
import time


def relay(server, directory):
    """Forward the real editor traffic. Record only the fixture's lifecycle."""
    child = subprocess.Popen([server], stdin=subprocess.PIPE, stdout=subprocess.PIPE)
    marker = Path(directory)

    def pump(reader, writer):
        while True:
            header = bytearray()
            size = None
            while True:
                line = reader.readline()
                if not line:
                    writer.close()
                    return
                header.extend(line)
                if line == b"\r\n":
                    break
                key, value = line.split(b":", 1)
                if key.lower() == b"content-length":
                    size = int(value)
            body = reader.read(size)
            msg = json.loads(body)
            method = msg.get("method")
            params = msg.get("params") or {}
            if method == "textDocument/definition" and params["textDocument"]["uri"].endswith("/main.c"):
                (marker / "definition").touch()
            result = msg.get("result")
            if (isinstance(result, dict) and result.get("uri", "").endswith("/value.h")
                    and result["range"]["start"] == {"line": 0, "character": 8}):
                (marker / "macro-location").touch()
            if method == "workspace/didChangeWatchedFiles":
                (marker / "watched").touch()
            if method in ("textDocument/didOpen", "textDocument/didChange"):
                if params["textDocument"]["uri"].endswith("/main.c"):
                    (marker / method.split("/")[-1]).touch()
                if params["textDocument"]["uri"].endswith("/value.h"):
                    (marker / ("header-" + method.split("/")[-1])).touch()
            if method == "textDocument/publishDiagnostics" and params["uri"].endswith("/main.c"):
                if any(d.get("source") == "djnz51" and "zed_fixture" in d["message"]
                       for d in params["diagnostics"]):
                    (marker / "reported").touch()
                if any(d.get("source") == "djnz51" and "zed_switched" in d["message"]
                       for d in params["diagnostics"]):
                    (marker / "switched").touch()
                if any(d.get("source") == "djnz51" and "zed_header" in d["message"]
                       for d in params["diagnostics"]):
                    (marker / "caller").touch()
                if not params["diagnostics"] and (marker / "didChange").exists():
                    (marker / "cleared").touch()
            writer.write(header + body)
            writer.flush()

    threading.Thread(target=pump, args=(sys.stdin.buffer, child.stdin), daemon=True).start()
    pump(child.stdout, sys.stdout.buffer)
    return child.wait()


def smoke(root, zed, server, override):
    extension = Path(__file__).resolve().parent
    project = root / "project"
    project.mkdir()
    (project / "djnz51.toml").write_text('target="efm8bb3"\nsources=["main.c"]\n')
    src = project / "main.c"
    header = project / "value.h"
    valid = "#define VALUE 1\n"
    header.write_text(valid)
    initial = ('#include "value.h"\nint x=VALUE;\n#ifndef VALUE\n#error zed_header\n'
               '#elif defined(__EFM8BB3__)\n#error zed_fixture\n#else\n#error zed_switched\n#endif\n')
    src.write_text(initial)
    data = root / "data/zed"
    installed = data / "extensions/installed"
    installed.mkdir(parents=True)
    with tarfile.open(extension / "target/djnz51-zed.tar.gz") as package:
        package.extractall(installed, filter="data")
    (data / "config").mkdir()
    settings = {
        "session": {"trust_all_worktrees": True},
        "telemetry": {"diagnostics": False, "metrics": False},
        "auto_update": False,
    }
    (data / "config/settings.json").write_text(json.dumps(settings))
    (project / ".zed").mkdir()
    (project / ".zed/settings.json").write_text(json.dumps({
        "file_types": {"C": ["*.h"]},
        "languages": {"C": {"language_servers": ["djnz51"]}}
    }))
    proxy = root / ("observe" if override else "djnz51-lsp")
    command = [sys.executable, str(Path(__file__).resolve()), "--relay", server, str(root)]
    proxy.write_text("#!/bin/sh\nexec " + shlex.join(command) + "\n")
    proxy.chmod(0o700)
    env = dict(os.environ, XDG_CONFIG_HOME=str(root / "config"), XDG_DATA_HOME=str(root / "data"),
               XDG_CACHE_HOME=str(root / "cache"), ZED_ALLOW_EMULATED_GPU="1")
    if override:
        env["DJNZ51_LSP"] = str(proxy)
    else:
        env.pop("DJNZ51_LSP", None)
        env["PATH"] = str(root) + os.pathsep + env["PATH"]
    proc = subprocess.Popen([zed, "--foreground", "--user-data-dir", data, project, header, src],
                            env=env, start_new_session=True)
    try:
        def expect(event):
            deadline = time.monotonic() + 45
            while not (root / event).exists():
                if proc.poll() is not None or time.monotonic() >= deadline:
                    log = data / "logs/Zed.log"
                    if log.exists():
                        for line in log.read_text().splitlines():
                            if "djnz51" in line or "extension_host" in line or "trusted" in line:
                                print(line, file=sys.stderr)
                    raise RuntimeError("missing Zed event " + event)
                time.sleep(0.05)
            print("Zed", event, flush=True)

        expect("didOpen")
        expect("reported")
        expect("header-didOpen")
        (project / "djnz51.toml").write_text('target="efm8sb1"\nsources=["main.c"]\n')
        expect("watched")
        expect("switched")
        # Run under a dedicated Xvfb display. Focus only the fixture window.
        def wait_for_tab(wanted):
            try:
                subprocess.run(["xdotool", "search", "--sync", "--onlyvisible", "--name",
                                wanted.replace(".", "[.]"), "windowfocus", "--sync"],
                               timeout=10, check=True)
            except subprocess.TimeoutExpired:
                subprocess.run(["xdotool", "getwindowfocus", "getwindowname"], timeout=5)
                raise

        def select_buffer(wanted):
            # F12 can replace a preview tab. Ask this isolated Zed instance
            # to reopen the file without assuming any specific tab order.
            subprocess.run([zed, "--user-data-dir", data, "--existing", project / wanted],
                           env=env, timeout=10, check=True)
            wait_for_tab(wanted)

        def keys(*names):
            subprocess.run(["xdotool", "key", *names], timeout=10, check=True)

        # Navigate from VALUE on the second line to its header definition.
        # Require the server's result and the visible tab change.
        select_buffer("main.c")
        keys("ctrl+Home", "Down", "End", "Left", "Left", "F12")
        expect("definition")
        expect("macro-location")
        wait_for_tab("value.h")
        keys("ctrl+a", "BackSpace")
        expect("header-didChange")
        expect("caller")
        assert header.read_text() == valid, "unexpected header save"
        select_buffer("main.c")
        keys("ctrl+a", "BackSpace")
        expect("didChange")
        expect("cleared")
        assert src.read_text() == initial, "unexpected save"
    finally:
        if proc.poll() is None:
            os.killpg(proc.pid, signal.SIGTERM)
            try:
                proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                os.killpg(proc.pid, signal.SIGKILL)
                proc.wait()


if __name__ == "__main__":
    if sys.argv[1:2] == ["--relay"]:
        sys.exit(relay(*sys.argv[2:]))
    if len(sys.argv) != 3:
        sys.exit("usage: xvfb-run -a dbus-run-session -- python3 smoke.py /path/to/zed /path/to/djnz51-lsp")
    for override in (False, True):
        print("Zed using", "DJNZ51_LSP" if override else "PATH", flush=True)
        with tempfile.TemporaryDirectory() as temp:
            smoke(Path(temp), sys.argv[1], str(Path(sys.argv[2]).resolve()), override)
