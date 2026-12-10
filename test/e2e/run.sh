#!/usr/bin/env bash
# run.sh — the Tier-2 live e2e pipeline, end to end, as ONE executable entrypoint.
#
#   boot a FRESH UniFi OS Server from the pinned installer's own image
#     → complete first-run setup and mint an X-API-Key over HTTP (headless;
#       test/live/uosboot), the key kept in this process's environment only
#       → wait for the API to serve AUTHENTICATED JSON (not just an edge 200)
#         → run the chosen drivers against the live controller
#           → tear everything down (always, via trap)
#
# This is the OFFLINE / local tier: the image runs systemd + needs caps + a host
# cgroup mount, so it is NOT stock CI. Tier-1 (`make test`, `make test-mock`)
# stays the portable, zero-privilege gate.
#
# Usage:
#   test/e2e/run.sh [--keep-up] [-- <extra go test args>]
#     --keep-up   leave the controller running after the tests (skip teardown)
#                 for debugging; print how to remove it manually.
#     everything after `--` is forwarded to `go test` (e.g. -v).
#
# Prereqs: Docker (privileged/caps — local Docker, not a constrained CI service
# container), Go, Python 3, the pinned UniFi OS Server installer (downloaded
# once into the cache, or UOS_INSTALLER=<local copy>) and the Pulumi CLI pinned
# in provider/go.mod (3.278.0; PULUMI=<path>). `make test-e2e` calls this after
# `make build`; run directly, it will `make build` if the artifacts are missing.
#
# The boot recipe (image, sandbox workarounds, headless bootstrap, readiness) is
# the shared live harness test/live/lib.sh (docs/design/private-binding.md
# §S2.10). Up to three drivers run against one boot, chosen by E2E_DRIVERS
# (default "grpc cli"), all on the ONE plugin and SDK
# (docs/design/public-surface.md I1):
#   grpc  the gRPC tests (provider/pkg/provider, tag e2e)
#   cli   the Pulumi CLI driver (test/e2e/cli: ACL rules, ordering, alias
#         migration, and the migration proof from a pre-change stack)
#   edge  the engine-kind driver (test/e2e-private): the model kinds through
#         the authenticated edge with the minted key
#   regression  the regression suite (test/regression): every entry of its
#         coverage manifest, with a coverage summary (passed / failed /
#         blocked with the measured reason / pending, per token)
# `make test-e2e` runs "grpc cli", `make test-e2e-edge` "edge", `make test-live`
# "grpc cli edge" on one boot, `make test-regression` "regression".
#
# The migration proof (cli driver, step 9) needs the provider as it was
# before the one public surface: E2E_MIGRATE_FROM=<git ref> builds its plugin
# and SDK in a throwaway worktree (with the same pinned spec and model), or
# E2E_OLD_PULUMI=<a CLI of that ref's time> generates that ref's SDK (a ref
# with digit-only property names needs a CLI before ~3.271; default PULUMI);
# E2E_OLD_BIN=<dir with its plugin> E2E_OLD_SDK=<its sdk/python> reuse a
# build. Without either the step reports NOT RUN, unless
# E2E_REQUIRE_MIGRATION=1 makes that a failure.
set -euo pipefail

# --- resolve paths so this works from any cwd -------------------------------
SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
ROOT=$(cd "$SCRIPT_DIR/../.." && pwd)
COMPOSE="$SCRIPT_DIR/docker-compose.yml"
PROJECT="pulumi-unifi-e2e"
ADDR="127.0.0.1:11443"

ARTIFACT="$ROOT/provider/cmd/pulumi-resource-unifi-native/schema.json"

# Make `go` discoverable even when invoked from a bare shell (cron, IDE, etc.).
command -v go >/dev/null 2>&1 || export PATH="$PATH:/usr/local/go/bin:$HOME/go/bin:/opt/homebrew/bin"

# --- drivers -------------------------------------------------------------------
DRIVERS="${E2E_DRIVERS:-grpc cli}"
has_driver() { case " $DRIVERS " in *" $1 "*) return 0 ;; *) return 1 ;; esac; }
for d in $DRIVERS; do
  case "$d" in grpc|cli|edge|regression) ;; *) echo "ERROR: unknown E2E_DRIVERS entry '$d' (grpc, cli, edge, regression)" >&2; exit 2 ;; esac
done

