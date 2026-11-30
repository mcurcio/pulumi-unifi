#!/usr/bin/env bash
# Free the pinned installer's cache once its derivatives exist (`make uos-prune`).
#
# Removes, under <cache>/<UOS_SHA256>/ only:
#   - image.tar: the second copy of the controller image the old loader kept
#     (the live tiers now stream it into `docker load`);
#   - installer (875 MB): only when the extracted model exists, so codegen needs
#     no download. A live run fetches it again only to load the controller image
#     when Docker lacks its tag (or E2E_RELOAD=1), and a pin bump fetches the new
#     one.
# Never touches a UOS_INSTALLER=<path> copy outside the cache.
#
# Usage: uos/prune.sh [model-path]   (default build/uos/model.json)
set -euo pipefail

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=pin.env
. "$here/pin.env"

# The pin must name one installer, so the paths below can only ever be inside
# that installer's own cache directory.
if ! [[ "${UOS_SHA256:-}" =~ ^[0-9a-f]{64}$ ]]; then
  echo "uos-prune: uos/pin.env has no valid UOS_SHA256; nothing removed" >&2
  exit 1
fi
cache="${UNIFI_UOS_CACHE:-$HOME/.cache/pulumi-unifi/uos}"
dir="$cache/$UOS_SHA256"
model="${1:-build/uos/model.json}"

if [ ! -d "$dir" ]; then
  echo "uos-prune: nothing cached for this pin ($dir)"
  exit 0
fi

rm -f -- "$dir/image.tar"
find "$dir" -maxdepth 1 -name '.image.tar.*' -type f -delete

if [ ! -f "$model" ]; then
  echo "uos-prune: kept $dir/installer: $model is missing (make uos-model first)"
  exit 0
fi
tag="uosserver:uos-${UOS_VERSION}-${UOS_SHA256:0:12}"
if ! docker image inspect "$tag" >/dev/null 2>&1; then
  echo "uos-prune: note: Docker has no $tag; the next live run downloads the installer again"
fi
rm -f -- "$dir/installer"
rmdir -- "$dir" 2>/dev/null || true
echo "uos-prune: removed the cached installer and image copy for UniFi OS Server $UOS_VERSION"
