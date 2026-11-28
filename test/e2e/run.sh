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
# in provider/go.mod (3.230.0; PULUMI=<path>). `make test-e2e` calls this after
# `make build`; run directly, it will `make build` if the artifacts are missing.
#
# E2E_SEED=1 instead restores the committed seed into the hieutq image
# (test/e2e/seed.compose.yml) and reads the key from seed.env: the superseded
# path, kept until its removal.
#
# The boot recipe (image, sandbox workarounds, headless bootstrap, readiness) is
# the shared live harness test/live/lib.sh (docs/design/private-binding.md
# §S2.10). Up to three drivers run against one boot, chosen by E2E_DRIVERS
# (default "grpc cli"):
#   grpc  the gRPC tests (provider/pkg/provider, tag e2e)
#   cli   the Pulumi CLI driver (test/e2e/cli: ACL rules, ordering, alias
#         migration), PRIVATE=0 SDK
#   edge  the private-API driver (test/e2e-private, E2E_MODE=edge): builds the
#         PRIVATE=1 plugin + SDK and runs the private kinds through the
#         authenticated edge with the minted key, post-setup
# `make test-e2e` runs "grpc cli", `make test-e2e-edge` "edge", `make test-live`
# all three on one boot.
set -euo pipefail

# --- resolve paths so this works from any cwd -------------------------------
SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
ROOT=$(cd "$SCRIPT_DIR/../.." && pwd)
SEED="$SCRIPT_DIR/unifi-seed.tgz"
ENV_FILE="$SCRIPT_DIR/seed.env"
PROJECT="pulumi-unifi-e2e"
VOLUME="${PROJECT}_uos_data"
ADDR="127.0.0.1:11443"

ARTIFACT="$ROOT/provider/cmd/pulumi-resource-unifi/schema.json"

# Make `go` discoverable even when invoked from a bare shell (cron, IDE, etc.).
command -v go >/dev/null 2>&1 || export PATH="$PATH:/usr/local/go/bin:$HOME/go/bin:/opt/homebrew/bin"

# --- drivers -------------------------------------------------------------------
DRIVERS="${E2E_DRIVERS:-grpc cli}"
has_driver() { case " $DRIVERS " in *" $1 "*) return 0 ;; *) return 1 ;; esac; }
for d in $DRIVERS; do
  case "$d" in grpc|cli|edge) ;; *) echo "ERROR: unknown E2E_DRIVERS entry '$d' (grpc, cli, edge)" >&2; exit 2 ;; esac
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
if [ -n "${E2E_SEED:-}" ]; then
  COMPOSE="$SCRIPT_DIR/seed.compose.yml"
  [ -f "$SEED" ]     || { echo "ERROR: $SEED missing — run 'git lfs pull'" >&2; exit 1; }
  [ -f "$ENV_FILE" ] || { echo "ERROR: $ENV_FILE missing" >&2; exit 1; }
  # A tiny seed means an un-fetched git-lfs pointer.
  if [ "$(wc -c < "$SEED")" -lt 1048576 ]; then
    echo "ERROR: $SEED looks like an un-fetched git-lfs pointer — run 'git lfs install && git lfs pull'" >&2
    exit 1
  fi
else
  COMPOSE="$SCRIPT_DIR/docker-compose.yml"
fi
# The e2e Go test reads the generated artifacts, and the image extraction the
# codegen binary; build them if absent.
if [ ! -f "$ARTIFACT" ] || [ ! -x "$ROOT/bin/pulumi-gen-unifi" ]; then
  echo "==> generated provider artifacts missing — building (make build)"
  make -C "$ROOT" build
fi

PULUMI="${PULUMI:-$(command -v pulumi || true)}"
if has_driver cli || has_driver edge; then
  [ -x "$PULUMI" ] || { echo "ERROR: no Pulumi CLI (set PULUMI=<path>; the pinned version is 3.230.0)" >&2; exit 1; }
fi

WORK=$(mktemp -d "${TMPDIR:-/tmp}/unifi-e2e.XXXXXX")
export LIVE_ROOT="$ROOT" LIVE_PROJECT="$PROJECT" LIVE_COMPOSE="$COMPOSE" LIVE_ADDR="$ADDR" LIVE_WORK="$WORK"
export LIVE_LOG="$WORK/run.log"
if [ -n "${E2E_SEED:-}" ]; then export LIVE_VOLUME="$VOLUME" LIVE_SEED="$SEED"; fi
# shellcheck source=../live/lib.sh
. "$ROOT/test/live/lib.sh"