# --- args --------------------------------------------------------------------
KEEP_UP=
GOTEST_ARGS=()
while [ $# -gt 0 ]; do
  case "$1" in
    --keep-up) KEEP_UP=1; shift ;;
    --) shift; GOTEST_ARGS=("$@"); break ;;
    *) echo "unknown arg: $1 (use --keep-up, or -- <go test args>)" >&2; exit 2 ;;
  esac
done

# --- preflight ---------------------------------------------------------------
command -v docker >/dev/null 2>&1 || { echo "ERROR: docker not found on PATH" >&2; exit 1; }
command -v go     >/dev/null 2>&1 || { echo "ERROR: go not found on PATH" >&2; exit 1; }
docker info >/dev/null 2>&1 || { echo "ERROR: docker daemon not reachable" >&2; exit 1; }
# Never let a developer's real controller key reach the throwaway controller.
unset UNIFI_APIKEY
# The e2e Go test reads the generated artifacts, and the image extraction the
# codegen binary; build them if absent.
if [ ! -f "$ARTIFACT" ] || [ ! -x "$ROOT/bin/pulumi-gen-unifi-native" ]; then
  echo "==> generated provider artifacts missing — building (make build)"
  make -C "$ROOT" build
fi

PULUMI="${PULUMI:-$(command -v pulumi || true)}"
if has_driver cli || has_driver edge || has_driver regression; then
  [ -x "$PULUMI" ] || { echo "ERROR: no Pulumi CLI (set PULUMI=<path>; the pinned version is 3.278.0)" >&2; exit 1; }
fi

WORK=$(mktemp -d "${TMPDIR:-/tmp}/unifi-e2e.XXXXXX")
export LIVE_ROOT="$ROOT" LIVE_PROJECT="$PROJECT" LIVE_COMPOSE="$COMPOSE" LIVE_ADDR="$ADDR" LIVE_WORK="$WORK"
export LIVE_LOG="$WORK/run.log"
# shellcheck source=../live/lib.sh
. "$ROOT/test/live/lib.sh"

# --- teardown (always, unless --keep-up) ------------------------------------
teardown() {
  rc=${1:-$?}
  if [ -n "$KEEP_UP" ]; then
    echo "==> --keep-up set: controller left running on https://$ADDR; work dir $WORK"
    echo "    remove it with: docker compose -p $PROJECT down -v; rm -rf $WORK"
    return
  fi
  echo "==> tearing down"
  live_teardown
  if [ "$rc" -ne 0 ]; then
    for f in "$WORK/pulumi.log" "$WORK/edge/pulumi.log" "$WORK/regression/pulumi.log"; do
      [ -f "$f" ] || continue
      echo "==> last Pulumi output (full transcript was $f):"
      tail -n 60 "$f" || true
    done
  fi
  echo "==> run log:"; cat "$LIVE_LOG" 2>/dev/null || true
  rm -rf "$WORK"
}
trap teardown EXIT

# --- 1-3. boot, key, readiness ----------------------------------------------------
live_up
live_bootstrap
# Readiness gate: AUTHENTICATED JSON, not just an edge 200; then the edge must
# refuse a keyless request itself.
live_wait_ready
live_edge_enforces

# --- 4. the gRPC e2e tests ----------------------------------------------------
if has_driver grpc; then
  echo "==> running the gRPC e2e tests against the live controller"
  UNIFI_E2E_ADDR="$ADDR" \
    go -C "$ROOT/provider" test -tags e2e -count=1 -run TestE2E ./pkg/provider/ ${GOTEST_ARGS[@]+"${GOTEST_ARGS[@]}"}
fi

# --- 5. the one SDK, for the CLI, edge and regression drivers ------------------
if has_driver cli || has_driver edge || has_driver regression; then
  echo "==> building the Python SDK venv (the one SDK)"
  # Always regenerated (deterministic): a stale sdk/python must never be driven.
  PATH="$(dirname "$PULUMI"):$PATH" make -C "$ROOT" python_sdk
  VENV="$ROOT/build/e2e/venv"
  [ -x "$VENV/bin/python" ] || python3 -m venv "$VENV"
  "$VENV/bin/pip" install --quiet --disable-pip-version-check "$ROOT/sdk/python"
  "$VENV/bin/pip" install --quiet --disable-pip-version-check --no-deps --force-reinstall "$ROOT/sdk/python"
fi

