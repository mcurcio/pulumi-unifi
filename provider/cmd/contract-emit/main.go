// contract-emit writes the schema a contract emits (contract.Emit, with the
// borrowed descriptions when -spec is given), model-free. make contract-delta
// runs it twice: on the working tree, and copied into an archive of the base
// ref, so the base's own emitter emits the base's schema and a change to the
// emitter itself is compared too (docs/design/contract-first.md §7.2). It
// therefore uses only contract.Load, ResolveDocs and Emit.
//
// Usage: contract-emit -root DIR [-spec PATH] -out FILE
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/contract"
)

func main() {
	root := flag.String("root", "..", "the directory holding contract/ and bindings/")
	spec := flag.String("spec", "", "the pinned spec, for the borrowed descriptions (none when empty)")
	out := flag.String("out", "", "the schema file to write")
	flag.Parse()
	if err := run(*root, *spec, *out); err != nil {
		fmt.Fprintln(os.Stderr, "contract-emit:", err)
		os.Exit(1)
	}
}

func run(root, spec, out string) error {
	if out == "" {
		return fmt.Errorf("-out is required")
	}
	p, err := contract.Load(root)
	if err != nil {
		return err
	}
	var docs contract.Docs
	if spec != "" {
		b, err := os.ReadFile(spec)
		if err != nil {
			return err
		}
		if docs, err = p.ResolveDocs(b); err != nil {
			return err
		}
	}
	b, err := p.Emit(docs)
	if err != nil {
		return err
	}
	return os.WriteFile(out, b, 0o644)
}
