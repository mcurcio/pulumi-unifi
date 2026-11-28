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
# The pinned UniFi OS Server installer (uos/pin.env): the private-API model
# source. It is fetched into a cache OUTSIDE the repo, never committed.
include uos/pin.env
UOS_CACHE    ?= $(if $(UNIFI_UOS_CACHE),$(UNIFI_UOS_CACHE),$(HOME)/.cache/pulumi-unifi/uos)
UOS_INSTALLER_FILE := $(UOS_CACHE)/$(UOS_SHA256)/installer
UOS_MODEL    := build/uos/model.json
UOS_SRC      := $(wildcard provider/pkg/uos/*.go provider/pkg/kind/*.go provider/cmd/pulumi-gen-unifi/*.go)
GEN_DIR      := provider/cmd/pulumi-resource-$(PACK)
SCHEMA_FILE  := $(GEN_DIR)/schema.json
# The private-API switch (docs/design/private-binding.md §4). PRIVATE=0 (the
# default, and CI): schema.merged.json is the schema.json golden byte for byte
# and surface.json serves no private kinds (only the official engine-served
# ones), so every existing gate sees no change.
# PRIVATE=1: generate_schema needs build/uos/model.json (the pinned installer)
# and merges the private kinds (unifi:network:*) into the merged schema, the
# plugin and the SDK. The merged schema and surface.json are gitignored.
PRIVATE      ?= 0
MERGED_SCHEMA := $(GEN_DIR)/schema.merged.json
PRIVATE_MODEL_DEP := $(if $(filter 1,$(PRIVATE)),$(UOS_MODEL),)
PRIVATE_MODEL_ARG := $(if $(filter 1,$(PRIVATE)),-model $(UOS_MODEL),)
BIN          := $(WORKING_DIR)/bin

LDFLAGS      := -ldflags "-X $(VERSION_PATH)=$(VERSION)"

.PHONY: uos-fetch uos-model private-check uos-parity test-e2e-private test-e2e-edge test-live ensure fetch gen generate_schema python_sdk generate schema schema-check schema-delta schema-compare lint-schema build install test test-mock test-sdk e2e-bootstrap test-e2e docs-gen docs docs-serve clean

DOCSVENV     := $(WORKING_DIR)/.docsvenv

MOCK_COMPOSE := test/mock/docker-compose.yml
# The Tier-2 live-e2e pipeline — image, compose file, headless setup + key mint,
# ports, readiness gate, teardown — is owned end-to-end by its single executable
# entrypoint, test/e2e/run.sh (called by the test-e2e target below).

# Resolve and tidy Go module dependencies.
ensure::
	cd provider && go mod tidy

# Fetch the pinned OpenAPI spec (build artifact — never committed). The file rule
# fetches only when the spec is absent; `make fetch` forces a re-verified refetch.
$(SPEC):
	./openapi/fetch.sh

fetch::
	./openapi/fetch.sh

# Build the code generator binary.
gen::
	cd provider && go build $(LDFLAGS) -o $(BIN)/$(CODEGEN) ./cmd/pulumi-gen-$(PACK)

# Run the code generator: spec -> schema.json + metadata.json + openapi_generated.yml,
# then the private merge -> schema.merged.json + surface.json (with PRIVATE=0,
# a byte copy of the golden and only the official engine-served kinds).
generate_schema:: gen $(SPEC) $(PRIVATE_MODEL_DEP)
	$(BIN)/$(CODEGEN) -spec=$(SPEC) -out=$(GEN_DIR) -version=$(VERSION) schema
	$(BIN)/$(CODEGEN) private $(PRIVATE_MODEL_ARG) -golden $(SCHEMA_FILE) -out $(GEN_DIR)

# Generate the Python SDK from the freshly generated merged schema (the golden
# at PRIVATE=0). gen-sdk appends a language-named subdirectory, so --out=sdk
# yields sdk/python.
python_sdk:: generate_schema
	rm -rf sdk/python
	pulumi package gen-sdk --language python --out sdk $(MERGED_SCHEMA)

# Deterministic umbrella: fetch + regenerate every build artifact from the pinned spec.
generate:: python_sdk

# Deliberate REBASE of the owned contract goldens. Regenerates schema.json +
# metadata.json from the pinned spec (via generate_schema, the entrypoint writer)
# and rebases the tokens.txt projection. This is the ONLY sanctioned way to move
# the public surface; review the resulting git diff before committing. (Does NOT
# touch reference.md — that artifact is not part of the contract.)
schema:: generate_schema
	cd provider && UPDATE_GOLDEN=1 go test -count=1 -run TestTokenSetMatchesGolden ./pkg/gen/
	@echo "schema goldens rebased — review the git diff before committing"

# HARD read-only contract gate: byte-goldens (schema + metadata) + token set +
# convention linter + docs-truth bijection (docs/api-standards.yaml <-> golden).
# Regenerates the surface IN-PROCESS and asserts it equals the committed goldens;
# never mutates committed files. Runs over ./pkg/gen/ ONLY (it embeds just
# mappings.yaml, so it compiles without the cmd package's gitignored embeds).
# Fails on any drift.
schema-check:: $(SPEC)
	cd provider && go test -count=1 -run 'TestSchemaMatchesGolden|TestMetadataMatchesGolden|TestTokenSetMatchesGolden|TestContractLint|TestStandardsInventoryMatchesGolden' ./pkg/gen/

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

# Build the provider plugin binary. Depends on generate_schema so the //go:embed
# inputs (schema.json/metadata.json/openapi_generated.yml) exist at compile time.
build:: generate_schema
	cd provider && go build $(LDFLAGS) -o $(BIN)/$(PROVIDER) ./cmd/pulumi-resource-$(PACK)

# Install the plugin into the local Pulumi plugin cache for end-to-end testing.
install:: build
	pulumi plugin install resource $(PACK) $(VERSION) --file $(BIN)/$(PROVIDER)

# Unit gate: no Docker. Fetches the pinned spec first (codegen determinism tests
# read it), then runs the Go tests, and the live harness's headless bootstrap
# client (test/live/uosboot, its own module) against a fake edge.
test:: $(SPEC)
	cd provider && go test -v -count=1 ./...
	cd test/live/uosboot && go test -count=1 ./...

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
	UNIFI_REQUIRE_PRIVATE_SDK=$(PRIVATE) $(WORKING_DIR)/.sdkvenv/bin/python -m pytest test/sdk/test_private_smoke.py -q

# Tier-2 ONE-TIME seed bake. Boots a blank heavy UniFi OS Server stack (the only
# image that authenticates the Integration API), pauses for the maintainer to
# complete the first-run wizard + mint an X-API-Key by hand, then graceful-stops
# and snapshots the whole uos_data volume (Mongo + Postgres-with-the-key-secret +
# configs) to test/e2e/unifi-seed.tgz (git-lfs) and the key/version to
# test/e2e/seed.env. Run ONCE (and again on a controller version bump). See
# test/e2e/README.md and test/e2e/mint/README.md.
e2e-bootstrap::
	./test/e2e/bootstrap.sh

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

# The private-API kinds through the AUTHENTICATED edge on the same freshly set
# up controller (docs/design/private-binding.md §S2.10): the PRIVATE=1 plugin +
# SDK, the test/e2e-private driver in edge mode, the key minted at boot (in the
# environment only). Needs the pinned installer (UOS_INSTALLER=<path>) and
# PULUMI=<the 3.230.0 CLI>. Leaves the PRIVATE=1 artifacts built, like
# test-e2e-private.
test-e2e-edge:: build
	E2E_DRIVERS=edge ./test/e2e/run.sh

# One boot of a fresh, headlessly set up controller for every live driver: the gRPC tests, the
# CLI driver (PRIVATE=0), then the edge driver (PRIVATE=1).
test-live:: build
	E2E_DRIVERS="grpc cli edge" ./test/e2e/run.sh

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
$(UOS_MODEL): uos/pin.env openapi/pin.env $(UOS_SRC) | $(UOS_INSTALLER_FILE)
	$(MAKE) gen
	$(BIN)/$(CODEGEN) uos-extract -installer $(UOS_INSTALLER_FILE) -pin uos/pin.env -spec-pin openapi/pin.env -out $@

uos-model:: $(UOS_MODEL)

# HARD private-model gate (needs the installer): the generated private surface
# (schema.merged.json + surface.json digests, tokens.txt, the private surface
# lint); model digest vs
# provider/pkg/private/testdata/digests.txt, canonical form, the pin ties
# (Network version == SPEC_VERSION; the installer's integration.json SHA-256
# == SPEC_SHA256), kinds.yaml resolving against the model, the slice kinds'
# facts, and determinism (extract twice -> identical bytes). A skipped test is
# a failure here (UNIFI_REQUIRE_UOS_MODEL=1). After a reviewed model change:
# UPDATE_GOLDEN=1 make private-check.
private-check:: $(UOS_MODEL)
	cd provider && UNIFI_REQUIRE_UOS_MODEL=1 UNIFI_UOS_MODEL=$(WORKING_DIR)/$(UOS_MODEL) \
		UNIFI_UOS_INSTALLER=$(UOS_INSTALLER_FILE) go test -count=1 -v -run 'TestPrivate' ./pkg/private/ ./pkg/private/gen/

# Differential oracle: the Go extractor vs the research prototype
# (tools/uos-extract) and vs the official spec shipped in the same image (the
# prototype's bar: 73/73 routes, 157/161 request fields, 154/157 required).
# Pass the prototype's outputs to compare against them too:
#   UOS_ORACLE_ROUTES=<routes.tsv> UOS_ORACLE_CRUD=<crud.json> make uos-parity
uos-parity:: $(UOS_INSTALLER_FILE)
	cd provider && UOS_INSTALLER=$(UOS_INSTALLER_FILE) go test -tags uosoracle -count=1 -v -run 'TestParity' ./pkg/uos/

# Private-API live e2e (OFFLINE / local — needs a privileged Docker and the
# pinned installer; NOT stock CI). test/e2e-private/run.sh builds the PRIVATE=1
# plugin + Python SDK, boots UniFi OS Server from the SAME pinned installer's
# image (no wizard, no key), and drives the Pulumi CLI through create, read,
# no-op, update, drift, import and destroy for the 4 private kinds. Set
# PULUMI=<cli> for the pinned CLI and UOS_INSTALLER=<path> to reuse a local
# installer. See test/e2e-private/README.md.
test-e2e-private::
	./test/e2e-private/run.sh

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
