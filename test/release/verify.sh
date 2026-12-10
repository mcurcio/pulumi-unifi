#!/usr/bin/env bash
# The release dry run's install proof (make release-verify; docs/BUILD-PLAN.md
# Phase 5). Given the assets `make dist sdk-dist` built for VERSION, it checks
# that
#   1. every plugin target has its archive, named the way Pulumi's github://
#      plugin source looks it up (pulumi-resource-unifi-native-v<V>-<os>-<arch>.tar.gz),
#      holding the plugin binary for that OS and arch at its root, and the
#      checksums file covers each;
#   2. the SDK wheel and sdist carry VERSION, and the wheel's
#      pulumi-plugin.json names the plugin, VERSION and the schema's
#      pluginDownloadURL (the server `pulumi up` downloads the plugin from);
#   3. a clean container with only the Pulumi CLI, on a Docker network with
#      no route out, installs the plugin through that very URL
#      (github://api.github.com/<owner>/<repo>) from a stand-in GitHub API
#      (test/release/fakegh) answering as api.github.com, then runs it: the
#      plugin serves its schema.
# What it cannot prove before a real release: that GitHub itself serves the
# assets, which needs the release published (the API lists no draft's
# assets to an anonymous client, so a draft is not installable).
#
# usage: verify.sh VERSION PULUMI RELEASE_DIR
set -euo pipefail

VERSION=${1:?usage: verify.sh VERSION PULUMI RELEASE_DIR}
PULUMI=${2:?usage: verify.sh VERSION PULUMI RELEASE_DIR}
RELEASE_DIR=${3:?usage: verify.sh VERSION PULUMI RELEASE_DIR}
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
SCHEMA="$ROOT/provider/cmd/pulumi-resource-unifi-native/schema.json"
IMAGE=${RELEASE_VERIFY_IMAGE:-mirror.gcr.io/library/debian:bookworm-slim}
PLUGIN=pulumi-resource-unifi-native
TARGETS="linux-amd64 linux-arm64 darwin-amd64 darwin-arm64 windows-amd64 windows-arm64"

fail() { echo "release-verify: FAIL: $*" >&2; exit 1; }
case "$VERSION" in *-dev) fail "VERSION is $VERSION (untagged): pass VERSION=X.Y.Z" ;; esac
PULUMI=$(command -v "$PULUMI") || fail "no Pulumi CLI at '$2' (PULUMI=<path>)"
PULUMI_DIR=$(cd "$(dirname "$PULUMI")" && pwd)
[ -f "$SCHEMA" ] || fail "no $SCHEMA (make generate_schema)"
PLUGIN_DIR="$RELEASE_DIR/plugin"
PY_DIR="$RELEASE_DIR/python"

# --- 1. the plugin archives -------------------------------------------------
echo "== plugin assets ($PLUGIN_DIR)"
(cd "$PLUGIN_DIR" && sha256sum -c --strict "$PLUGIN-v$VERSION-checksums.txt") || fail "checksums"
magic() { head -c 4 "$1" | od -An -tx1 | tr -d ' \n'; }
WORK=$(mktemp -d "$RELEASE_DIR/verify.XXXXXX")
NET="release-verify-$$"
SERVER="release-verify-gh-$$"
cleanup() {
  docker rm -f "$SERVER" >/dev/null 2>&1 || true
  docker network rm "$NET" >/dev/null 2>&1 || true
  [ -n "${WORK:-}" ] && [ -d "$WORK" ] && rm -rf -- "${WORK:?}"
}
trap cleanup EXIT
n=0
for t in $TARGETS; do
  os=${t%-*}; arch=${t#*-}; exe=$PLUGIN; [ "$os" = windows ] && exe=$PLUGIN.exe
  a="$PLUGIN_DIR/$PLUGIN-v$VERSION-$t.tar.gz"
  [ -f "$a" ] || fail "missing asset $(basename "$a")"
  grep -q "  $(basename "$a")\$" "$PLUGIN_DIR/$PLUGIN-v$VERSION-checksums.txt" || fail "$(basename "$a") is not in the checksums"
  tar -tzf "$a" | grep -qx "\./$exe\|$exe" || fail "$(basename "$a") has no $exe at its root"
  mkdir -p "$WORK/x/$t" && tar -xzf "$a" -C "$WORK/x/$t"
  m=$(magic "$WORK/x/$t/$exe")
  case "$os:$m" in
    linux:7f454c46 | darwin:cffaedfe | windows:4d5a*) ;;
    *) fail "$(basename "$a"): $exe is not a $os binary (magic $m)" ;;
  esac
  echo "ok   $(basename "$a") ($os/$arch, $(wc -c <"$a") bytes)"
  n=$((n + 1))
done
[ "$n" -eq 6 ] || fail "$n of 6 targets"

