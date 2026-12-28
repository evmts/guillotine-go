"""Check the fleet trace contract against real workload executions."""
import json
import re
import subprocess
import sys
import tempfile
from collections import Counter
from pathlib import Path

binary = sys.argv[1]
paths = sys.argv[2:] or [f"/tmp/workloads/{name}.json" for name in
                         ("factorial", "loop_staticcall", "loop_storage",
                          "loop_transient_storage", "precompile_sha256")]

# A positional argument stops flag parsing and would silently hide --mode.
args = [binary, "--workload", paths[0] if sys.argv[2:] else "factorial"]
bad = subprocess.run(args + ["extra", "--mode", "cold"], capture_output=True)
assert bad.returncode != 0 and not bad.stdout and b'unexpected argument "extra"' in bad.stderr, bad
cold = json.loads(subprocess.check_output(
    args + ["--mode", "cold", "--warmup", "0", "--min-samples", "1", "--target-ms", "0"]))
assert cold["mode"] == "cold"

word = re.compile(r"0x(?:0|[1-9a-f][0-9a-f]{0,63})")
for path in paths:
    args = [binary, "--workload", path, "--warmup", "3"]
    lines = [json.loads(line) for line in subprocess.check_output(
        args + ["--trace", "-"]).splitlines()]
    summary = lines.pop()
    assert summary["summary"] is True and summary["steps"] == len(lines)
    assert summary["engine"] == "guillotine-go"
    ops, triples, history = Counter(), Counter(), []
    for i, row in enumerate(lines):
        assert row["step"] == i and 0 <= row["op"] <= 255
        assert all(type(row[k]) is int and row[k] >= 0 for k in
                   ("step", "pc", "op", "gas", "gasCost", "depth", "memSize", "refund"))
        assert row["memSize"] % 32 == 0 and row["tier"] in (0, 1)
        assert isinstance(row["stack"], list) and all(word.fullmatch(v) for v in row["stack"])
        name, depth = row["opName"], row["depth"]
        assert re.fullmatch("[A-Z][A-Z0-9]*", name) and 0 < depth <= len(history) + 1
        del history[depth:]
        if len(history) < depth:
            history.append([])
        recent = history[-1]
        recent.append(name)
        ops[name] += 1
        if len(recent) == 3:
            triples[",".join(recent)] += 1
            recent.pop(0)
    for mode in ("cold", "warm"):
        with tempfile.TemporaryDirectory() as directory:
            dest = Path(directory, "profile.json")
            assert subprocess.check_output(args + ["--trace-profile", dest, "--mode", mode]) == b""
            profile = json.loads(dest.read_bytes())
        assert profile["schema_version"] == 1 and profile["mode"] == mode
        for k in ("engine", "workload", "success", "gas_used", "output_hex"):
            assert profile[k] == summary[k], k
        for k in ("total_dispatches", "tier0_ops", "tier1_ops", "tier_promotions",
                  "blocks_compiled", "compile_ns", "jumpdest_proofs"):
            assert type(profile[k]) is int and profile[k] >= 0, k
        assert profile["wall_ns"] > 0
        assert profile["tier0_ops"] + profile["tier1_ops"] == profile["total_evm_ops"] == len(lines)
        for k in ("top_opcodes", "top_trigrams", "top_fusions"):
            rows = profile[k]
            assert rows == sorted(rows, key=lambda r: (-r[1], r[0]))
            assert all(isinstance(label, str) and count > 0 for label, count in rows)
        assert dict(profile["top_opcodes"]) == ops and dict(profile["top_trigrams"]) == triples
        for prefix, names in {"sload": ["SLOAD"], "sstore": ["SSTORE"], "tload": ["TLOAD"],
                              "tstore": ["TSTORE"], "keccak": ["KECCAK256"], "call": ["CALL", "STATICCALL", "CALLCODE", "DELEGATECALL"],
                              "create": ["CREATE", "CREATE2"], "log": [f"LOG{i}" for i in range(5)]}.items():
            assert profile[prefix + "_count"] == sum(ops[name] for name in names)
        assert all(re.fullmatch("0x[0-9a-f]{2,}", a) and c > 0 for a, c in profile["precompile_calls"].items())
        if Path(path).stem == "factorial":
            assert profile["tier1_ops"] and profile["top_fusions"]
        if Path(path).stem == "precompile_sha256":
            assert profile["precompile_calls"].get("0x02", 0) > 0
    print(f"{path}: {len(lines)} steps, both profiles verified", flush=True)
