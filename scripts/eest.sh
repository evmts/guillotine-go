#!/usr/bin/env bash
# Replay every Frontier..Osaka state-test post case in each execution tier.
# Run inside NEED_EEST=1 cf_run.sh.
set -euo pipefail
export GOAMD64=v3
go build -o /tmp/guillotine-go-eest ./cmd/guillotine-go-eest
for tier in "${@:-adaptive tier0 tier1}"; do
  for t in $tier; do /tmp/guillotine-go-eest -tier "$t"; done
done
