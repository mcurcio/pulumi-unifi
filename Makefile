PROJECT_NAME := pulumi-unifi
PACK         := unifi
PROVIDER     := pulumi-resource-$(PACK)
CODEGEN      := pulumi-gen-$(PACK)

# Static version (no pulumictl dependency). Override on the CLI: make VERSION=1.2.3
VERSION      ?= 0.0.1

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
# verified against provider/pkg/private/testdata/digests.txt by the generator).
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

.PHONY: uos-fetch uos-model uos-prune model-check private-check uos-parity test-e2e-private test-e2e-edge test-live test-regression ensure fetch gen generate_schema python_sdk generate schema schema-check schema-delta schema-compare lint-schema build install test test-mock test-sdk test-e2e docs-gen docs docs-serve clean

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

# Run the one generate path: spec + model -> schema.json + metadata.json +
# openapi_generated.yml + surface.json (docs/design/public-surface.md §7).
generate_schema:: gen $(SPEC) $(UOS_MODEL)
	$(BIN)/$(CODEGEN) -spec=$(SPEC) -model=$(UOS_MODEL) -out=$(GEN_DIR) schema

# Generate the Python SDK from the one schema. gen-sdk appends a
# language-named subdirectory, so --out=sdk yields sdk/python.
python_sdk:: generate_schema
	rm -rf sdk/python
	pulumi package gen-sdk --language python --out sdk $(SCHEMA_FILE)

# Deterministic umbrella: fetch + regenerate every build artifact from the pinned spec.
generate:: python_sdk

# Deliberate REBASE of the committed contract goldens (docs/design/public-
# surface.md §7.2): the spec-stage golden and metadata.json (model-free), then
# tokens.txt and the schema.json/surface.json digests (from the one build with
# the model). This is the ONLY sanctioned way to move the public surface; review
# the resulting git diff before committing. (Does NOT touch reference.md.)
schema:: generate_schema
	cd provider && UPDATE_GOLDEN=1 go test -count=1 -run 'TestSpecStageMatchesGolden|TestMetadataMatchesGolden' ./pkg/gen/
	cd provider && UPDATE_GOLDEN=1 UNIFI_REQUIRE_UOS_MODEL=1 UNIFI_UOS_MODEL=$(abspath $(UOS_MODEL)) go test -count=1 -run TestUnifiedSurface ./pkg/unified/
	@echo "schema goldens rebased — review the git diff before committing"

# HARD read-only contract gate, model-free: byte-goldens (spec stage + metadata)
# + token set + convention linter + leak lint + docs-truth bijection
# (docs/api-standards.yaml <-> golden).
# Regenerates the surface IN-PROCESS and asserts it equals the committed goldens;
# never mutates committed files. Runs over ./pkg/gen/ ONLY (it embeds just
# mappings.yaml, so it compiles without the cmd package's gitignored embeds).
# Fails on any drift.
schema-check:: $(SPEC)
	cd provider && go test -count=1 -run 'TestSpecStageMatchesGolden|TestMetadataMatchesGolden|TestTokenSetMatchesGolden|TestContractLint|TestStandardsInventoryMatchesGolden|TestPublicSurfaceNoLeak' ./pkg/gen/

# HARD breaking-change delta gate (CI supplies the base golden via `git show`).
# Detects the token-invariant breaking classes (design §4.1 ★) between the
# base-branch golden ($(OLD_SCHEMA)) and the committed golden, and FAILS unless
# CHANGELOG.md's `## [Unreleased]` / `### Breaking` section acknowledges them
# (§4.3). Skips cleanly when CONTRACT_BASE_SCHEMA is unset (local dev) or the base
# lacks the file (first introduction). Runs over ./pkg/gen/ only — no cmd embeds.
schema-delta::
	cd provider && CONTRACT_BASE_SCHEMA=$(OLD_SCHEMA) go test -count=1 -run TestNoUnacknowledgedBreakingDelta ./pkg/gen/

# ADVISORY semantic classification (never fails the build). Categorizes the
# committed golden against a base schema via pulumi's schema-tools, emitting the
# additive/breaking summary that informs the version bump (design §3.3). OLD_SCHEMA
# is a git-extracted base copy (see the schema-contract CI job). Requires
# schema-tools on PATH (`go install github.com/pulumi/schema-tools@v0.8.1`).
schema-compare::
	schema-tools compare -p unifi --old-path $(OLD_SCHEMA) --new-path $(SCHEMA_FILE) --summary

# HARD convention-linter gate (subset of schema-check). Loads the COMMITTED
# schema.json golden and asserts the naming/shape/secret/immutable invariants
# (design §3.4). Kept as a named target for local use; reads only ./pkg/gen/.
lint-schema::
	cd provider && go test -count=1 -run 'TestContractLint' ./pkg/gen/

