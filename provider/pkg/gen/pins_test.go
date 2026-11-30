package gen

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// TestPulumiPinsAgree: the Pulumi CLI that generates the SDK (the Makefile's
// PULUMI_VERSION, CI's pulumi-version) and the Pulumi Go modules the
// generator and plugin build with (provider/go.mod pulumi/pkg and
// pulumi/sdk) are one version.
func TestPulumiPinsAgree(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	read := func(rel string) string {
		b, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	pins := map[string][]string{}
	add := func(what, text, re string) {
		for _, m := range regexp.MustCompile(re).FindAllStringSubmatch(text, -1) {
			pins[m[1]] = append(pins[m[1]], what)
		}
	}
	gomod := read("provider/go.mod")
	add("go.mod pulumi/pkg", gomod, `(?m)^\s*github\.com/pulumi/pulumi/pkg/v3 v(\S+)`)
	add("go.mod pulumi/sdk", gomod, `(?m)^\s*github\.com/pulumi/pulumi/sdk/v3 v(\S+)`)
	add("Makefile PULUMI_VERSION", read("Makefile"), `(?m)^PULUMI_VERSION\s*:=\s*(\S+)`)
	add("ci.yml pulumi-version", read(".github/workflows/ci.yml"), `(?m)^\s*pulumi-version:\s*(\S+)`)
	add("release.yml pulumi-version", read(".github/workflows/release.yml"), `(?m)^\s*pulumi-version:\s*(\S+)`)
	n := 0
	for _, w := range pins {
		n += len(w)
	}
	if len(pins) != 1 || n < 5 {
		t.Errorf("the Pulumi pins disagree or are missing (want one version, at least 5 pins): %v", pins)
	}
}
