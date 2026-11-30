#!/usr/bin/env bash
# The release build (docs/RELEASING.md): every versioned asset of release
# VERSION, the ones @semantic-release/github attaches to the GitHub Release.
#
#   .github/release-build.sh VERSION
#
# semantic-release runs it as @semantic-release/exec's prepareCmd with the
# version it computed (after the changelog plugin has written CHANGELOG.md,
# which the plugin archives carry, and before the git plugin commits and
# pushes it). CI's release-build job runs it on every pull request with a
# made-up version, so a broken release build fails on the PR, not on main.
#
# It builds the plugin for every target plus the checksums (make dist), the
# Python SDK's sdist and wheel (make sdk-dist), then proves a clean offline
# install through the SDK's pluginDownloadURL (make release-verify; Docker,
# the Pulumi CLI on PATH or PULUMI=). Set RELEASE_VERIFY=0 to skip the proof.
#
# The version is handed to the build (the linker's -X and gen-sdk --version),
# never written into a tracked file: the check at the end fails if the build
# left any tracked file other than CHANGELOG.md changed, so nothing but the
# changelog can ride along in the release commit.
set -euo pipefail

VERSION=${1:?usage: release-build.sh VERSION (X.Y.Z)}
if [[ ! "$VERSION" =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]; then
  echo "release-build: '$VERSION' is not a release version (X.Y.Z)" >&2
  exit 2
fi
cd "$(dirname "$0")/.."

make dist sdk-dist VERSION="$VERSION"
if [ "${RELEASE_VERIFY:-1}" != 0 ]; then
  make release-verify VERSION="$VERSION" PULUMI="${PULUMI:-pulumi}"
fi

changed=$(git status --porcelain --untracked-files=no -- . ':(exclude)CHANGELOG.md')
if [ -n "$changed" ]; then
  echo "release-build: the build changed tracked files (the version is handed to builds, never stamped):" >&2
  echo "$changed" >&2
  exit 1
fi
echo "release-build: $VERSION built"
ls -l build/release/plugin build/release/python
