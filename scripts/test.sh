#!/usr/bin/env bash
# The whole no-server gate for the Go SDK: vet, unit tests (with controls), go mod tidy is a no-op.
#
# Usage: sdk-go/scripts/test.sh
# The integration tests skip unless OHAPI_SDK_INTEGRATION=1 and OHAPI_API_URL (loopback only) and
# OHAPI_TOKEN are set. The driver `npm run verify:sdk-go` sets them.
# Every variable is inherited (-e NAME), never in argv, so a token never shows in `ps`.
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$HERE"

IMAGE="${GO_IMAGE:-golang:1.27-bookworm}"

# The container sees only this directory, not the git repository, so compare the files directly.
docker run --rm --network host -v "$HERE:/src:Z" -w /src \
  -v ohapi-gomod:/go/pkg/mod -v ohapi-gocache:/root/.cache/go-build \
  -e OHAPI_SDK_INTEGRATION -e OHAPI_API_URL -e OHAPI_TOKEN -e OHAPI_PROJECT_ID \
  -e OHAPI_DUAL_CONTROL_PROJECT_ID -e OHAPI_FOREIGN_PROJECT_ID -e OHAPI_VIEWER_TOKEN -e OHAPI_REVOKED_TOKEN \
  -e OHAPI_DC_APPROVE_KEY -e OHAPI_DC_REJECT_KEY -e OHAPI_DC_429_KEY \
  "$IMAGE" sh -c '
    cp go.mod /tmp/go.mod.before && { cp go.sum /tmp/go.sum.before 2>/dev/null || : > /tmp/go.sum.before; }
    gofmt -l . | tee /tmp/gofmt.out; test ! -s /tmp/gofmt.out &&
    go vet ./... && go test ./... &&
    go mod tidy && cmp go.mod /tmp/go.mod.before && { cmp go.sum /tmp/go.sum.before 2>/dev/null || test ! -e go.sum; }
    rc=$?
    # The container runs as root; hand anything it wrote back to the owner of the directory.
    chown -R "$(stat -c %u:%g /src)" /src 2>/dev/null
    exit $rc'
