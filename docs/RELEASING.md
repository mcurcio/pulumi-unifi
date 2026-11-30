# Releasing

Releases are automatic: **merging a pull request to `main` is the release** (owner, 2026-11-30:
"if i approve merges to main, thats equivalent to my approving an automated release"). There is no
release PR, no hand-made tag, no hand-edited version and no approval step before PyPI.
[semantic-release](https://semantic-release.gitbook.io/) runs in `.github/workflows/ci.yml`, job
`release`, after every check of the push to `main` passed. Nothing has been released by this flow
yet; the first release's version is an owner decision (below, *The first release*).

## How a release happens

1. A pull request merges to `main`. CI runs every check on the push (`test`, `determinism`,
   `sdk-smoke`, `contract`, `contract-delta`, `conform`, `test-mock`).
2. The `release` job (`needs:` all of them; push to `main` only; concurrency group `release`,
   never cancelled) first runs the contract gate against the previous release tag
   (`make contract-delta CONTRACT_BASE_REF=<previous tag>`, below), then `npx semantic-release`
   (`package.json`, `package-lock.json`, `.releaserc.json`, under the Node of `.nvmrc`):
   - **analyze:** the Conventional Commits since the last `v*` tag decide the step (next section).
     None that asks for a release: the job ends, nothing is released.
   - **verify:** the version and tag go to the job's outputs (`version`, `tag`).
   - **prepare:** `@semantic-release/changelog` prepends the release notes to `CHANGELOG.md`;
     `@semantic-release/exec` runs `.github/release-build.sh <version>`: the plugin for linux,
     darwin and windows on amd64 and arm64 (`pulumi-resource-unifi-v<V>-<os>-<arch>.tar.gz`, the
     binary at the archive's root) plus `pulumi-resource-unifi-v<V>-checksums.txt` (`make dist`),
     the SDK's sdist and wheel (`make sdk-dist`), and the clean offline install proof
     (`make release-verify`, below). The version is handed to the build (the linker's `-X`,
     `gen-sdk --version`) and never written into a tracked file; the script fails if the build
     changed any tracked file but `CHANGELOG.md`. Then `@semantic-release/git` commits
     `CHANGELOG.md` alone as `chore(release): <version> [skip ci]` and pushes it to `main`.
   - **publish:** the tag `v<version>` on that commit, and the GitHub Release (published, not a
     draft) with the notes and the assets: the plugin archives, the checksums, the sdist and the
     wheel. Comments, labels and failure issues are off.
   - Then the job attests the assets' provenance (GitHub artifact attestations:
     `gh attestation verify <file> -R mcurcio/pulumi-unifi`).
3. The jobs after it read the release job's outputs (empty: nothing released, they are skipped):
   - `pypi` downloads the release's sdist and wheel, verifies their attestations, and uploads them
     to PyPI as `pulumi-unifi` (trusted publishing from the environment `pypi`, no reviewer). The
     GitHub Release is already published, so the SDK never names a plugin `pulumi up` cannot
     download.
   - `docs` calls `docs.yml` with the tag: the version's docs are published and `latest` moves
     onto them. (A tag or release made with the job's token starts no other workflow, so nothing
     may listen for tags.)

The live tiers stay local (owner answer C1, "run before each release"): with a release on every
merge, that means before merging a pull request whose commits ask for a release (`make test-live`,
`make test-regression`; test/e2e/README.md).

The version lives only in the tag, the GitHub Release and `CHANGELOG.md`. A build without
`VERSION=` takes it from the tag on HEAD (`tools/release/version.sh`: `X.Y.Z` on a commit tagged
`vX.Y.Z`, else the unreleased `0.0.0-dev`). A dev build's SDK names no plugin version; a release's
SDK names its own version and the schema's `pluginDownloadURL`
(`github://api.github.com/mcurcio/pulumi-unifi`), so `pulumi up` downloads exactly that plugin.

## Conventional Commits decide the version

Every commit in the merged range counts, so a merge commit keeps its pull request's commits; a
**squash-merge counts only its title**, so the title must be a Conventional Commit too.

| Commit | Release |
|---|---|
| `fix:`, `perf:`, a git revert, `build(deps):` (a dependency or pinned-input bump: the spec, the installer, a tool) | patch |
| `feat:` | minor |
| any type with `!` (`feat!:`, `refactor(acl)!:`), or a `BREAKING CHANGE:` footer | major |
| `chore`, `docs`, `ci`, `test`, `refactor`, `build`, `style`, and anything not a Conventional Commit | none |

A change that should ship needs `fix` or `feat`; a change users must act on needs the breaking
marker. Release notes are written from these commits (Features, Bug Fixes, Performance, Reverts,
Dependencies, and the breaking changes).

**The contract gate** (`make contract-delta`, docs/design/contract-first.md §7): every change to
the committed contract (and to the schema it emits) is classified, and the commits that make it
must declare at least what it needs: a **breaking** change a breaking marker, an **additive** one a
`feat`, a **compatible** one a `fix`. CI's `contract-delta` job checks the pull request's commits
and its title against its base, and the push's range on `main`; the `release` job checks
everything since the previous release tag before semantic-release runs. A rename without an alias
always fails, whatever the commits say. The rule lives in `provider/pkg/release` (its tests tie it
to `.releaserc.json`). The marker is what the gate requires, not the version number: how a marker
maps to a version is semantic-release's (and the 0.x choice below), so the gate holds either way.

## The release build on every pull request

CI's `release-build` job runs `.github/release-build.sh 0.0.0` (a made-up version) on every pull
request from this repository, and `npm ci` from the lockfile, so a broken release build fails the
pull request, not `main`. Locally, `make release-dryrun PULUMI=<the pinned CLI>` (Docker; the model
and spec as for `make build`) does the same for `VERSION` (default `0.0.0`). The install proof
(`make release-verify`, `test/release/verify.sh`) checks each archive's name, checksum and binary
format, that the wheel's `pulumi-plugin.json` names the plugin, the version and the schema's
`pluginDownloadURL`, and then, in a clean container with only the Pulumi CLI on a Docker network
with no route out, runs `pulumi plugin install resource unifi <version> --server
github://api.github.com/mcurcio/pulumi-unifi` against a stand-in for GitHub's releases API
(`test/release/fakegh`) serving `build/release/plugin/`, then runs the installed plugin (it serves
its schema). What it cannot prove before a real release is that GitHub itself serves the assets.

`npx semantic-release --dry-run --no-ci` (after `npm ci`, with a GitHub token in `GITHUB_TOKEN`
that can read the repository) prints the next version and its notes without changing anything.

## The first release

The tag `v0.0.1` (a pre-release from before the contract existed) is reachable from `main`, so
semantic-release starts from it, and the history since holds breaking markers (`feat!:` and a
`BREAKING CHANGE:` footer). As configured, the first release is therefore **1.0.0**.
semantic-release has no 0.x mode, so staying on 0.x (the earlier plan was `v0.1.0`, owner answer
R1) is an owner decision; the options:

- **Accept 1.0.0.** Nothing to change. From then on a breaking marker makes the next major.
- **Stay on 0.x.** A seed tag does not help here (`v0.0.1` already exists, and a breaking marker
  makes 1.0.0 from any 0.x tag). The commit analyzer needs one more release rule in
  `.releaserc.json`, `{ "breaking": true, "release": "minor" }`, so a breaking marker bumps the
  minor (the first release would be 0.1.0, as SemVer §4 allows on 0.x); removing that rule later
  is the step to 1.0.0. The contract gate is unchanged either way (it requires the marker, not a
  version number), and `TestReleaseRulesMatchReleaserc` accepts such a type-less rule.

If the `release` job fails after `@semantic-release/git` pushed the `CHANGELOG.md` commit and the
tag, no rerun recovers it: make the GitHub Release by hand from that version's `CHANGELOG.md`
section (`gh release create v<version> --verify-tag`), attach the assets
(`.github/release-build.sh <version>` on the tag) and run the `pypi` job's steps. A rerun of only
a failed `pypi` or `docs` job finds the version in the release job's outputs.

## Owner setup (one time)

1. **PyPI trusted publisher.** PyPI matches the workflow file that asks for the OIDC token, and
   that is now `ci.yml`. On pypi.org (the account that owns or will own `pulumi-unifi`): Your
   account → Publishing (or the project's Settings → Publishing once it exists). Change the
   existing publisher, or add one (a *pending publisher* while the project does not exist):
   - PyPI project name: `pulumi-unifi`
   - Owner: `mcurcio`
   - Repository name: `pulumi-unifi`
   - Workflow name: **`ci.yml`** (was `release.yml`, which is gone)
   - Environment name: `pypi`

   The first successful publish creates the project. Enable two-factor authentication on the
   account (PyPI requires it for project owners).
2. **GitHub environment `pypi`.** Repository Settings → Environments → `pypi` (create it if
   missing). **No required reviewers** and no wait timer: the merge was the approval. To keep it
   to releases, under *Deployment branches and tags* choose *Selected branches and tags* and add
   the branch `main` (the job runs on a push to `main`, not on the tag). No secrets.
3. **Pushing the CHANGELOG commit.** The `release` job pushes with the workflow's `GITHUB_TOKEN`
   (`contents: write`; the push and the tag start no workflow, and `[skip ci]` guards it). That
   works while `main` lets `GITHUB_TOKEN` push. If `main` gets a branch protection rule or a
   ruleset that requires pull requests or status checks, `GITHUB_TOKEN` cannot bypass it: add a
   bypass for a token the owner creates (a fine-grained token or GitHub App with contents
   read/write on this repository), store it as a repository secret, and have the `release`
   job's semantic-release step use it as `GITHUB_TOKEN`.
4. **Required checks.** Mark `release-build` a required status check alongside the others.
5. **Releases and attestations** need no setup: the job's token publishes the release
   (`contents: write`) and writes the attestations (`attestations: write`, `id-token: write`).