# --- 2. the SDK -------------------------------------------------------------
echo "== Python SDK ($PY_DIR)"
WHEEL=$(ls "$PY_DIR"/pulumi_unifi_native-"$VERSION"-py3-none-any.whl 2>/dev/null) || fail "no wheel for $VERSION"
SDIST=$(ls "$PY_DIR"/pulumi_unifi_native-"$VERSION".tar.gz 2>/dev/null) || fail "no sdist for $VERSION"
SERVER_URL=$(python3 -I - "$WHEEL" "$SCHEMA" "$VERSION" <<'EOF'
import json, sys, zipfile
wheel, schema, version = sys.argv[1:]
with zipfile.ZipFile(wheel) as z:
    plugin = json.loads(z.read("pulumi_unifi_native/pulumi-plugin.json"))
want = json.load(open(schema))["pluginDownloadURL"]
problems = []
if plugin.get("resource") is not True or plugin.get("name") != "unifi-native":
    problems.append(f"pulumi-plugin.json names {plugin.get('name')!r}, not the unifi-native resource plugin")
if plugin.get("version") != version:
    problems.append(f"pulumi-plugin.json version {plugin.get('version')!r}, want {version!r}")
if plugin.get("server") != want:
    problems.append(f"pulumi-plugin.json server {plugin.get('server')!r}, want the schema's {want!r}")
if problems:
    sys.exit("; ".join(problems))
print(want)
EOF
) || fail "the wheel's plugin metadata"
tar -xzOf "$SDIST" "pulumi_unifi_native-$VERSION/pyproject.toml" | grep -q "^ *version = \"$VERSION\"" || fail "the sdist's pyproject.toml is not version $VERSION"
echo "ok   $(basename "$WHEEL"), $(basename "$SDIST"): plugin unifi-native v$VERSION from $SERVER_URL"

# github://<host>/<owner>/<repo>
rest=${SERVER_URL#github://}
[ "$rest" != "$SERVER_URL" ] || fail "pluginDownloadURL $SERVER_URL is not a github:// URL"
GH_HOST=${rest%%/*}; rest=${rest#*/}; GH_OWNER=${rest%%/*}; GH_REPO=${rest#*/}
[ -n "$GH_HOST" ] && [ -n "$GH_OWNER" ] && [ -n "$GH_REPO" ] && [ "$GH_REPO" != "$rest/" ] || fail "cannot parse $SERVER_URL"

# --- 3. install through the pluginDownloadURL, offline ----------------------
echo "== install through $SERVER_URL (no route out; GitHub stand-in)"
case "$(uname -m)" in x86_64 | amd64) ARCH=amd64 ;; aarch64 | arm64) ARCH=arm64 ;; *) fail "unsupported host arch $(uname -m)" ;; esac
(cd "$ROOT/test/release/fakegh" && CGO_ENABLED=0 GOOS=linux GOARCH=$ARCH go build -trimpath -o "$WORK/fakegh" .)
mkdir -p "$WORK/ca"
docker network create --internal "$NET" >/dev/null
docker run -d --name "$SERVER" --network "$NET" --network-alias "$GH_HOST" \
  -v "$WORK/fakegh:/fakegh:ro" -v "$(cd "$PLUGIN_DIR" && pwd):/assets:ro" -v "$WORK/ca:/ca" \
  "$IMAGE" /fakegh -host "$GH_HOST" -owner "$GH_OWNER" -repo "$GH_REPO" -version "$VERSION" \
  -assets /assets -ca /ca/ca.pem >/dev/null
for _ in $(seq 1 50); do [ -s "$WORK/ca/ca.pem" ] && break; sleep 0.2; done
[ -s "$WORK/ca/ca.pem" ] || { docker logs "$SERVER" >&2; fail "the GitHub stand-in did not start"; }

# The client: the image, the Pulumi CLI (read-only) and the CA; nothing else.
set +e
docker run --rm --network "$NET" \
  -v "$PULUMI_DIR:/opt/pulumi:ro" -v "$WORK/ca/ca.pem:/etc/release-verify-ca.pem:ro" \
  -e SSL_CERT_FILE=/etc/release-verify-ca.pem -e PULUMI_HOME=/tmp/pulumi-home \
  -e PULUMI_SKIP_UPDATE_CHECK=1 -e PULUMI_CONFIG_PASSPHRASE= -e PATH=/opt/pulumi:/usr/bin:/bin \
  -e V="$VERSION" -e URL="$SERVER_URL" \
  "$IMAGE" sh -ec '
    echo "client: $(pulumi version), $(uname -m); plugins before:"; pulumi plugin ls
    if getent hosts get.pulumi.com >/dev/null 2>&1; then echo "client has a route out" >&2; exit 3; fi
    pulumi plugin install resource unifi-native "$V" --server "$URL"
    pulumi plugin ls --json > /tmp/ls.json
    grep -Eq "\"name\": *\"unifi-native\"" /tmp/ls.json && grep -Eq "\"version\": *\"$V\"" /tmp/ls.json
    bin=$PULUMI_HOME/plugins/resource-unifi-native-v$V/pulumi-resource-unifi-native
    test -x "$bin"
    cd /tmp && pulumi package get-schema "$bin" > /tmp/schema.json
    grep -Eq "\"name\": *\"unifi-native\"" /tmp/schema.json
    grep -Eq "\"pluginDownloadURL\": *\"$URL\"" /tmp/schema.json
    echo "client: installed unifi-native v$V from $URL; the plugin serves its schema ($(wc -c </tmp/schema.json) bytes)"
  '
rc=$?
set -e
echo "-- GitHub stand-in requests:"
docker logs "$SERVER" 2>&1 | sed 's/^/   /'
[ "$rc" -eq 0 ] || fail "the clean client could not install the plugin (exit $rc)"
docker logs "$SERVER" 2>&1 | grep -q "GET /repos/$GH_OWNER/$GH_REPO/releases/tags/v$VERSION .*-> 200" || fail "the client did not look the release up"
docker logs "$SERVER" 2>&1 | grep -q "GET /repos/$GH_OWNER/$GH_REPO/releases/assets/[0-9]* accept=\"application/octet-stream\" -> 200" || fail "the client did not download an asset"
echo "release-verify: OK: v$VERSION, 6 plugin targets, the SDK, and a clean offline install through $SERVER_URL"
