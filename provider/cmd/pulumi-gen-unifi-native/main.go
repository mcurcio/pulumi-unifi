// Code generator for the UniFi Pulumi provider: the one generate path
// (docs/design/contract-first.md §8 step 2).
//
// The contract (contract/ + bindings/, committed) is the only author of the
// two files the plugin embeds: schema.json (the one schema) and surface.json
// (the engine's kinds and functions). The pinned OpenAPI spec and the pinned
// UniFi OS Server model (both fetched at build, never committed) feed
// conformance, which every command runs first: a binding that does not
// resolve stops the build.
//
// Usage: pulumi-gen-unifi-native [-contract ROOT] [-spec PATH] [-candidate] -model build/uos/model.json [-out DIR] schema|conform|propose
//
//	pulumi-gen-unifi-native [-spec PATH] -out build/mock mock-spec
//
// -candidate reads a spec other than the pin (the scheduled spec-bump
// report, docs/design/contract-first.md §6.1): conform and propose only, and
// the version it differs by is a failure of the report. mock-spec writes the
// pinned spec as the Prism mock serves it (make test-mock).
//
//	pulumi-gen-unifi-native uos-extract -installer F -pin uos/pin.env [-spec-pin openapi/pin.env] -out build/uos/model.json
//	pulumi-gen-unifi-native uos-image -installer F -pin uos/pin.env | docker load
//
// uos-extract reads the pinned UniFi OS Server installer (never executing it)
// into the Kind model (docs/design/private-binding.md §3). uos-image streams
// the installer's controller image to stdout for the live tiers, so no second
// copy of it is kept on disk.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	pcontract "github.com/pulumi/pulumi/sdk/v3/go/common/util/contract"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/contract"
	providerSchemaGen "github.com/mcurcio/pulumi-unifi/provider/pkg/gen"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/kind"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/unified"
	providerVersion "github.com/mcurcio/pulumi-unifi/provider/pkg/version"
)

// The generator's commands.
const (
	// Schema writes the two files the plugin embeds, after conformance.
	Schema = "schema"
	// Conform checks every binding against the pinned inputs (a failure
	// exits non-zero) and writes nothing.
	Conform = "conform"
	// Propose writes the proposals report and its JSON twin (-out DIR).
	Propose = "propose"
	// MockSpec writes the Prism mock's OpenAPI doc (-out DIR).
	MockSpec = "mock-spec"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "uos-image" {
		if err := uosImage(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "uos-image: %v\n", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "uos-extract" {
		if err := uosExtract(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "uos-extract: %v\n", err)
			os.Exit(1)
		}
		return
	}

	var version, specPath, modelPath, digestsPath, root, outDir string
	var candidate bool
	flag.StringVar(&version, "version", providerVersion.Version, "provider version (unused: the schema carries none)")
	flag.StringVar(&specPath, "spec", filepath.Join("openapi", providerSchemaGen.SpecFileName()), "path to the pinned OpenAPI spec (fetched at build by openapi/fetch.sh)")
	flag.StringVar(&modelPath, "model", "", "path to the pinned UniFi OS Server model (build/uos/model.json; make fetch)")
	flag.StringVar(&digestsPath, "digests", filepath.Join("provider", "pkg", "uosmodel", "testdata", "digests.txt"), "the committed digests; the model must match its model.json line")
	flag.StringVar(&root, "contract", ".", "the repository root holding contract/ and bindings/")
	flag.StringVar(&outDir, "out", filepath.Join("provider", "cmd", "pulumi-resource-unifi-native"), "directory to write into (schema: the plugin's embeds; propose: the report; mock-spec: the mock's doc)")
	flag.BoolVar(&candidate, "candidate", false, "conform/propose against a spec other than the pin (the spec-bump report)")
	flag.Parse()
	_ = version

	args := flag.Args()
	if len(args) != 1 || (args[0] != Schema && args[0] != Conform && args[0] != Propose && args[0] != MockSpec) ||
		(candidate && args[0] != Conform && args[0] != Propose) {
		flag.Usage()
		os.Exit(2)
	}
	if args[0] == MockSpec {
		if err := mockSpec(specPath, outDir); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", args[0], err)
			os.Exit(1)
		}
		return
	}
	if err := run(args[0], root, specPath, modelPath, digestsPath, outDir, candidate); err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", args[0], err)
		os.Exit(1)
	}
}

