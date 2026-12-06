#!/usr/bin/env bash
# The release gate: vet, unit and race tests, every state test in each tier,
# and timed parity against the reference. Run inside
# NEED_EEST=1 NEED_BENCH=1 cf_run.sh. BEFORE names a source tree to build as
# the baseline column; ROUNDS, SAMPLES and WARMUP size the comparison.
set -euo pipefail
export GOAMD64=v3
go version
test -z "$(gofmt -l vm chain transition cmd)"
go vet ./...
go test ./...
go test -race ./vm/
scripts/eest.sh
go build -o /tmp/guillotine-go-bench ./cmd/guillotine-go-bench
python3 scripts/check_trace.py /tmp/guillotine-go-bench
baseline=()
if [[ -n "${BEFORE:-}" ]]; then
  (cd "$BEFORE" && go build -o /tmp/guillotine-go-before ./cmd/guillotine-go-bench)
  baseline=(--baseline /tmp/guillotine-go-before)
fi
sha256sum /tmp/guillotine-go-bench /tmp/guillotine-go-before 2>/dev/null || true
python3 scripts/compare.py "${baseline[@]}" --rounds "${ROUNDS:-3}" --samples "${SAMPLES:-15}" --warmup "${WARMUP:-5}"
