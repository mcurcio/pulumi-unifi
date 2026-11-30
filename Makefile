PROJECT_NAME := pulumi-unifi
PACK         := unifi
PROVIDER     := pulumi-resource-$(PACK)
CODEGEN      := pulumi-gen-$(PACK)

# The version, from git tags (tools/release/version.sh; docs/BUILD-PLAN.md
# Phase 5): X.Y.Z when HEAD carries the release tag vX.Y.Z, else the
# unreleased 0.0.0-dev. The plugin (linker -X) and, for a release, the Python
# SDK (gen-sdk --version) carry it. Override on the CLI: make VERSION=1.2.3
VERSION      ?= $(shell ./tools/release/version.sh)
# A dev build's SDK names no version (its plugin comes from PATH or `make
# install`, never a download); a release's names its own, so `pulumi up`
# downloads exactly that plugin from the release (pluginDownloadURL).
SDK_VERSION_FLAG := $(if $(filter %-dev,$(VERSION)),,--version $(VERSION))

PROVIDER_PKG := github.com/mcurcio/pulumi-unifi/provider
VERSION_PATH := $(PROVIDER_PKG)/pkg/version.Version

WORKING_DIR  := $(shell pwd)

# Single source of truth for the pinned spec version (openapi/pin.env, also
# sourced by openapi/fetch.sh). The spec filename derives from it, so a version
# bump touches only pin.env.
include openapi/pin.env
SPEC         := openapi/unifi-network-$(SPEC_VERSION).json
# The pinned UniFi OS Server installer (uos/pin.env): the source of the model,
# the second codegen input next to the spec (docs/design/public-surface.md
# §7.3). It is fetched into a cache OUTSIDE the repo, never committed; the
# model extracted from it is the gitignored build/uos/model.json (digest-
# verified against provider/pkg/uosmodel/testdata/digests.txt by the generator).
# UOS_MODEL=<path> uses an already extracted model instead.
include uos/pin.env
UOS_CACHE    ?= $(if $(UNIFI_UOS_CACHE),$(UNIFI_UOS_CACHE),$(HOME)/.cache/pulumi-unifi/uos)
UOS_INSTALLER_FILE := $(UOS_CACHE)/$(UOS_SHA256)/installer
UOS_MODEL    ?= build/uos/model.json
UOS_SRC      := $(wildcard provider/pkg/uos/*.go provider/pkg/kind/*.go provider/cmd/pulumi-gen-unifi/*.go)
GEN_DIR      := provider/cmd/pulumi-resource-$(PACK)
# The one schema (docs/design/public-surface.md I1): generated, embedded and
# served; gitignored, since it carries model-derived names.
SCHEMA_FILE  := $(GEN_DIR)/schema.json
BIN          := $(WORKING_DIR)/bin

LDFLAGS      := -ldflags "-X $(VERSION_PATH)=$(VERSION)"

.PHONY: release-check dist sdk-dist release-verify release-dryrun conform propose uos-fetch uos-model uos-prune model-check private-check uos-parity test-e2e-private test-e2e-edge test-live test-regression ensure fetch gen generate_schema python_sdk generate schema schema-check contract-delta schema-delta schema-compare lint-schema build install test test-mock test-sdk test-e2e docs-gen docs docs-serve clean

DOCSVENV     := $(WORKING_DIR)/.docsvenv

MOCK_COMPOSE := test/mock/docker-compose.yml
# The Tier-2 live-e2e pipeline — image, compose file, headless setup + key mint,
# ports, readiness gate, teardown — is owned end-to-end by its single executable
# entrypoint, test/e2e/run.sh (called by the test-e2e target below).

# Resolve and tidy Go module dependencies.
ensure::
	cd provider && go mod tidy

# Fetch the two pinned codegen inputs (build artifacts — never committed): the
# OpenAPI spec and the model (from the pinned installer, downloaded once into
# the cache unless UOS_INSTALLER=<path> or UOS_MODEL=<path> is given). The
# spec's file rule fetches only when it is absent; `make fetch` forces a
# re-verified refetch of the spec.
$(SPEC):
	./openapi/fetch.sh

fetch:: $(UOS_MODEL)
	./openapi/fetch.sh

# Build the code generator binary.
gen::
	cd provider && go build $(LDFLAGS) -o $(BIN)/$(CODEGEN) ./cmd/pulumi-gen-$(PACK)

# Run the one generate path (docs/design/contract-first.md §8 step 2): the
# contract (contract/ + bindings/) is the only author of schema.json and
# surface.json, the two files the plugin embeds; the pinned spec and model
# feed conformance, which runs first and stops the build on a binding that
# does not resolve, and the borrowed descriptions.
generate_schema:: gen $(SPEC) $(UOS_MODEL)
	$(BIN)/$(CODEGEN) -spec=$(SPEC) -model=$(UOS_MODEL) -out=$(GEN_DIR) schema

# HARD conformance gate (docs/design/contract-first.md §6): every binding
# resolves against the pinned spec and model (endpoint and verb, fields and
# their types, required coverage, enums, variants, the version pins). Writes
# nothing; `make generate` runs the same check.
conform:: gen $(SPEC) $(UOS_MODEL)
	$(BIN)/$(CODEGEN) -spec=$(SPEC) -model=$(UOS_MODEL) conform

# ADVISORY proposals report (§6): what the pinned inputs offer that the
# contract does not take (new endpoints, verbs, fields, enum values, variants,
# deprecations), as build/conform/proposals.md + proposals.json. Accept one
# by editing contract/ and bindings/; the report never edits them.
propose:: gen $(SPEC) $(UOS_MODEL)
	$(BIN)/$(CODEGEN) -spec=$(SPEC) -model=$(UOS_MODEL) -out=build/conform propose

# The pinned Pulumi CLI: equal to provider/go.mod's pulumi/pkg and pulumi/sdk
# and to CI's pulumi-version (TestPulumiPinsAgree). The SDK is generated by
# exactly this CLI (its codegen types the variant unions on both sides).
# PULUMI=<path> names it; `pulumi` on PATH otherwise.
PULUMI_VERSION := 3.278.0
PULUMI       ?= pulumi

# Generate the Python SDK from the one schema. gen-sdk appends a
# language-named subdirectory, so --out=sdk yields sdk/python.
python_sdk:: generate_schema
	@v=$$($(PULUMI) version 2>/dev/null); [ "$$v" = "v$(PULUMI_VERSION)" ] || \
	  { echo "python_sdk: the SDK is generated by the pinned Pulumi CLI $(PULUMI_VERSION); PULUMI=$(PULUMI) is '$$v'" >&2; exit 1; }
	rm -rf sdk/python
	$(PULUMI) package gen-sdk --language python --out sdk $(SDK_VERSION_FLAG) $(SCHEMA_FILE)

# Deterministic umbrella: fetch + regenerate every build artifact from the pinned spec.
generate:: python_sdk

# Deliberate REBASE of the schema.json/surface.json digests (from the one
# build with the model) after a reviewed contract change. The public API is
# moved by editing contract/ and bindings/ (make contract-delta classifies
# the edit); this only records the bytes it now emits. Review the git diff
# before committing. (Does NOT touch reference.md.)
schema:: generate_schema
	cd provider && UPDATE_GOLDEN=1 UNIFI_REQUIRE_UOS_MODEL=1 UNIFI_UOS_MODEL=$(abspath $(UOS_MODEL)) go test -count=1 -run TestUnifiedSurface ./pkg/unified/
	@echo "digests rebased — review the git diff before committing"

# HARD read-only contract gate, model-free (docs/design/contract-first.md
# §7.1): contract/ + bindings/ load, validate and pass their checks; the leak
# and naming lints (and their mutation tests) over the schema the contract
# emits; the convention linter and the docs-truth bijection (docs/api-standards.yaml <->
# the contract's schema); the property names and variant unions on it; the
# delta classifier's own tests. Never mutates committed files.
schema-check:: $(SPEC)
	cd provider && go test -count=1 -run 'TestContract|TestLeakLintCatchesMutations|TestStandardsInventoryMatchesGolden|TestPropertyNamesOnThePinnedSpec|TestCheckPropertyNames|TestVariantUnionsOnThePinnedSpec' ./pkg/contract/

# HARD contract delta gate (docs/design/contract-first.md §7.2): the
# contract at CONTRACT_BASE_REF (CI: the PR's base) against the working tree,
# every change classified additive / compatible / breaking (and the version
# bump they need, §7.3), AND the schema the base's own emitter emits against
# the schema this tree emits (contract.SchemaDelta, tools/contract/base.sh):
# a change to the emitter, or to a borrowed description's source, moves the
# schema with no contract edit. A breaking change fails unless a
# `### Breaking` bullet under `## [Unreleased]` in CHANGELOG.md names its
# token; a rename without an alias always fails. Skips without
# CONTRACT_BASE_REF (local dev) or when the base has no contract (first
# introduction). Model-free.
CONTRACT_BASE_REF ?=
CONTRACT_BASE_DIR := build/contract-base
contract-delta:: $(SPEC)
	@if [ -z "$(CONTRACT_BASE_REF)" ]; then \
	  echo "contract-delta: CONTRACT_BASE_REF unset (CI sets the PR's base): nothing to compare"; exit 0; fi; \
	./tools/contract/base.sh "$(CONTRACT_BASE_REF)" $(CONTRACT_BASE_DIR) || exit 1; \
	schema=$$([ -f $(CONTRACT_BASE_DIR)/schema.json ] && echo $(abspath $(CONTRACT_BASE_DIR))/schema.json); \
	cd provider && CONTRACT_BASE=$(abspath $(CONTRACT_BASE_DIR)) CONTRACT_BASE_SCHEMA=$$schema \
	  go test -count=1 -v -run 'TestContractDelta$$' ./pkg/contract/

# The former name of contract-delta (one release). OLD_SCHEMA is ignored:
# the contract, not a schema, is compared.
schema-delta:: contract-delta

# ADVISORY semantic classification (never fails the build). Categorizes the
# committed golden against a base schema via pulumi's schema-tools, emitting the
# additive/breaking summary that informs the version bump (design §3.3). OLD_SCHEMA
# is a git-extracted base copy (see the schema-contract CI job). Requires
# schema-tools on PATH (`go install github.com/pulumi/schema-tools@v0.8.1`).
schema-compare::
	schema-tools compare -p unifi --old-path $(OLD_SCHEMA) --new-path $(SCHEMA_FILE) --summary

# HARD convention-linter gate (subset of schema-check): the schema the
# contract emits against the naming/shape/secret/immutable invariants
# (design §3.4). Kept as a named target for local use.
lint-schema:: $(SPEC)
	cd provider && go test -count=1 -run 'TestContractLint' ./pkg/contract/

# Build the provider plugin binary. Depends on generate_schema so the two
# //go:embed inputs (schema.json, surface.json) exist at compile time.
build:: generate_schema
	cd provider && go build $(LDFLAGS) -o $(BIN)/$(PROVIDER) ./cmd/pulumi-resource-$(PACK)

# --- Release (docs/BUILD-PLAN.md Phase 5; .github/workflows/release.yml) ---
# Nothing here publishes: the workflow drafts the GitHub release and, once the
# owner has set up the protected `pypi` environment, uploads the SDK.
RELEASE_DIR  := build/release
# The plugin targets: every pair has a release asset named the way Pulumi's
# github:// plugin source looks it up (pulumi-resource-<name>-v<version>-
# <os>-<arch>.tar.gz, the plugin binary at the archive's root).
RELEASE_TARGETS := linux-amd64 linux-arm64 darwin-amd64 darwin-arm64 windows-amd64 windows-arm64
# Reproducible archives: fixed order, owner and mtime (the commit's time).
SOURCE_DATE_EPOCH ?= $(shell git log -1 --format=%ct 2>/dev/null || echo 0)
REL_LDFLAGS  := -ldflags "-s -w -X $(VERSION_PATH)=$(VERSION)"
RELEASE_TAG_RE := ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$$

# Gate a release tag (RELEASE_TAG=vX.Y.Z): its step from the previous release
# tag reachable from HEAD must be at least what the contract changes since
# then need (contract-first.md §7.3: breaking → major, additive → minor,
# else patch; before 1.0.0 one step smaller, the minor number being the
# compatibility boundary), and CHANGELOG.md must have its `## [X.Y.Z]`
# section (the release notes). Model-free.
RELEASE_TAG  ?=
RELEASE_BASE_DIR := build/release-base
release-check:: $(SPEC)
	@[ -n "$(RELEASE_TAG)" ] || { echo "release-check: RELEASE_TAG=vX.Y.Z is required" >&2; exit 2; }
	@./tools/release/version.sh $(RELEASE_TAG) >/dev/null
	@tags=$$(git tag --merged HEAD | grep -E '$(RELEASE_TAG_RE)' | grep -vx '$(RELEASE_TAG)' || true); \
	prev=$$(printf '%s\n' $$tags '$(RELEASE_TAG)' | sort -V | grep -B1 -x '$(RELEASE_TAG)' | grep -vx '$(RELEASE_TAG)' || true); \
	./tools/contract/base.sh "$${prev:-none}" $(RELEASE_BASE_DIR) || exit 1; \
	schema=$$([ -f $(RELEASE_BASE_DIR)/schema.json ] && echo $(abspath $(RELEASE_BASE_DIR))/schema.json); \
	echo "release-check: $(RELEASE_TAG) after $${prev:-(no previous release)}"; \
	cd provider && RELEASE_TAG=$(RELEASE_TAG) RELEASE_PREV=$$prev RELEASE_TAGS="$$tags" \
	  RELEASE_BASE=$(abspath $(RELEASE_BASE_DIR)) RELEASE_BASE_SCHEMA=$$schema RELEASE_SPEC=$(abspath $(SPEC)) \
	  go test -count=1 -v -run 'TestReleaseTag$$' ./pkg/release/

# Build the plugin for every target and archive each as its release asset,
# plus a SHA-256 checksums file: build/release/plugin/.
dist:: generate_schema
	@case "$(VERSION)" in *-dev) echo "dist: VERSION is $(VERSION) (untagged); a dry run passes VERSION=X.Y.Z" >&2; exit 2;; esac
	rm -rf $(RELEASE_DIR)/plugin $(RELEASE_DIR)/stage
	mkdir -p $(RELEASE_DIR)/plugin
	set -e; for t in $(RELEASE_TARGETS); do \
	  os=$${t%-*}; arch=$${t#*-}; ext=; [ "$$os" = windows ] && ext=.exe; \
	  dir=$(abspath $(RELEASE_DIR))/stage/$$t; mkdir -p $$dir; \
	  (cd provider && CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath $(REL_LDFLAGS) \
	    -o $$dir/$(PROVIDER)$$ext ./cmd/pulumi-resource-$(PACK)); \
	  cp README.md CHANGELOG.md $$dir/; \
	  tar --sort=name --mtime=@$(SOURCE_DATE_EPOCH) --owner=0 --group=0 --numeric-owner \
	    -C $$dir -cf - . | gzip -9n > $(RELEASE_DIR)/plugin/$(PROVIDER)-v$(VERSION)-$$t.tar.gz; \
	done
	cd $(RELEASE_DIR)/plugin && sha256sum $(PROVIDER)-v$(VERSION)-*.tar.gz > $(PROVIDER)-v$(VERSION)-checksums.txt
	rm -rf $(RELEASE_DIR)/stage
	@cat $(RELEASE_DIR)/plugin/$(PROVIDER)-v$(VERSION)-checksums.txt

# Build the Python SDK's sdist and wheel for VERSION: build/release/python/.
# The package README (the contract's language.python.readme, which gen-sdk
# writes into the package) is its pyproject readme, PyPI's description.
sdk-dist:: python_sdk
	@case "$(VERSION)" in *-dev) echo "sdk-dist: VERSION is $(VERSION) (untagged); a dry run passes VERSION=X.Y.Z" >&2; exit 2;; esac
	python3 -m venv $(WORKING_DIR)/.relvenv
	$(WORKING_DIR)/.relvenv/bin/pip install -q --upgrade pip build
	rm -rf $(RELEASE_DIR)/python
	cp sdk/python/pulumi_unifi/README.md sdk/python/README.md
	$(WORKING_DIR)/.relvenv/bin/python -m build --sdist --wheel --outdir $(RELEASE_DIR)/python sdk/python
	@ls -l $(RELEASE_DIR)/python

# Prove the assets install the way a user's `pulumi up` would (Docker): a
# clean container with only the Pulumi CLI (PULUMI=<path>, its directory
# mounted), on an internal network with no route out, installs the plugin
# through the SDK's pluginDownloadURL (github://api.github.com/...) from a
# stand-in GitHub API serving build/release/plugin/ (test/release/).
release-verify::
	./test/release/verify.sh "$(VERSION)" "$(PULUMI)" "$(abspath $(RELEASE_DIR))"

# The whole release, dry: every plugin target, the SDK sdist + wheel and the
# install proof, for VERSION (an untagged tree uses 0.0.0: nothing is tagged
# or sent anywhere).
release-dryrun::
	$(MAKE) dist sdk-dist release-verify VERSION=$(if $(filter %-dev,$(VERSION)),0.0.0,$(VERSION))

# Install the plugin into the local Pulumi plugin cache for end-to-end testing.
install:: build
	pulumi plugin install resource $(PACK) $(VERSION) --file $(BIN)/$(PROVIDER)

# Unit gate: no Docker. Fetches the pinned spec first (codegen determinism tests
# read it), then runs the Go tests, the live harness's headless bootstrap
# client (test/live/uosboot, its own module) against a fake edge, the shared
# live harness (test/live/harness) and the regression suite's coverage
# manifest gate (test/regression: every schema token has an entry, every
# entry names a token), and vets the release dry run's GitHub stand-in.
test:: $(SPEC)
	cd provider && go test -v -count=1 ./...
	cd test/live/uosboot && go test -count=1 ./...
	cd test/live/harness && go test -count=1 ./...
	cd test/regression && go test -count=1 ./...
	cd test/release/fakegh && go vet ./...

# Tier-1 read + write path integration tests against the Prism TLS mock (needs
# Docker). Writes the mock's doc (the pinned spec with the controller's server
# path, build/mock/openapi.yml), regenerates certs, brings the mock up, runs the integration-tagged
# read- and write-dispatch tests, tears down regardless of outcome. The tests
# trust the mock's self-signed cert via allowInsecure=true (Caddy still serves
# real TLS); the CA-pinned secure path is a Tier-2 (test/e2e/) concern.
#
# Bring-up + run + teardown are one shell block with `trap … EXIT`, so the stack
# is torn down even when `up --wait` itself fails (F-M5.4) — previously the down
# was welded to the test command's exit and a bring-up failure left it up.
# `down -v` also drops the anonymous volumes the caddy image declares.
MOCK_SPEC    := build/mock/openapi.yml
test-mock:: build
	$(BIN)/$(CODEGEN) -spec=$(SPEC) -out=$(dir $(MOCK_SPEC)) mock-spec
	./test/mock/gen-certs.sh
	set -e; \
	trap 'docker compose -f $(MOCK_COMPOSE) down -v' EXIT; \
	docker compose -f $(MOCK_COMPOSE) up -d --wait; \
	echo "waiting for the mock to serve through TLS (Prism boot lags container state)..."; \
	ready=; \
	for i in $$(seq 1 60); do \
		code=$$(curl -sk -o /dev/null -w '%{http_code}' --max-time 2 https://127.0.0.1:8443/proxy/network/integration/v1/sites/default/wifi/broadcasts || true); \
		case "$$code" in 000|502|503|504) sleep 0.5 ;; *) echo "mock ready (HTTP $$code, attempt $$i)"; ready=1; break ;; esac; \
	done; \
	[ -n "$$ready" ] || { echo "ERROR: mock not ready on https://127.0.0.1:8443 (last HTTP $$code)"; exit 1; }; \
	UNIFI_MOCK_ADDR=127.0.0.1:8443 \
		go -C provider test -tags integration -count=1 -run 'TestReadPathAgainstMock|TestWritePathAgainstMock|TestACLRuleWritesAgainstMock|TestOrderingAgainstMock' ./pkg/provider/ ./pkg/dispatch/

# Python SDK smoke test: regenerate the SDK, install it (+ pulumi + pytest) into
# a throwaway venv, and assert pulumi_unifi imports with its stable class set
# (incl. a discriminated variant). The test source lives in test/sdk/ (outside
# the gitignored sdk/ tree that python_sdk regenerates).
test-sdk:: python_sdk
	python3 -m venv $(WORKING_DIR)/.sdkvenv
	$(WORKING_DIR)/.sdkvenv/bin/pip install -q --upgrade pip
	$(WORKING_DIR)/.sdkvenv/bin/pip install -q pytest pulumi ./sdk/python
	$(WORKING_DIR)/.sdkvenv/bin/python -m pytest test/sdk/test_smoke.py -q
	$(WORKING_DIR)/.sdkvenv/bin/python -m pytest test/sdk/test_docs_examples.py -q

# Tier-2 REPEATABLE live e2e (OFFLINE / local — needs systemd+caps, NOT stock CI).
# The whole pipeline lives in ONE executable entrypoint, test/e2e/run.sh (boot a
# fresh UniFi OS Server from the pinned installer's image → headless first-run
# setup + key mint → wait for authenticated JSON → run the e2e tests → always
# tear down). This target just ensures the provider is built, then runs it;
# `test/e2e/run.sh` can also be invoked directly (it self-builds if needed). Needs
# Docker and the pinned installer (UOS_INSTALLER=<path>, else downloaded once);
# see test/e2e/README.md.
test-e2e:: build
	./test/e2e/run.sh

# The engine-served kinds (the model kinds and the ACL rule order) through the
# authenticated edge on a freshly, headlessly set up controller
# (docs/design/private-binding.md §S2.10): the one plugin + SDK, the
# test/e2e-private driver, the key minted at boot (in the environment only).
# Needs the pinned installer (UOS_INSTALLER=<path>) and PULUMI=<the pinned CLI>.
test-e2e-edge:: build
	E2E_DRIVERS=edge ./test/e2e/run.sh

# One boot of a fresh, headlessly set up controller for every live driver: the
# gRPC tests, the CLI driver (incl. the migration proof from a pre-change
# stack), then the edge driver. All three use the one plugin and SDK.
# The migration proof builds the provider of E2E_MIGRATE_FROM (default: the
# last commit before the one public surface) and requires the step to run.
# That ref's SDK is generated by E2E_OLD_PULUMI (a CLI of its time, which
# accepts its digit-only property names; default PULUMI).
E2E_MIGRATE_FROM ?= 9993876
test-live:: build
	E2E_DRIVERS="grpc cli edge" E2E_MIGRATE_FROM=$(E2E_MIGRATE_FROM) E2E_REQUIRE_MIGRATION=1 E2E_OLD_PULUMI=$(E2E_OLD_PULUMI) ./test/e2e/run.sh

# The live regression suite (test/regression/README.md): one boot of a fresh,
# headlessly set up controller, then every suite registered for an entry of
# test/regression/coverage.yaml, then a coverage summary per token (passed /
# failed / blocked with the measured reason / pending), also written to
# build/regression/coverage.json. Needs UOS_INSTALLER=<path> and PULUMI=<the
# pinned CLI>. REGRESSION_SUITES=a,b runs only those suites;
# REGRESSION_STRICT=1 fails while any entry is pending.
test-regression:: build
	E2E_DRIVERS=regression ./test/e2e/run.sh

# --- Private API: the model extractor (docs/design/private-binding.md) -------
# None of these run in stock CI (an 875 MB download). They never write
# Ubiquiti files into the repo: the installer lives in $(UOS_CACHE), the model
# in the gitignored build/uos/.

# Get the pinned installer into the cache (verifies size + pinned SHA-256).
# UOS_INSTALLER=<path> reuses a local copy instead of downloading.
uos-fetch::
	./uos/fetch.sh

$(UOS_INSTALLER_FILE):
	./uos/fetch.sh

# Extract the canonical Kind model from the installer (streamed in memory,
# nothing executed). Rebuilt only when the pins or the extractor change.
# (A UOS_MODEL=<path> given on the command line is used as it is; the
# generator still verifies its digest.)
ifeq ($(origin UOS_MODEL),file)
$(UOS_MODEL): uos/pin.env openapi/pin.env $(UOS_SRC) | $(UOS_INSTALLER_FILE)
	$(MAKE) gen
	$(BIN)/$(CODEGEN) uos-extract -installer $(UOS_INSTALLER_FILE) -pin uos/pin.env -spec-pin openapi/pin.env -out $@
endif

uos-model:: $(UOS_MODEL)

# HARD model gate (needs the model): the one build's surface (the
# schema.json and surface.json digests, the leak lint over the unified
# schema, aliases, a getter for every resource), the model digest, canonical
# form, the pin ties (Network version == SPEC_VERSION; the installer's
# integration.json SHA-256 == SPEC_SHA256), kinds.yaml resolving against the
# model, the slice kinds' facts, and determinism (extract twice -> identical bytes; only when the
# installer is present, since a cached model has nothing to re-extract from);
# conformance of every binding against the pinned spec and model, and that a
# binding that does not resolve stops the build.
# A skipped model test is a failure here (UNIFI_REQUIRE_UOS_MODEL=1). After a reviewed change:
# UPDATE_GOLDEN=1 make model-check. (`make test` runs the same model-backed
# tests when build/uos/model.json is present, and skips them otherwise.)
model-check:: $(UOS_MODEL)
	cd provider && UNIFI_REQUIRE_UOS_MODEL=1 UNIFI_UOS_MODEL=$(abspath $(UOS_MODEL)) \
		UNIFI_UOS_INSTALLER=$(wildcard $(UOS_INSTALLER_FILE)) go test -count=1 -v -run 'TestPrivate|TestUnified|TestPublicSurfaceNoLeak|TestAliasesNeverShadow|TestGenerateRequiresModel|TestConformsToThePinnedInputs|TestGenerateStopsOnConformance|TestOneBuildOutput|TestEveryResourceHasGetter' ./pkg/uosmodel/ ./pkg/uosmodel/gen/ ./pkg/unified/
	cd provider && UNIFI_REQUIRE_UOS_MODEL=1 UNIFI_UOS_MODEL=$(abspath $(UOS_MODEL)) go test -count=1 -v -run 'TestContract' ./pkg/contract/

# The former name of model-check (one release).
private-check:: model-check

# Free the installer cache once the model exists (uos/prune.sh says what it
# removes and keeps). The next download is a reload of the controller image or
# a pin bump.
uos-prune::
	./uos/prune.sh $(UOS_MODEL)

# Differential oracle: the Go extractor vs the research prototype
# (tools/uos-extract) and vs the official spec shipped in the same image (the
# prototype's bar: 73/73 routes, 157/161 request fields, 154/157 required).
# Pass the prototype's outputs to compare against them too:
#   UOS_ORACLE_ROUTES=<routes.tsv> UOS_ORACLE_CRUD=<crud.json> make uos-parity
uos-parity:: $(UOS_INSTALLER_FILE)
	cd provider && UOS_INSTALLER=$(UOS_INSTALLER_FILE) go test -tags uosoracle -count=1 -v -run 'TestParity' ./pkg/uos/

# The former name of test-e2e-edge (one release): the keyless pre-wizard mode
# is gone (docs/design/public-surface.md §4); every live tier boots a fresh,
# headlessly set up controller and goes through the authenticated edge.
test-e2e-private:: test-e2e-edge

# --- Documentation (MkDocs Material + mike) ---------------------------------
# The docs are fully isolated from the Go build and the SDK venv: an auto-
# generated, disposable API reference (docs/gen_reference.py, stdlib-only, no
# pulumi imports) plus hand-written narrative pages, rendered by MkDocs Material.
# All docs tooling lives in its own throwaway venv (.docsvenv), mirroring the
# .sdkvenv pattern, so it never touches the provider build.

# Regenerate the disposable API reference page from the freshly built schema.
docs-gen:: build
	python3 docs/gen_reference.py --schema $(SCHEMA_FILE) --out docs/site/reference.md

# Build the static site into site/ (gitignored) with --strict (warnings fail).
# Provisions the isolated docs venv on demand.
docs:: docs-gen
	python3 -m venv $(DOCSVENV)
	$(DOCSVENV)/bin/pip install -q --upgrade pip
	$(DOCSVENV)/bin/pip install -q mkdocs-material mike
	$(DOCSVENV)/bin/mkdocs build --strict

# Local preview (regenerates the reference first). Ctrl-C to stop.
docs-serve:: docs-gen
	python3 -m venv $(DOCSVENV)
	$(DOCSVENV)/bin/pip install -q --upgrade pip
	$(DOCSVENV)/bin/pip install -q mkdocs-material mike
	$(DOCSVENV)/bin/mkdocs serve

clean::
	rm -rf $(BIN) $(WORKING_DIR)/.sdkvenv $(DOCSVENV) $(WORKING_DIR)/site docs/site/reference.md
