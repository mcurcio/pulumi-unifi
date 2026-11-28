# lib.sh — the shared live-controller harness (docs/design/private-binding.md
# §S2.10), sourced by test/e2e/run.sh and test/e2e-private/run.sh: get the
# pinned installer's own image, boot a fresh controller, apply the sandbox
# workarounds when needed, complete first-run setup and mint a key headlessly
# (test/live/uosboot), wait for authenticated JSON, tear down. Our own shell
# and Go; no Ubiquiti files.
#
# Inputs (set by the caller before sourcing): LIVE_ROOT (repo root),
# LIVE_PROJECT, LIVE_COMPOSE, LIVE_ADDR, and LIVE_WORK (a scratch dir).
# live_bootstrap exports the minted key as UNIFI_APIKEY; nothing here prints it.
#
# Environment:
#   E2E_SANDBOX     auto (default): the workarounds are on when the kernel has
#                   no IPv6 (/proc/net/if_inet6 absent); 1 forces them on, 0 off.
#   E2E_IMAGE       an image reference to use instead of the pinned installer's.
#   E2E_RELOAD=1    docker load the installer's image again even if tagged.
#   UOS_INSTALLER   reuse a local copy of the pinned installer (uos/fetch.sh).
#   UNIFI_UOS_CACHE installer + image.tar cache (default ~/.cache/pulumi-unifi/uos)
#   LIVE_LOG        a file that records how the image was obtained, which
#                   workarounds ran and how long each step took (the "run
#                   log"; never holds the key or the password).

LIVE_HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
LIVE_ROOT="${LIVE_ROOT:-$(cd "$LIVE_HERE/../.." && pwd)}"
LIVE_LOG="${LIVE_LOG:-/dev/null}"

live_log() { echo "==> $*"; echo "$(date -u +%FT%TZ) $*" >> "$LIVE_LOG"; }

# live_sandbox: 0 or 1.
live_sandbox() {
  case "${E2E_SANDBOX:-auto}" in
    1) echo 1 ;;
    0) echo 0 ;;
    *) if [ -e /proc/net/if_inet6 ]; then echo 0; else echo 1; fi ;;
  esac
}

# live_uos_image sets E2E_IMAGE to the image inside the pinned installer
# (uos/pin.env), tagged uosserver:uos-<version>-<sha12>: docker load of the
# cached image.tar, extracted from the installer on first use. The same
# installer feeds the private-API model, so the model and the controller are one
# version. Needs $LIVE_ROOT/bin/pulumi-gen-unifi (make build) for a first
# extraction.
live_uos_image() {
  if [ -n "${E2E_IMAGE:-}" ]; then
    live_log "image: $E2E_IMAGE (E2E_IMAGE override)"; return 0
  fi
  # shellcheck source=../../uos/pin.env
  . "$LIVE_ROOT/uos/pin.env"
  local cache="${UNIFI_UOS_CACHE:-$HOME/.cache/pulumi-unifi/uos}/$UOS_SHA256"
  local tar="$cache/image.tar" tag="uosserver:uos-${UOS_VERSION}-${UOS_SHA256:0:12}"
  if [ -z "${E2E_RELOAD:-}" ] && docker image inspect "$tag" >/dev/null 2>&1; then
    export E2E_IMAGE="$tag"; live_log "image: $tag (already loaded)"; return 0
  fi
  if [ ! -f "$tar" ]; then
    live_log "extracting image.tar from the pinned installer"
    local installer scratch
    installer=$("$LIVE_ROOT/uos/fetch.sh") || return 1
    scratch=$(mktemp -d "${TMPDIR:-/tmp}/unifi-uos-image.XXXXXX")
    mkdir -p "$cache"
    "$LIVE_ROOT/bin/pulumi-gen-unifi" uos-extract -installer "$installer" -pin "$LIVE_ROOT/uos/pin.env" \
      -spec-pin "$LIVE_ROOT/openapi/pin.env" -out "$scratch/model.json" -image-out "$tar.tmp" || { rm -rf "$scratch"; return 1; }
    rm -rf "$scratch"
    mv "$tar.tmp" "$tar"
  fi
  local out loaded
  # (Not `tee /dev/stderr`: reopening stderr truncates a redirected log.)
  out=$(docker load -i "$tar") || return 1
  echo "$out"
  loaded=$(printf '%s\n' "$out" | sed -n 's/^Loaded image: //p; s/^Loaded image ID: //p' | tail -n1)
  [ -n "$loaded" ] || { echo "ERROR: docker load named no image" >&2; return 1; }
  docker tag "$loaded" "$tag"
  export E2E_IMAGE="$tag"; live_log "image: $tag (loaded from $tar)"
}

