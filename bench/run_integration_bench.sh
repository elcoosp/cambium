#!/usr/bin/env bash
# Runs the integration placement benchmark against real sandbox workspace forks
# inside the pinned Linux Go image. A tmpfs is mounted as TMPDIR because
# overlayfs cannot use the container's own overlay filesystem as upperdir; the
# benchmark reports the workspace backend and fails if overlayfs is required
# but unavailable.
set -euo pipefail
cd "$(dirname "$0")/.."
COMMIT="${COMMIT:-$(git rev-parse --short HEAD)}"
RAW_FILE="bench/raw/integration_bench_${COMMIT}.txt"
SLO_FILE="bench/raw/integration_slo_${COMMIT}.txt"
mkdir -p bench/raw
MODCACHE="$(go env GOMODCACHE 2>/dev/null || true)"
ARGS=(-v "$PWD":/src -v cambium-go-cache:/root/.cache/go-build)
if [ -n "$MODCACHE" ] && [ -d "$MODCACHE" ]; then
  ARGS+=(-v "$MODCACHE":/go/pkg/mod:ro)
fi
docker run --rm --privileged \
  --tmpfs /cambium-tmp:rw,exec,size=2g \
  -e TMPDIR=/cambium-tmp \
  -e CAMBIUM_REQUIRE_OVERLAY="${CAMBIUM_REQUIRE_OVERLAY:-1}" \
  "${ARGS[@]}" \
  -w /src golang:1.27.5 \
  go test -run='^$' -bench='BenchmarkIntegrationPlacement' -benchmem -benchtime="${BENCHTIME:-2s}" \
  ./pkg/cambium/v1/placement/ | tee "$RAW_FILE"
docker run --rm --privileged \
  --tmpfs /cambium-tmp:rw,exec,size=2g \
  -e TMPDIR=/cambium-tmp \
  "${ARGS[@]}" \
  -w /src golang:1.27.5 \
  go test -count=1 -run='^TestIntegrationPlacementSLO$' -v ./pkg/cambium/v1/placement/ | tee "$SLO_FILE"
echo "integration: $RAW_FILE"
echo "integration-slo: $SLO_FILE"