# --- teardown (always, unless --keep-up) ------------------------------------
teardown() {
  rc=$?
  if [ -n "$KEEP_UP" ]; then
    echo "==> --keep-up set: controller left running on https://$ADDR; work dir $WORK"
    echo "    remove it with: docker compose -p $PROJECT down -v; rm -rf $WORK"
    return
  fi
  echo "==> tearing down"
  live_teardown
  if [ "$rc" -ne 0 ]; then
    for f in "$WORK/pulumi.log" "$WORK/edge/pulumi.log"; do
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
if [ -n "${E2E_SEED:-}" ]; then
  live_seed_image
  live_restore
  live_log "booting the seeded controller ($E2E_IMAGE), sandbox=$(live_sandbox)"
  live_compose up -d
  live_sandbox_fixups
  # Only UNIFI_APIKEY is taken from seed.env, into this process's environment.
  UNIFI_APIKEY=$(sed -n 's/^UNIFI_APIKEY=//p' "$ENV_FILE" | tail -n1)
  export UNIFI_APIKEY
  : "${UNIFI_APIKEY:?seed.env must define UNIFI_APIKEY}"
else
  live_up
  live_bootstrap
fi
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

# --- 5. the Pulumi CLI driver (PRIVATE=0 SDK) ---------------------------------
if has_driver cli; then
  echo "==> building the PRIVATE=0 Python SDK venv for the CLI driver"
  VENV="$ROOT/build/e2e/venv"
  [ -x "$VENV/bin/python" ] || python3 -m venv "$VENV"
  "$VENV/bin/pip" install --quiet --disable-pip-version-check "$ROOT/sdk/python"
  "$VENV/bin/pip" install --quiet --disable-pip-version-check --no-deps --force-reinstall "$ROOT/sdk/python"
  echo "==> running the CLI driver (ACL rules, ordering, alias migration)"
  (cd "$SCRIPT_DIR/cli" && PATH="$ROOT/bin:$VENV/bin:$(dirname "$PULUMI"):$PATH" \
    E2E_PULUMI="$PULUMI" E2E_API_HOST="$ADDR" E2E_WORK="$WORK" \
    go test -tags e2e_cli -count=1 -v -timeout 30m -run TestCLIE2E . ${GOTEST_ARGS[@]+"${GOTEST_ARGS[@]}"})
fi

# --- 6. the private-API driver through the authenticated edge (PRIVATE=1) -----
# Runs last: it rebuilds the plugin and SDK with PRIVATE=1, which the PRIVATE=0
# drivers above must not see.
if has_driver edge; then
  echo "==> building the PRIVATE=1 plugin and Python SDK for the edge driver"
  PATH="$(dirname "$PULUMI"):$PATH" make -C "$ROOT" PRIVATE=1 build python_sdk
  EVENV="$ROOT/build/e2e-private/venv"
  [ -x "$EVENV/bin/python" ] || python3 -m venv "$EVENV"
  "$EVENV/bin/pip" install --quiet --disable-pip-version-check "$ROOT/sdk/python"
  "$EVENV/bin/pip" install --quiet --disable-pip-version-check --no-deps --force-reinstall "$ROOT/sdk/python"
  echo "==> running the private-API driver through the edge (4 private kinds, post-wizard, with the key)"
  mkdir -p "$WORK/edge"
  (cd "$ROOT/test/e2e-private" && PATH="$ROOT/bin:$EVENV/bin:$(dirname "$PULUMI"):$PATH" \
    E2E_MODE=edge E2E_PULUMI="$PULUMI" E2E_API_HOST="$ADDR" E2E_WORK="$WORK/edge" \
    go test -tags e2e_private -count=1 -v -timeout 20m -run TestPrivateE2E . ${GOTEST_ARGS[@]+"${GOTEST_ARGS[@]}"})
  live_log "edge driver passed"
fi
echo "==> Tier-2 e2e PASSED (drivers: $DRIVERS)"
