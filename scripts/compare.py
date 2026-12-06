"""Verify both modes against the reference. Run inside NEED_BENCH=1 cf_run.sh."""
import argparse
import json
from pathlib import Path
import subprocess

def measure(binary, engine, path, mode, samples, warmup):
    args = [binary, "--workload", str(path), "--engine", engine, "--mode", mode,
            "--min-samples", str(samples), "--max-samples", str(samples),
            "--warmup", str(warmup), "--target-ms", "0"]
    row = json.loads(subprocess.check_output(args))
    if (row["status"], row["engine"], row["mode"], row["samples" if engine == "guillotine-go" else "sample_count"]) != ("ok", engine, mode, samples):
        raise ValueError(f"invalid result for {path.name} {mode}: {row}")
    return row

def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--binary", default="/tmp/guillotine-go-bench")
    parser.add_argument("--baseline")
    parser.add_argument("--samples", type=int, default=3)
    parser.add_argument("--warmup", type=int, default=2)
    args = parser.parse_args()
    root = Path("/tmp/workloads")
    entries = json.loads((root / "manifest.json").read_bytes())["workloads"]
    if len(entries) != 45 or len({w["file"] for w in entries}) != 45:
        raise ValueError("expected 45 distinct manifest entries")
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
            print(json.dumps(dict(workload=w["name"], mode=mode, diff=diff,
                                  zig_ns=ref["median_ns"], go_ns=result["median_ns"],
                                  before_ns=rows[-1]["median_ns"] if args.baseline else None)), flush=True)
    print(f"parity={passed}/90", flush=True)
    return passed != 90

if __name__ == "__main__":
    raise SystemExit(main())