// mockSpec writes the Prism mock's doc (openapi.yml) from the pinned spec.
func mockSpec(specPath, outDir string) error {
	b, err := os.ReadFile(specPath)
	if err != nil {
		return fmt.Errorf("reading the OpenAPI spec %s: %w", specPath, err)
	}
	doc, err := providerSchemaGen.MockSpec(b)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	return writeAtomic(filepath.Join(outDir, "openapi.yml"), doc)
}

// run loads the contract and the pinned inputs, then runs one command.
func run(cmd, root, specPath, modelPath, digestsPath, outDir string, candidate bool) error {
	if modelPath == "" {
		return unified.ErrNoModel
	}
	p, err := contract.Load(root)
	if err != nil {
		return err
	}
	specBytes, err := os.ReadFile(specPath)
	if err != nil {
		return fmt.Errorf("reading the OpenAPI spec %s: %w", specPath, err)
	}
	mb, err := os.ReadFile(modelPath)
	if err != nil {
		return fmt.Errorf("%w: %v", unified.ErrNoModel, err)
	}
	if err := checkDigest(mb, digestsPath); err != nil {
		return err
	}
	m, err := kind.Parse(mb)
	if err != nil {
		return err
	}
	conformTo := unified.Conform
	if candidate {
		conformTo = unified.ConformCandidate
	}
	switch cmd {
	case Conform:
		r, err := conformTo(p, specBytes, m)
		if err != nil {
			return err
		}
		if err := r.Err(); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "conform: every binding resolves against Network %s (%d proposals: make propose)\n", m.Source.NetworkVersion, len(r.Proposals))
		return nil
	case Propose:
		r, err := conformTo(p, specBytes, m)
		if err != nil {
			return err
		}
		j, err := r.JSON()
		if err != nil {
			return err
		}
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			return err
		}
		for name, b := range map[string][]byte{"proposals.md": r.Markdown(), "proposals.json": j} {
			if err := writeAtomic(filepath.Join(outDir, name), b); err != nil {
				return err
			}
		}
		fmt.Fprintf(os.Stderr, "propose: %d proposals, %d failures -> %s\n", len(r.Proposals), len(r.Failures), filepath.Join(outDir, "proposals.md"))
		return r.Err()
	}
	a, err := unified.Generate(p, specBytes, m)
	if err != nil {
		return err
	}
	for name, b := range map[string][]byte{"schema.json": a.Schema, "surface.json": a.Surface} {
		if err := writeAtomic(filepath.Join(outDir, name), b); err != nil {
			return err
		}
	}
	var counts struct {
		Resources, Functions, Types map[string]json.RawMessage
	}
	if err := json.Unmarshal(a.Schema, &counts); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "schema: from contract/ (Network %s): %d resources, %d functions, %d types; conformance passed (%d proposals)\n",
		m.Source.NetworkVersion, len(counts.Resources), len(counts.Functions), len(counts.Types), len(a.Conformance.Proposals))
	return nil
}

// checkDigest verifies the model against the committed digest (I5: the pinned
// spec and the pinned model, both digest-verified, give the same bytes).
func checkDigest(model []byte, digestsPath string) error {
	b, err := os.ReadFile(digestsPath)
	if err != nil {
		return fmt.Errorf("reading %s: %w", digestsPath, err)
	}
	want := ""
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) == 2 && f[0] == "model.json" {
			want = f[1]
		}
	}
	sum := sha256.Sum256(model)
	if got := hex.EncodeToString(sum[:]); got != want {
		return fmt.Errorf("the model's sha256 is %s, %s pins %s (a different installer or extractor? make fetch, or review and UPDATE_GOLDEN=1 make model-check)", got, digestsPath, want)
	}
	return nil
}

func init() {
	flag.Usage = func() {
		_, err := fmt.Fprint(flag.CommandLine.Output(), "Usage: pulumi-gen-unifi-native [flags] schema|conform|propose|mock-spec\n")
		pcontract.IgnoreError(err)
		flag.PrintDefaults()
	}
}
