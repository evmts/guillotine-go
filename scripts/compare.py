"""Verify both modes against the reference and time them. Run inside NEED_BENCH=1 cf_run.sh.

Each round runs the reference, the build under test and an optional baseline
build back to back for every workload and mode, so that all three see the same
machine conditions. The summary reports the median over rounds.
"""
import argparse
import json
import math
from pathlib import Path
from statistics import median
import subprocess

def measure(binary, engine, path, mode, samples, warmup):
    args = [binary, "--workload", str(path), "--engine", engine, "--mode", mode,
            "--min-samples", str(samples), "--max-samples", str(samples),
            "--warmup", str(warmup), "--target-ms", "0"]
    row = json.loads(subprocess.check_output(args))
    if (row["status"], row["engine"], row["mode"], row["samples" if engine == "guillotine-go" else "sample_count"]) != ("ok", engine, mode, samples):
        raise ValueError(f"invalid result for {path.name} {mode}: {row}")
    return row

def geomean(values):
    return math.exp(sum(map(math.log, values)) / len(values))

def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--binary", default="/tmp/guillotine-go-bench")
    parser.add_argument("--baseline")
    parser.add_argument("--samples", type=int, default=3)
    parser.add_argument("--warmup", type=int, default=2)
    parser.add_argument("--rounds", type=int, default=1)
    args = parser.parse_args()
    root = Path("/tmp/workloads")
    entries = json.loads((root / "manifest.json").read_bytes())["workloads"]
    if len(entries) != 45 or len({w["file"] for w in entries}) != 45:
        raise ValueError("expected 45 distinct manifest entries")
    times = {}  # (workload, mode) -> engine -> one median per round
    failed = False
    for number in range(1, args.rounds + 1):
        passed = 0
        for w in entries:
            for mode in ("cold", "warm"):
                def run(binary, engine):
                    return measure(binary, engine, root / w["file"], mode, args.samples, args.warmup)
                ref = run("/tmp/bins/guillotine-compare", "guillotine")
                result = run(args.binary, "guillotine-go")
                rows = [result]
                if args.baseline:
                    rows.append(run(args.baseline, "guillotine-go"))
                diff = {k: [r.get(k) for r in [ref, *rows]] for k in
                        ("workload", "success", "gas_used", "output_hex")
                        if any(r.get(k) != ref.get(k) for r in rows)}
                if not diff:
                    passed += 1
                cell = times.setdefault((w["name"], mode), {"zig": [], "go": [], "before": []})
                cell["zig"].append(ref["median_ns"])
                cell["go"].append(result["median_ns"])
                if args.baseline:
                    cell["before"].append(rows[-1]["median_ns"])
                print(json.dumps(dict(round=number, workload=w["name"], mode=mode, diff=diff,
                                      zig_ns=ref["median_ns"], go_ns=result["median_ns"],
                                      before_ns=rows[-1]["median_ns"] if args.baseline else None)), flush=True)
        print(f"round={number} parity={passed}/90", flush=True)
        failed = failed or passed != 90

    def cell(name, mode, engine):
        values = times[(name, mode)][engine]
        return median(values) if values else None

    head = "| Workload | Before cold | After cold | Zig cold | Before warm | After warm | Zig warm |"
    print("\n" + head + "\n| --- | ---: | ---: | ---: | ---: | ---: | ---: |")
    for w in entries:
        cols = [cell(w["name"], mode, engine) for mode in ("cold", "warm") for engine in ("before", "go", "zig")]
        print(f"| `{w['name']}` | " + " | ".join("n/a" if c is None else f"{round(c):,}" for c in cols) + " |")
    print()
    for mode in ("cold", "warm"):
        go = [cell(w["name"], mode, "go") / cell(w["name"], mode, "zig") for w in entries]
        line = f"{mode}: after/zig geomean {geomean(go):.2f}"
        if args.baseline:
            before = [cell(w["name"], mode, "before") / cell(w["name"], mode, "zig") for w in entries]
            speedup = [cell(w["name"], mode, "before") / cell(w["name"], mode, "go") for w in entries]
            line += (f", before/zig geomean {geomean(before):.2f}, before/after geomean {geomean(speedup):.2f}, "
                     f"faster in {sum(s > 1 for s in speedup)} of 45")
        print(line, flush=True)
    return failed

if __name__ == "__main__":
    raise SystemExit(main())
