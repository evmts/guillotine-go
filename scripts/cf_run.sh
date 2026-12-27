#!/usr/bin/env bash
# Run any Go build, test, EEST suite, or benchmark command inside a 4-vCPU Cloudflare Container (cfbox).
# NEVER build or store EEST fixtures locally on the Mac!
#
# Environment flags:
#   NEED_EEST=1       Download & extract EEST tests@v21.0.3 (66,652 cases Frontier..Osaka) into /tmp/eest
#   NEED_BENCH=1      Download & extract Zig guillotine-compare + 45 cross-EVM workloads into /tmp/bins and /tmp/workloads
#   USE_BUILD_CACHE=1 Restore Go build & module cache from R2 (cache/guillotine-go-cache.tzst)
#   SAVE_BUILD_CACHE=1 Save the Go build & module cache to R2 after a successful command
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CFBOX="$HOME/.vibe-orch/bin/cfbox"

NEED_EEST="${NEED_EEST:-0}"
NEED_BENCH="${NEED_BENCH:-0}"
USE_BUILD_CACHE="${USE_BUILD_CACHE:-0}"
SAVE_BUILD_CACHE="${SAVE_BUILD_CACHE:-0}"
CMD="${*:-go version && go test ./...}"

GO_URL=$("$CFBOX" sign --hours 24 cache/guillotine-go-toolchain.tzst)
DEPS_URL=$("$CFBOX" sign --hours 24 cache/guillotine-cc-deps.tzst)
EEST_URL=$("$CFBOX" sign --hours 24 cache/guillotine-eest-v21.0.3.tzst)
GUIL_URL=$("$CFBOX" sign --hours 24 cache/evm2-turbo-guillotine-bins.tzst)
W45_URL=$("$CFBOX" sign --hours 24 cache/evm2-turbo-workloads-45.tzst)
BENCH_BASELINE_URL=""
if [[ "$NEED_BENCH" == "1" ]]; then
  BENCH_BASELINE_URL=$("$CFBOX" sign --hours 24 cache/guillotine-go-m3-bench)
fi
GO_CACHE_URL=$("$CFBOX" sign --hours 24 cache/guillotine-go-cache.tzst)

"$CFBOX" run --cpu 4 --r2 \
  --env "GO_URL=$GO_URL" \
  --env "DEPS_URL=$DEPS_URL" \
  --env "EEST_URL=$EEST_URL" \
  --env "GUIL_URL=$GUIL_URL" \
  --env "W45_URL=$W45_URL" \
  --env "BENCH_BASELINE_URL=$BENCH_BASELINE_URL" \
  --env "GO_CACHE_URL=$GO_CACHE_URL" \
  --env "NEED_EEST=$NEED_EEST" \
  --env "NEED_BENCH=$NEED_BENCH" \
  --env "USE_BUILD_CACHE=$USE_BUILD_CACHE" \
  --env "SAVE_BUILD_CACHE=$SAVE_BUILD_CACHE" \
  --env "CMD=$CMD" \
  "$REPO_ROOT" -- bash -euo pipefail -c '
export DEBIAN_FRONTEND=noninteractive
if ! command -v zstd >/dev/null 2>&1 || ! command -v gcc >/dev/null 2>&1 || ! dpkg -s libgmp-dev libssl-dev >/dev/null 2>&1; then
  apt-get update -qq && apt-get install -y -qq zstd gcc g++ libgmp-dev libssl-dev python3 > /dev/null
fi
mkdir -p /opt/go /opt/evm-deps /tmp/bins /tmp/workloads /tmp/eest /root/go /root/.cache/go-build
PIDS=()
# A fresh R2 bucket has neither bootstrap archive. Only a missing object
# permits the fallback. Other HTTP errors and damaged archives must fail.
download_bundle() {
  local code
  code=$(curl -sS -o "$2" -w "%{http_code}" "$1") || exit 1
  case "$code" in
    200) return 0 ;;
    404) return 1 ;;
    *) echo "R2 bootstrap download failed (HTTP $code)" >&2; exit 1 ;;
  esac
}
(
  if download_bundle "$GO_URL" /tmp/go.tzst; then
    tar --zstd -xf /tmp/go.tzst -C /
  else
    grep -qxF "go 1.27.4" /work/go.mod
    curl -fsSL --retry 3 https://go.dev/dl/go1.27.4.linux-amd64.tar.gz -o /tmp/go.tgz
    echo "7226736c2339719cda28fbf3a54d71aa63bcefe376e98cef00034268dab24840  /tmp/go.tgz" | sha256sum -c -
    tar -xzf /tmp/go.tgz -C /opt
  fi
) &
PIDS+=($!)
(
  if download_bundle "$DEPS_URL" /tmp/deps.tzst; then
    tar --zstd -xf /tmp/deps.tzst -C /opt
  else
    echo "Optional native bundle missing, using Go module dependencies" >&2
  fi
) &
PIDS+=($!)
if [[ "$NEED_EEST" == "1" ]]; then
  curl -fsS "$EEST_URL" | zstd -dcq | tar -xf - -C /tmp/eest &
  PIDS+=($!)
fi
if [[ "$NEED_BENCH" == "1" ]]; then
  curl -fsS "$GUIL_URL" | zstd -dcq | tar -xf - -C /tmp/bins &
  PIDS+=($!)
  curl -fsS "$W45_URL" | zstd -dcq | tar -xf - -C /tmp &
  PIDS+=($!)
fi
if [[ "$USE_BUILD_CACHE" == "1" ]]; then
  (curl -fsS "$GO_CACHE_URL" | zstd -dcq | tar -xf - -C / --exclude=work/go.mod --exclude=work/go.sum) &
  PIDS+=($!)
fi
for p in "${PIDS[@]}"; do wait "$p"; done

export PATH="/opt/go/bin:$PATH"
export GOPATH=/root/go
export GOCACHE=/root/.cache/go-build
export CGO_CFLAGS="-O3 -I/opt/evm-deps/include"
export CGO_CXXFLAGS="-O3 -I/opt/evm-deps/include"
export CGO_LDFLAGS="-L/opt/evm-deps/lib"
cd /work
bash -euo pipefail -c "$CMD"
if [[ "$SAVE_BUILD_CACHE" == "1" ]]; then
  tar -C / -cf - root/go/pkg/mod root/.cache/go-build work/go.mod work/go.sum | zstd -1 -T4 -q -o /tmp/go-cache.tzst
  node scripts/r2_put.mjs /tmp/go-cache.tzst "$GO_CACHE_URL"
fi
'