# live_uos_env exports what the image's own entrypoint (/root/uos-entrypoint.sh)
# reads. The Network app needs a VERSION-5 UOS_UUID ("Invalid uuid version - 4"
# otherwise; private-binding.md §14 row 26): fixed name -> fixed UUID.
live_uos_env() {
  # shellcheck source=../../uos/pin.env
  . "$LIVE_ROOT/uos/pin.env"
  UOS_UUID=$(python3 -c 'import sys, uuid; print(uuid.uuid5(uuid.NAMESPACE_DNS, sys.argv[1]))' "pulumi-unifi-$LIVE_PROJECT")
  export UOS_UUID UOS_VERSION UOS_PLATFORM
}

# live_compose runs docker compose with the sandbox override when it is on.
live_compose() {
  if [ "$(live_sandbox)" = 1 ]; then
    docker compose -p "$LIVE_PROJECT" -f "$LIVE_COMPOSE" -f "$LIVE_HERE/sandbox.compose.yml" "$@"
  else
    docker compose -p "$LIVE_PROJECT" -f "$LIVE_COMPOSE" "$@"
  fi
}

live_container() { live_compose ps -q uos; }

# live_sandbox_fixups starts the discovery stub and the nginx keeper inside the
# container, then restarts unifi-core so it finds its LAN IP.
live_sandbox_fixups() {
  [ "$(live_sandbox)" = 1 ] || { live_log "sandbox workarounds: off"; return 0; }
  local c
  c=$(live_container)
  live_log "sandbox workarounds: on (privileged, discovery stub, IPv6 listen stripping, stale socket removal)"
  # systemd needs a moment before systemctl answers.
  local i
  for i in $(seq 1 60); do
    docker exec "$c" systemctl is-system-running >/dev/null 2>&1 && break
    docker exec "$c" systemctl list-units >/dev/null 2>&1 && break
    sleep 2
  done
  # Not /tmp: it is a tmpfs in the container, and docker cp writes beneath it.
  docker cp "$LIVE_HERE/discovery-stub.js" "$c:/opt/e2e-discovery-stub.js"
  # The image ships node under a versioned name (node24 in 5.1.15).
  docker exec -d "$c" sh -c 'n=$(command -v node || ls /usr/bin/node* 2>/dev/null | head -n1); exec "$n" /opt/e2e-discovery-stub.js >/tmp/discovery-stub.log 2>&1'
  # The nginx keeper. unifi-core writes its site configs in several steps,
  # before and after first-run setup; nginx must load each version:
  #  - strip `listen [::]` lines (this kernel has no IPv6, nginx would fail);
  #  - reload whenever a config is newer than the last reload;
  #  - before reloading, remove uos-internal.sock if nothing listens on it: a
  #    stale socket file makes every reload fail with "bind() ... Address
  #    already in use" (only in nginx's error.log; `nginx -s reload` still
  #    exits 0), which silently kept the PRE-setup config live, so the edge
  #    did not check keys at all (docs/research/private-api-model-source.md,
  #    "Headless bootstrap probe").
  # Never `systemctl restart nginx`: its ExecStartPre wipes unifi-core's site
  # configs.
  docker exec -d "$c" sh -c '
    d=/data/unifi-core/config/http; mark=/tmp/nginx-keeper.mark
    while [ ! -d "$d" ]; do sleep 1; done
    touch -d @0 "$mark"
    while true; do
      for f in $(grep -rls "listen \[::\]" "$d" /etc/nginx 2>/dev/null); do
        sed -i "/listen \[::\]/d" "$f"
      done
      if [ -n "$(find "$d" -name "*.conf" -newer "$mark" 2>/dev/null | head -n1)" ]; then
        sleep 1
        touch "$mark"
        s="$d/uos-internal.sock"
        if [ -S "$s" ] && ! ss -lx | grep -qF "$s"; then rm -f "$s"; echo "$(date +%T) removed stale uos-internal.sock"; fi
        if nginx -s reload 2>>/tmp/nginx-reload.err; then echo "$(date +%T) reloaded"; fi
      fi
      sleep 2
    done >/tmp/nginx-keeper.log 2>&1'
  sleep 3
  docker exec "$c" systemctl restart unifi-core || true
}

# live_up boots a fresh controller from the pinned image (no volume, no seed).
live_up() {
  live_uos_image || return 1
  live_uos_env
  live_log "booting a fresh UniFi OS Server ($E2E_IMAGE), sandbox=$(live_sandbox)"
  live_compose up -d || return 1
  live_sandbox_fixups
}

# live_bootstrap completes first-run setup and mints the key (test/live/uosboot,
# its own module, standard library only) and exports it as UNIFI_APIKEY. The
# key reaches this shell on uosboot's stdout only, never a command line or a
# file; the throwaway owner's password never leaves uosboot.
live_bootstrap() {
  local bin="$LIVE_WORK/uosboot" start
  (cd "$LIVE_HERE/uosboot" && CGO_ENABLED=0 go build -o "$bin" .) || return 1
  start=$(date +%s)
  UNIFI_APIKEY=$("$bin" -host "$LIVE_ADDR") || { echo "ERROR: headless bootstrap failed" >&2; return 1; }
  export UNIFI_APIKEY
  live_log "headless setup + key mint done in $(( $(date +%s) - start ))s"
}

