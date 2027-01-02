"""Check regression-test sensitivity using Go source overlays in temporary storage."""

import json
from pathlib import Path
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[1]

# Source, unique anchor, replacement, package, named test and diagnostic.
CASES = {
    "liveness": ("mcs51/forward.go", "opJNB, opJBC, opCJNE", "opJNB, opCJNE",
                 "mcs51", "TestRobustDeadRegisters/JBC/R2", "register branch mismatch"),
    "carry": ("mcs51/peephole.go", "nodes[j].op = opADDR", "nodes[j].op = opADDCR",
              "mcs51", "TestRobustPeepholes/carry", "carry mismatch"),
    "alias": ("ir/restrict.go", "delete(loads, k)", "_ = k",
              "ir", "TestRestrictedLoads/same_root", "reuse=true, want false"),
    "restore": ("mcs51/irqsave.go", "out.emit(opPOP, saved[j-1])",
                "out.emit(opPOP, saved[0])",
                "sim", "TestLiveTimerPreemption", "registers changed"),
    "stride": ("ir/array.go", "Value: uint64(width), Line: at.Line",
               "Value: uint64(width-1), Line: at.Line",
               "mcs51", "TestRobustStride", "row 1 got"),
    "volatile": ("ir/restrict.go", "if i.Volatile || i.Atomic != nil",
                 "if i.Atomic != nil", "ir", "TestRestrictedLoads/volatile", "reuse=true, want false"),
    "memo": ("ir/evaluate.go", "key.args[k] = a.bits", "key.args[k] = 0",
             "mcs51", "TestRobustMemo", "memo values"),
}


def run(package, name, overlay=None):
    pattern = "/".join(f"^{part}$" for part in name.split("/"))
    args = ["go", "test", "-count=1", "-json", "-timeout=45s", "-run", pattern]
    if overlay:
        args.append(f"-overlay={overlay}")
    result = subprocess.run(args + ["./internal/" + package], cwd=ROOT, timeout=120,
                            stdout=subprocess.PIPE, text=True)
    events = [json.loads(line) for line in result.stdout.splitlines()]
    actions = [e["Action"] for e in events if e.get("Test") == name]
    log = "".join(e.get("Output", "") for e in events if e.get("Test") == name)
    return result.returncode, actions, log


def check(directory, case):
    source, anchor, replacement, package, name, diagnostic = case
    original = ROOT / "internal" / source
    code = original.read_text()
    if code.count(anchor) != 1:
        return "obsolete or ambiguous anchor"
    status, actions, log = run(package, name)
    if status or "pass" not in actions:
        return f"baseline failed or missing: {log}"
    modified = directory / original.name
    modified.write_text(code.replace(anchor, replacement))
    overlay = directory / "overlay.json"
    overlay.write_text(json.dumps({"Replace": {str(original): str(modified)}}))
    status, actions, log = run(package, name, overlay)
    if status == 1 and "fail" in actions and diagnostic in log:
        return "detected"
    return f"survived or unexpected failure: {actions} {log}"


if __name__ == "__main__":
    failed = []
    for label, case in CASES.items():
        with tempfile.TemporaryDirectory() as tmp:
            result = check(Path(tmp), case)
        print(label, result, flush=True)
        if result != "detected":
            failed.append(label)
    if failed:
        raise SystemExit(f"Investigate {failed}")
