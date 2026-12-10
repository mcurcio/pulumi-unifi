#!/usr/bin/env bash
# The provider's version when make runs without VERSION= (docs/RELEASING.md;
# a release build is handed the version semantic-release computed): the
# plugin and the Python SDK carry the same one, taken from a git tag.
#
#   version.sh          the version of HEAD: X.Y.Z when HEAD carries exactly
#                       one release tag vX.Y.Z, else the unreleased dev
#                       version 0.0.0-dev (an untagged build is never a release)
#   version.sh vX.Y.Z   the version of that release tag, or an error when the
#                       tag is not a release tag
#
# A release tag is v<major>.<minor>.<patch>, no leading zeros, no pre-release
# or build suffix (the Python SDK's version is the same string, so it must
# also be a valid PEP 440 version without translation).
set -euo pipefail

DEV=0.0.0-dev
re='^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'

if [ $# -gt 1 ]; then
  echo "usage: $0 [vX.Y.Z]" >&2
  exit 2
fi
if [ $# -eq 1 ]; then
  if [[ ! "$1" =~ $re ]]; then
    echo "$0: '$1' is not a release tag (vX.Y.Z, e.g. v0.1.0)" >&2
    exit 1
  fi
  echo "${1#v}"
  exit 0
fi

cd "$(dirname "$0")/../.."
tags=$(git tag --points-at HEAD 2>/dev/null | grep -E "$re" || true)
case "$(printf '%s' "$tags" | grep -c . || true)" in
  0) echo "$DEV" ;;
  1) echo "${tags#v}" ;;
  *) echo "$0: HEAD carries more than one release tag: $(echo $tags)" >&2; exit 1 ;;
esac