# --- 6. the Pulumi CLI driver -------------------------------------------------
if has_driver cli; then
  # The pre-change provider for the migration proof (step 9).
  if [ -z "${E2E_OLD_BIN:-}" ] && [ -n "${E2E_MIGRATE_FROM:-}" ]; then
    echo "==> building the pre-change provider ($E2E_MIGRATE_FROM) for the migration proof"
    OLD="$WORK/old"
    git -C "$ROOT" worktree add --detach "$OLD/wt" "$E2E_MIGRATE_FROM" >/dev/null
    trap 'rc=$?; git -C "$ROOT" worktree remove --force "$OLD/wt" >/dev/null 2>&1 || true; teardown "$rc"' EXIT
    cp "$ROOT"/openapi/unifi-network-*.json "$OLD/wt/openapi/"
    mkdir -p "$OLD/wt/build/uos" && cp "$ROOT/build/uos/model.json" "$OLD/wt/build/uos/model.json"
    touch "$OLD/wt/build/uos/model.json"
    # A ref from before the one build needs PRIVATE=1 for its model kinds.
    OLD_PULUMI="${E2E_OLD_PULUMI:-$PULUMI}"
    PATH="$(dirname "$OLD_PULUMI"):$PATH" PULUMI="$OLD_PULUMI" make -C "$OLD/wt" PRIVATE=1 build python_sdk >"$OLD/build.log" 2>&1 ||
      { tail -n 30 "$OLD/build.log"; exit 1; }
    E2E_OLD_BIN="$OLD/wt/bin" E2E_OLD_SDK="$OLD/wt/sdk/python"
  fi
  OLD_VENV=
  if [ -n "${E2E_OLD_BIN:-}" ]; then
    OLD_VENV="$WORK/old-venv"
    python3 -m venv "$OLD_VENV"
    "$OLD_VENV/bin/pip" install --quiet --disable-pip-version-check "${E2E_OLD_SDK:?E2E_OLD_SDK=<the pre-change sdk/python>}"
  fi
  echo "==> running the CLI driver (ACL rules, ordering, alias migration, migration proof)"
  (cd "$SCRIPT_DIR/cli" && PATH="$ROOT/bin:$VENV/bin:$(dirname "$PULUMI"):$PATH" \
    E2E_PULUMI="$PULUMI" E2E_API_HOST="$ADDR" E2E_WORK="$WORK" \
    E2E_OLD_BIN="${E2E_OLD_BIN:-}" E2E_OLD_VENV="$OLD_VENV" \
    go test -tags e2e_cli -count=1 -v -timeout 40m -run TestCLIE2E . ${GOTEST_ARGS[@]+"${GOTEST_ARGS[@]}"})
fi

# --- 7. the engine-kind driver through the authenticated edge ---------------
if has_driver edge; then
  echo "==> running the engine-kind driver through the edge (the model kinds, with the key)"
  mkdir -p "$WORK/edge"
  (cd "$ROOT/test/e2e-private" && PATH="$ROOT/bin:$VENV/bin:$(dirname "$PULUMI"):$PATH" \
    E2E_PULUMI="$PULUMI" E2E_API_HOST="$ADDR" E2E_WORK="$WORK/edge" \
    go test -tags e2e_private -count=1 -v -timeout 20m -run TestPrivateE2E . ${GOTEST_ARGS[@]+"${GOTEST_ARGS[@]}"})
  live_log "edge driver passed"
fi
# --- 8. the regression suite --------------------------------------------------
if has_driver regression; then
  echo "==> running the regression suite (test/regression/coverage.yaml)"
  mkdir -p "$WORK/regression" "$ROOT/build/regression"
  # The report outlives the work dir: build/regression/coverage.json.
  (cd "$ROOT/test/regression" && PATH="$ROOT/bin:$VENV/bin:$(dirname "$PULUMI"):$PATH" \
    E2E_PULUMI="$PULUMI" E2E_API_HOST="$ADDR" E2E_WORK="$WORK/regression" \
    REGRESSION_REPORT="$ROOT/build/regression/coverage.json" \
    go test -tags regression -count=1 -v -timeout 60m -run TestRegression . ${GOTEST_ARGS[@]+"${GOTEST_ARGS[@]}"})
  live_log "regression suite passed (report: build/regression/coverage.json)"
fi
echo "==> Tier-2 e2e PASSED (drivers: $DRIVERS)"
