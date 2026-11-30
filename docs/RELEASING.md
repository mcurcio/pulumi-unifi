# Releasing

The release pipeline (docs/BUILD-PLAN.md Phase 5) is `.github/workflows/release.yml`, driven by the
Makefile's release targets. It is built and dry-run; **nothing has been released yet**. The first
release is planned as `v0.1.0`.

## Versions

- A release is a git tag `vX.Y.Z` (no leading zeros, no pre-release or build suffix). The plugin
  and the Python SDK carry the same version, taken from the tag: `tools/release/version.sh` prints
  `X.Y.Z` for a commit carrying the tag, `0.0.0-dev` for any other build.
- A dev build's SDK names no plugin version (its plugin comes from `PATH` or `make install`); a
  release's SDK names its own version and the schema's `pluginDownloadURL`
  (`github://api.github.com/mcurcio/pulumi-unifi`), so `pulumi up` downloads exactly that plugin.
- **The step must cover the contract changes** (`make release-check RELEASE_TAG=vX.Y.Z`, run on
  every tag): the contract at the previous release tag (the greatest release tag below the new one
  reachable from it, `release.Previous`) against the tagged one, and the schema each one's own
  emitter emits, classified by `make contract-delta`'s classifiers (docs/design/contract-first.md §7.3). From `1.0.0`, a breaking
  change needs a major step, an additive one a minor, anything else a patch. Before `1.0.0` the
  minor number is the compatibility boundary (SemVer §4): a breaking change needs a minor step, an
  additive one a patch. A larger step than needed is always allowed. A previous release with no
  contract (`v0.0.1`, before the contract existed) needs no particular step.
- `CHANGELOG.md` must have a `## [X.Y.Z]` section for the tag; it becomes the release notes.

## Cutting a release

1. On `main`, move the `## [Unreleased]` entries under a new `## [X.Y.Z] - <date>` heading (keep
   an empty `## [Unreleased]` with its `### Breaking` subsection above it) and merge that.
2. Check the step locally: `make release-check RELEASE_TAG=vX.Y.Z`.
3. Tag and push: `git tag vX.Y.Z && git push origin vX.Y.Z`.
4. The workflow builds the plugin for linux, darwin and windows on amd64 and arm64
   (`pulumi-resource-unifi-vX.Y.Z-<os>-<arch>.tar.gz`, the binary at the archive's root, plus
   `pulumi-resource-unifi-vX.Y.Z-checksums.txt`) and the SDK's sdist and wheel, proves a clean
   install through the `pluginDownloadURL` (below), attests the assets' provenance (GitHub
   artifact attestations: `gh attestation verify <file> -R mcurcio/pulumi-unifi`), and opens a
   **draft** GitHub release holding them.
5. Review the draft and **publish** it. Until it is published `pulumi up` cannot download the
   plugin: GitHub's API lists no draft's assets to an anonymous client.
6. Only after the draft is published, approve the `pypi` deployment, when the environment exists
   (next section); the job then uploads the sdist and wheel to PyPI as `pulumi-unifi`. The publish
   job does not wait for the draft, and a PyPI release cannot be replaced: an SDK published while
   the release is still a draft names a plugin `pulumi up` cannot download yet.

A `workflow_dispatch` run is a dry run of steps 4 and the install proof for the version given
(default `0.0.0`): it drafts, uploads and publishes nothing.

## Owner setup (one time, before the first release)

PyPI publishing uses [trusted publishing](https://docs.pypi.org/trusted-publishers/) (OIDC): no
token is stored anywhere. The publish job runs only when the GitHub environment `pypi` exists and
carries a **Required reviewers** rule naming at least one reviewer (a wait timer or a deployment
branch rule alone does not count); until then it is skipped with a notice and the release stops at the
draft.

1. **GitHub environment.** Repository Settings → Environments → New environment, named exactly
   `pypi`. Add a protection rule: **Required reviewers** (yourself). Under **Deployment branches
   and tags**, choose *Selected branches and tags* and add the tag rule `v*`. No secrets.
2. **PyPI trusted publisher.** On pypi.org (signed in as the account that will own the project):
   Your account → Publishing → *Add a new pending publisher* (the project does not exist yet):
   - PyPI project name: `pulumi-unifi`
   - Owner: `mcurcio`
   - Repository name: `pulumi-unifi`
   - Workflow name: `release.yml`
   - Environment name: `pypi`

   The first successful publish creates the project and makes the publisher permanent. Enable
   two-factor authentication on the account (PyPI requires it for project owners).
3. **Releases.** No setup: the workflow's `GITHUB_TOKEN` drafts the release
   (`contents: write`) and writes the attestations (`attestations: write`, `id-token: write`).

## The dry run (local)

`make release-dryrun PULUMI=<the pinned CLI>` (Docker; the model and spec as for `make build`)
builds every plugin target (`make dist`; GNU tar and `sha256sum`, as on Linux, for reproducible
archives), the sdist and wheel (`make sdk-dist`) and runs the
install proof (`make release-verify`, `test/release/verify.sh`) for `VERSION` (default `0.0.0`). It
checks each archive's name, checksum and binary format, that the wheel's `pulumi-plugin.json`
names the plugin, the version and the schema's `pluginDownloadURL`, and then, in a clean container
with only the Pulumi CLI on a Docker network with no route out, runs `pulumi plugin install
resource unifi <version> --server github://api.github.com/mcurcio/pulumi-unifi` against a stand-in
for GitHub's releases API (`test/release/fakegh`, answering as `api.github.com` with its own CA)
that serves `build/release/plugin/`, then runs the installed plugin (it serves its schema). That is
the lookup `pulumi up` performs from the SDK's `pulumi-plugin.json`. What it cannot prove before a
real release is that GitHub itself serves the published assets.
