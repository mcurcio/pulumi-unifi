#!/usr/bin/env bash
# The base a contract comparison starts from (docs/design/contract-first.md
# §7.2), for make contract-delta (on a PR, a push, and the release job):
#
#   base.sh REF DIR
#
# DIR (emptied first) gets REF's contract/ and bindings/ and, when REF has a
# contract, DIR/schema.json: the schema REF's OWN emitter emits from them
# (with the borrowed descriptions of REF's pinned spec). That is what lets
# the delta see a schema change no contract edit made (a change to the
# emitter, or to a borrowed description's source). The emitter runs from an
# archive of REF's provider/ with this tree's provider/cmd/contract-emit
# copied in (it uses only contract.Load, ResolveDocs and Emit). A REF with no
# contract (its first introduction) leaves DIR empty. Model-free.
set -euo pipefail

if [ $# -ne 2 ] || [ -z "$1" ] || [ -z "$2" ]; then
  echo "usage: $0 REF DIR" >&2
  exit 2
fi
ref=$1
root=$(cd "$(dirname "$0")/../.." && pwd)
mkdir -p "$2"
dir=$(cd "$2" && pwd)
case "$dir" in
  "$root"/build/*) ;;
  *) echo "$0: DIR must be under $root/build (got $dir)" >&2; exit 2 ;;
esac
rm -rf "${dir:?}"/* "$dir"/.[!.]* 2>/dev/null || true

cd "$root"
if ! git cat-file -e "$ref:contract/provider.yaml" 2>/dev/null; then
  echo "$0: $ref has no contract (first introduction)"
  exit 0
fi
git archive "$ref" contract bindings | tar -x -C "$dir"

# REF's emitter, in a scratch tree beside the contract it reads.
src="$dir/.src"
mkdir -p "$src"
git archive "$ref" provider openapi | tar -x -C "$src"
mkdir -p "$src/provider/cmd/contract-emit"
cp provider/cmd/contract-emit/main.go "$src/provider/cmd/contract-emit/main.go"

# REF's pinned spec: this tree's copy when the pin is the same, else fetched.
spec_args=()
# shellcheck disable=SC1091
SPEC_VERSION=$(. "$src/openapi/pin.env" && echo "$SPEC_VERSION")
spec="$src/openapi/unifi-network-$SPEC_VERSION.json"
if cmp -s openapi/pin.env "$src/openapi/pin.env" && [ -f "openapi/unifi-network-$SPEC_VERSION.json" ]; then
  cp "openapi/unifi-network-$SPEC_VERSION.json" "$spec"
else
  "$src/openapi/fetch.sh" >&2
fi
spec_args=(-spec "$spec")

(cd "$src/provider" && go run ./cmd/contract-emit -root "$dir" "${spec_args[@]}" -out "$dir/schema.json")
rm -rf "$src"
echo "$0: the schema $ref emits: $dir/schema.json"
