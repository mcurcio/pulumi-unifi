#!/usr/bin/env bash
# run.sh — the former entrypoint of the private-API e2e tier, kept for one
# release. The keyless pre-wizard mode it drove is gone
# (docs/design/public-surface.md §4): every live tier boots a fresh,
# headlessly set up controller and reaches every kind through the
# authenticated edge with the one plugin and SDK. This runs the engine-kind
# driver (e2e_test.go) that way, through test/e2e/run.sh.
#
# Usage: test/e2e-private/run.sh [--keep-up] [-- <extra go test args>]
# Environment: PULUMI (the pinned 3.278.0 CLI), UOS_INSTALLER (the pinned installer).
set -euo pipefail
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
E2E_DRIVERS=edge exec "$HERE/../e2e/run.sh" "$@"