# live_wait_ready polls the official sites list with the key until it answers
# JSON (the edge answers an HTML loading page well before the API is up).
live_wait_ready() {
  local url="https://$LIVE_ADDR/proxy/network/integration/v1/sites" start body
  start=$(date +%s)
  live_log "waiting for authenticated JSON on $url (limit 20 min)"
  while [ $(( $(date +%s) - start )) -lt 1200 ]; do
    # The header goes in on stdin (printf is a builtin), never in curl's argv.
    body=$(printf 'X-API-KEY: %s\n' "$UNIFI_APIKEY" | curl -sk --max-time 5 -H @- "$url" 2>/dev/null || true)
    case "$body" in
      '{'*'"data"'*) live_log "controller ready after $(( $(date +%s) - start ))s"; return 0 ;;
    esac
    sleep 5
  done
  echo "ERROR: the integration API did not serve JSON on $url within 20 min" >&2
  return 1
}

# live_edge_enforces checks that the edge itself refuses a request without a
# key (an edge 401, not the Network app's): proof that nginx runs the
# post-setup config and the key above was checked by unifi-core.
live_edge_enforces() {
  local body
  body=$(curl -sk --max-time 10 "https://$LIVE_ADDR/proxy/network/integration/v1/sites" 2>/dev/null || true)
  case "$body" in
    *'"error":{"code":401'*) live_log "edge enforces auth (401 without a key)"; return 0 ;;
  esac
  echo "ERROR: the edge did not refuse a keyless request itself (got: ${body:0:200})" >&2
  return 1
}

# --- the seed path (E2E_SEED=1; superseded by live_up + live_bootstrap) -------
# The committed seed (test/e2e/unifi-seed.tgz) is a hieutq/unifi-os-server
# volume snapshot with a wizard-completed controller and a key (seed.env).
LIVE_SEED_DIGEST="sha256:3e8854769d634ed5b7b4610b187479226fb8f47178552d1764b1b1db68c8621e"
LIVE_SEED_REPO="hieutq/unifi-os-server"
LIVE_SEED_MIRROR="mirror.gcr.io/hieutq/unifi-os-server"

# live_seed_image sets E2E_IMAGE to a local reference of the seed's image
# digest: already present, else Docker Hub, else the mirror (same digest).
live_seed_image() {
  if [ -n "${E2E_IMAGE:-}" ]; then
    live_log "image: $E2E_IMAGE (E2E_IMAGE override)"; return 0
  fi
  local ref i
  for ref in "$LIVE_SEED_REPO@$LIVE_SEED_DIGEST" "$LIVE_SEED_MIRROR@$LIVE_SEED_DIGEST"; do
    if docker image inspect "$ref" >/dev/null 2>&1; then
      export E2E_IMAGE="$ref"; live_log "image: $ref (already local)"; return 0
    fi
  done
  for ref in "$LIVE_SEED_REPO@$LIVE_SEED_DIGEST" "$LIVE_SEED_MIRROR@$LIVE_SEED_DIGEST"; do
    for i in 1 2 3 4; do
      if docker pull -q "$ref" >/dev/null 2>&1; then
        export E2E_IMAGE="$ref"; live_log "image: $ref (pulled)"; return 0
      fi
      sleep $((i * 15))
    done
    live_log "image: pull of $ref failed"
  done
  echo "ERROR: cannot get $LIVE_SEED_REPO@$LIVE_SEED_DIGEST from Docker Hub or $LIVE_SEED_MIRROR" >&2
  return 1
}

# live_restore recreates LIVE_VOLUME from LIVE_SEED with the image's own tar.
live_restore() {
  local abs
  abs=$(cd "$(dirname "$LIVE_SEED")" && pwd)/$(basename "$LIVE_SEED")
  live_log "restoring the seed into $LIVE_VOLUME"
  docker volume rm "$LIVE_VOLUME" >/dev/null 2>&1 || true
  docker volume create "$LIVE_VOLUME" >/dev/null
  docker run --rm --entrypoint /bin/sh -v "$LIVE_VOLUME":/unifi -v "$abs":/seed/unifi-seed.tgz:ro "$E2E_IMAGE" \
    -c "tar -xpzf /seed/unifi-seed.tgz -C /unifi && rm -f /unifi/data/postgresql/postmaster.pid /unifi/db/mongod.lock 2>/dev/null; true"
}

live_teardown() {
  live_compose down -v >/dev/null 2>&1 || true
  [ -z "${LIVE_VOLUME:-}" ] || docker volume rm "$LIVE_VOLUME" >/dev/null 2>&1 || true
}
