#!/usr/bin/env bash
# Security checks for the public/daemon surface.
#
#   gosec (static analysis)   on api/, cmd/cambiumd, internal/controller, internal/daemon
#   govulncheck               on the whole module
#   SBOM                      via syft when installed; CI generates it too
set -euo pipefail
cd "$(dirname "$0")/../.."

GOSEC_VERSION="${GOSEC_VERSION:-v2.31.0}"
GOVULNCHECK_VERSION="${GOVULNCHECK_VERSION:-v1.11.0}"
SURFACE=(./api/... ./cmd/cambiumd/... ./internal/controller/... ./internal/daemon/...)

echo "==> gosec ${GOSEC_VERSION}: ${SURFACE[*]}"
go run "github.com/securego/gosec/v2/cmd/gosec@${GOSEC_VERSION}" -quiet -exclude-generated "${SURFACE[@]}"

echo "==> govulncheck ${GOVULNCHECK_VERSION}: ./..."
go run "golang.org/x/vuln/cmd/govulncheck@${GOVULNCHECK_VERSION}" ./...

if command -v syft >/dev/null 2>&1; then
  echo "==> SBOM (SPDX JSON)"
  syft dir:. -o spdx-json=cambium.spdx.json
  echo "wrote cambium.spdx.json"
else
  echo "==> SBOM skipped locally (syft not installed); CI's sbom job generates it"
fi
