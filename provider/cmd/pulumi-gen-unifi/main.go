// Code generator for the UniFi Pulumi provider: the one generate path
// (docs/design/public-surface.md §7).
//
// It reads the pinned OpenAPI spec and the pinned UniFi OS Server model (both
// codegen inputs, both fetched at build and never committed) and writes the
// four files the plugin embeds: schema.json (the one schema), metadata.json,
// openapi_generated.yml and surface.json.
//
// Usage: pulumi-gen-unifi [-spec PATH] -model build/uos/model.json [-out DIR] schema
//
//	pulumi-gen-unifi uos-extract -installer F -pin uos/pin.env [-spec-pin openapi/pin.env] -out build/uos/model.json
//	pulumi-gen-unifi uos-image -installer F -pin uos/pin.env | docker load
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

	"github.com/pulumi/pulumi/sdk/v3/go/common/util/contract"

	providerSchemaGen "github.com/mcurcio/pulumi-unifi/provider/pkg/gen"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/kind"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/unified"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/uosmodel"
	providerVersion "github.com/mcurcio/pulumi-unifi/provider/pkg/version"
)

// Language is the SDK/codegen target requested on the command line.
type Language string

const (
	// Schema generates the Pulumi package schema + metadata + fixed OpenAPI doc.
	Schema Language = "schema"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "uos-image" {
		if err := uosImage(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "uos-image: %v\n", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "contract-import" {
		if err := contractImport(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "contract-import: %v\n", err)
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
	flag.Usage = func() {
		_, err := fmt.Fprint(flag.CommandLine.Output(), "Usage: pulumi-gen-unifi [flags] <language>\n")
		contract.IgnoreError(err)
		flag.PrintDefaults()
	}

	var version, specPath, modelPath, digestsPath, outDir string
	flag.StringVar(&version, "version", providerVersion.Version, "provider version (unused: the schema carries none)")
	flag.StringVar(&specPath, "spec", filepath.Join("openapi", providerSchemaGen.SpecFileName()), "path to the pinned OpenAPI spec (fetched at build by openapi/fetch.sh)")
	flag.StringVar(&modelPath, "model", "", "path to the pinned UniFi OS Server model (build/uos/model.json; make fetch)")
	flag.StringVar(&digestsPath, "digests", filepath.Join("provider", "pkg", "uosmodel", "testdata", "digests.txt"), "the committed digests; the model must match its model.json line")
	flag.StringVar(&outDir, "out", filepath.Join("provider", "cmd", "pulumi-resource-unifi"), "directory to write generated artifacts into")
	flag.Parse()
	_ = version

	args := flag.Args()
	if len(args) != 1 || Language(args[0]) != Schema {
		flag.Usage()
		os.Exit(2)
	}
	if err := generate(specPath, modelPath, digestsPath, outDir); err != nil {
		fmt.Fprintf(os.Stderr, "schema: %v\n", err)
		os.Exit(1)
	}
}

// generate runs the one generate path and writes its four artifacts.
func generate(specPath, modelPath, digestsPath, outDir string) error {
	if modelPath == "" {
		return unified.ErrNoModel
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
	o, err := uosmodel.Load()
	if err != nil {
		return err
	}
	a, err := unified.Generate(specBytes, m, o)
	if err != nil {
		return err
	}
	for name, b := range map[string][]byte{"schema.json": a.Schema, "metadata.json": a.Metadata,
		"openapi_generated.yml": a.OpenAPI, "surface.json": a.Surface} {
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
	fmt.Fprintf(os.Stderr, "schema: Network %s: %d resources, %d functions, %d types\n", m.Source.NetworkVersion,
		len(counts.Resources), len(counts.Functions), len(counts.Types))
	for _, n := range a.NotServed {
		fmt.Fprintln(os.Stderr, "schema: "+n)
	}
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
		_, err := fmt.Fprint(flag.CommandLine.Output(), "Usage: pulumi-gen-unifi [flags] schema\n")
		contract.IgnoreError(err)
		flag.PrintDefaults()
	}
}