# Build the provider plugin binary. Depends on generate_schema so the four
# //go:embed inputs (schema.json, metadata.json, openapi_generated.yml,
# surface.json) exist at compile time.
build:: generate_schema
	cd provider && go build $(LDFLAGS) -o $(BIN)/$(PROVIDER) ./cmd/pulumi-resource-$(PACK)

# Install the plugin into the local Pulumi plugin cache for end-to-end testing.
install:: build
	pulumi plugin install resource $(PACK) $(VERSION) --file $(BIN)/$(PROVIDER)

# Unit gate: no Docker. Fetches the pinned spec first (codegen determinism tests
# read it), then runs the Go tests, the live harness's headless bootstrap
# client (test/live/uosboot, its own module) against a fake edge, the shared
# live harness (test/live/harness) and the regression suite's coverage
# manifest gate (test/regression: every schema token has an entry, every
# entry names a token).
test:: $(SPEC)
	cd provider && go test -v -count=1 ./...
	cd test/live/uosboot && go test -count=1 ./...
	cd test/live/harness && go test -count=1 ./...
	cd test/regression && go test -count=1 ./...

# Tier-1 read + write path integration tests against the Prism TLS mock (needs
# Docker). Regenerates certs, brings the mock up, runs the integration-tagged
# read- and write-dispatch tests, tears down regardless of outcome. The tests
# trust the mock's self-signed cert via allowInsecure=true (Caddy still serves
# real TLS); the CA-pinned secure path is a Tier-2 (test/e2e/) concern.
#
# Bring-up + run + teardown are one shell block with `trap … EXIT`, so the stack
# is torn down even when `up --wait` itself fails (F-M5.4) — previously the down
# was welded to the test command's exit and a bring-up failure left it up.
test-mock:: build
	./test/mock/gen-certs.sh
	set -e; \
	trap 'docker compose -f $(MOCK_COMPOSE) down' EXIT; \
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
# Needs the pinned installer (UOS_INSTALLER=<path>) and PULUMI=<the 3.230.0 CLI>.
test-e2e-edge:: build
	E2E_DRIVERS=edge ./test/e2e/run.sh

# One boot of a fresh, headlessly set up controller for every live driver: the
# gRPC tests, the CLI driver (incl. the migration proof from a pre-change
# stack), then the edge driver. All three use the one plugin and SDK.
# The migration proof builds the provider of E2E_MIGRATE_FROM (default: the
# last commit before the one public surface) and requires the step to run.
E2E_MIGRATE_FROM ?= 9993876
test-live:: build
	E2E_DRIVERS="grpc cli edge" E2E_MIGRATE_FROM=$(E2E_MIGRATE_FROM) E2E_REQUIRE_MIGRATION=1 ./test/e2e/run.sh

# The live regression suite (test/regression/README.md): one boot of a fresh,
# headlessly set up controller, then every suite registered for an entry of
# test/regression/coverage.yaml, then a coverage summary per token (passed /
# failed / blocked with the measured reason / pending), also written to
# build/regression/coverage.json. Needs UOS_INSTALLER=<path> and PULUMI=<the
# 3.230.0 CLI>. REGRESSION_SUITES=a,b runs only those suites;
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

# HARD model gate (needs the model): the one build's surface (tokens.txt, the
# schema.json and surface.json digests, the leak lint over the unified
# schema, aliases), the model digest, canonical form, the pin ties (Network
# version == SPEC_VERSION; the installer's integration.json SHA-256 ==
# SPEC_SHA256), kinds.yaml resolving against the model, the slice kinds'
# facts, and determinism (extract twice -> identical bytes; only when the
# installer is present, since a cached model has nothing to re-extract from).
# A skipped model test is a failure here (UNIFI_REQUIRE_UOS_MODEL=1). After a reviewed change:
# UPDATE_GOLDEN=1 make model-check. (`make test` runs the same model-backed
# tests when build/uos/model.json is present, and skips them otherwise.)
model-check:: $(UOS_MODEL)
	cd provider && UNIFI_REQUIRE_UOS_MODEL=1 UNIFI_UOS_MODEL=$(abspath $(UOS_MODEL)) \
		UNIFI_UOS_INSTALLER=$(wildcard $(UOS_INSTALLER_FILE)) go test -count=1 -v -run 'TestPrivate|TestUnified|TestPublicSurfaceNoLeak|TestAliasesNeverShadow|TestGenerateRequiresModel|TestOneBuildOutput' ./pkg/private/ ./pkg/private/gen/ ./pkg/unified/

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
