"""Exercise the Go release comparison with a synthetic 45-workload manifest."""
import contextlib
import io
import json
from pathlib import Path
import unittest
from unittest.mock import patch

import compare


class GoReport(unittest.TestCase):
    def replay(self, defect=None, rounds=1):
        entries = [dict(name=f"case{i}", file=f"case{i}.json") for i in range(45)]
        if defect == "duplicate":
            entries[1]["name"] = entries[0]["name"]
        calls = []

        def runner(args):
            calls.append(args[0])
            mode = args[args.index("--mode") + 1]
            engine = args[args.index("--engine") + 1]
            case = Path(args[args.index("--workload") + 1]).stem
            row = dict(status="ok", workload=case, mode=mode, engine=engine,
                       samples=3, sample_count=3, median_ns=10, success=True, gas_used=1, output_hex="0x")
            if args[0] == "prior" and case == "case0" and mode == "cold":
                if defect == "gas":
                    row["gas_used"] = 2
                if defect == "type":
                    row["gas_used"] = True
            return json.dumps(row)

        args = ["compare.py", "--baseline", "prior", "--rounds", str(rounds)]
        out = io.StringIO()
        with patch("sys.argv", args), patch.object(compare.subprocess, "check_output", runner), \
                patch.object(Path, "read_bytes", return_value=json.dumps(dict(workloads=entries))), \
                contextlib.redirect_stdout(out), contextlib.redirect_stderr(out):
            code = compare.main()
        return code, out.getvalue(), len(calls)

    def test_no_performance_claim_after_a_failed_round(self):
        code, report, calls = self.replay()
        self.assertEqual((code, calls), (0, 270))
        self.assertIn("before/after geomean", report)
        code, report, calls = self.replay("gas", rounds=3)
        self.assertEqual((code, calls), (1, 270))
        self.assertIn("parity=89/90", report)
        self.assertNotIn("geomean", report)

    def test_malformed_or_ambiguous_input(self):
        with self.assertRaisesRegex(ValueError, "distinct"):
            self.replay("duplicate")
        with self.assertRaisesRegex(ValueError, "case0"):
            self.replay("type")


if __name__ == "__main__":
    unittest.main()
