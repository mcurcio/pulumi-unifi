package contract

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	pschema "github.com/pulumi/pulumi/pkg/v3/codegen/schema"
)

func findChange(cs []Change, class, subject, detail string) *Change {
	for i, c := range cs {
		if c.Class == class && c.Subject == subject && strings.Contains(c.Detail, detail) {
			return &cs[i]
		}
	}
	return nil
}

// TestContractDeltaClasses mutates a clean contract once per delta rule
// (docs/design/contract-first.md §7.2) and expects that class.
func TestContractDeltaClasses(t *testing.T) {
	for _, c := range []struct {
		name, class, subject, detail string
		mutate                       func(t *testing.T, p *Package)
	}{
		{"new resource", Additive, "unifi:dns:TxtRecord", "new resource", func(t *testing.T, p *Package) {
			r := &Resource{Getter: "getARecord"}
			_ = r.Fields.Add("text", &Field{Type: "string", Required: true})
			p.Modules["dns"].Resources["TxtRecord"] = r
		}},
		{"new optional input", Additive, "unifi:dns:ARecord.ttl", "new optional field", func(t *testing.T, p *Package) {
			_ = p.Modules["dns"].Resources["ARecord"].Fields.Add("ttl", &Field{Type: "integer"})
		}},
		{"new output", Additive, "unifi:dns:ARecord.ttl", "new output", func(t *testing.T, p *Package) {
			_ = p.Modules["dns"].Resources["ARecord"].Fields.Add("ttl", &Field{Type: "integer", Required: true, OutputOnly: true})
		}},
		{"new enum value", Additive, "unifi:dns:Kind", "new value B", func(t *testing.T, p *Package) {
			p.Modules["dns"].Types["Kind"].Values = append(p.Modules["dns"].Types["Kind"].Values, EnumValue{Value: "B"})
		}},
		{"description", Compatible, "unifi:dns:ARecord", "description changed", func(t *testing.T, p *Package) {
			p.Modules["dns"].Resources["ARecord"].Description = "Another sentence."
		}},
		{"new alias", Compatible, "unifi:dns:ARecord", "new alias", func(t *testing.T, p *Package) {
			r := p.Modules["dns"].Resources["ARecord"]
			r.Aliases = append(r.Aliases, "unifi:old:Record")
		}},
		{"relaxed to optional", Compatible, "unifi:dns:ARecord.domain", "relaxed to optional", func(t *testing.T, p *Package) {
			p.Modules["dns"].Resources["ARecord"].Fields.Get("domain").Required = false
		}},
		{"default made explicit", Compatible, "unifi:dns:ARecord.domain", "made explicit", func(t *testing.T, p *Package) {
			p.Modules["dns"].Resources["ARecord"].Fields.Get("domain").Default = "x"
		}},
		{"binding only", Compatible, "bindings/dns.yaml", "no public change", func(t *testing.T, p *Package) {
			p.Bindings["dns"].Resources["ARecord"].Collection = "/v2/c"
		}},
		{"rename with alias", Compatible, "unifi:dns:ARecord", "keeps it as an alias", func(t *testing.T, p *Package) {
			m := p.Modules["dns"]
			r := m.Resources["ARecord"]
			r.Aliases = append(r.Aliases, "unifi:dns:ARecord")
			m.Resources["AddressRecord"] = r
			delete(m.Resources, "ARecord")
		}},
		{"removed resource", Breaking, "unifi:dns:ARecord", "removed", func(t *testing.T, p *Package) {
			delete(p.Modules["dns"].Resources, "ARecord")
		}},
		{"removed field", Breaking, "unifi:dns:ARecord.domain", "removed", func(t *testing.T, p *Package) {
			r := p.Modules["dns"].Resources["ARecord"]
			var fs Fields
			for _, n := range r.Fields.Names() {
				if n != "domain" {
					_ = fs.Add(n, r.Fields.Get(n))
				}
			}
			r.Fields = fs
		}},
		{"new required input", Breaking, "unifi:dns:ARecord.ttl", "new required input", func(t *testing.T, p *Package) {
			_ = p.Modules["dns"].Resources["ARecord"].Fields.Add("ttl", &Field{Type: "integer", Required: true})
		}},
		{"narrowed type", Breaking, "unifi:dns:ARecord.domain", "type string became Kind", func(t *testing.T, p *Package) {
			p.Modules["dns"].Resources["ARecord"].Fields.Get("domain").Type = "Kind"
		}},
		{"enum value removed", Breaking, "unifi:dns:Kind", "value A removed", func(t *testing.T, p *Package) {
			p.Modules["dns"].Types["Kind"].Values = nil
		}},
		{"replaceOnChange added", Breaking, "unifi:dns:ARecord.domain", "now replaces", func(t *testing.T, p *Package) {
			p.Modules["dns"].Resources["ARecord"].Fields.Get("domain").ReplaceOnChange = true
		}},
		{"secret removed", Breaking, "unifi:dns:ARecordResult.domain", "no longer secret", func(t *testing.T, p *Package) {
			p.Modules["dns"].Types["ARecordResult"].Fields.Get("domain").Secret = false
		}},
		{"identity", Breaking, "unifi:dns:ARecord", "natural key", func(t *testing.T, p *Package) {
			p.Modules["dns"].Resources["ARecord"].NaturalKey = nil
		}},
		{"alias removed", Breaking, "unifi:dns:ARecord", "alias unifi:sites/v1:DnsARecord removed", func(t *testing.T, p *Package) {
			p.Modules["dns"].Resources["ARecord"].Aliases = nil
		}},
		{"no longer an input", Breaking, "unifi:dns:ARecord.domain", "no longer an input", func(t *testing.T, p *Package) {
			p.Modules["dns"].Resources["ARecord"].Fields.Get("domain").OutputOnly = true
		}},
		{"function input removed", Breaking, "unifi:dns:getARecord.id", "input removed", func(t *testing.T, p *Package) {
			p.Modules["dns"].Functions["getARecord"].Inputs = Fields{}
		}},
		{"a rename is compared through its alias", Breaking, "unifi:dns:AddressRecord.ttl", "new required input", func(t *testing.T, p *Package) {
			m := p.Modules["dns"]
			r := m.Resources["ARecord"]
			r.Aliases = append(r.Aliases, "unifi:dns:ARecord")
			_ = r.Fields.Add("ttl", &Field{Type: "integer", Required: true})
			m.Resources["AddressRecord"] = r
			delete(m.Resources, "ARecord")
		}},
		{"function removed", Breaking, "unifi:dns:getARecord", "removed", func(t *testing.T, p *Package) {
			delete(p.Modules["dns"].Functions, "getARecord")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			base, head := deltaMini(t), deltaMini(t)
			c.mutate(t, head)
			cs := Delta(base, head)
			if findChange(cs, c.class, c.subject, c.detail) == nil {
				t.Errorf("no %s change of %s (%q) in %v", c.class, c.subject, c.detail, cs)
			}
		})
	}
	if cs := Delta(deltaMini(t), deltaMini(t)); len(cs) != 0 {
		t.Errorf("an unchanged contract has changes: %v", cs)
	}
}

// deltaMini is mini with an alias, a natural key, an enum and a secret.
func deltaMini(t *testing.T) *Package {
	p := mini(t)
	m := p.Modules["dns"]
	r := m.Resources["ARecord"]
	r.Aliases, r.NaturalKey = []string{"unifi:sites/v1:DnsARecord"}, []string{"domain"}
	m.Types["Kind"] = &Type{Enum: "string", Values: []EnumValue{{Value: "A"}}}
	m.Types["ARecordResult"].Fields.Get("domain").Secret = true
	_ = m.Functions["getARecord"].Inputs.Add("id", &Field{Type: "string", Required: true})
	return p
}

// TestContractRenameWithoutAliasAlwaysFails: a resource renamed with no
// alias orphans its state; no CHANGELOG entry acknowledges it.
func TestContractBump(t *testing.T) {
	for _, tc := range []struct {
		classes []string
		want    string
	}{
		{nil, "none"},
		{[]string{Compatible}, "patch"},
		{[]string{Compatible, Additive}, "minor"},
		{[]string{Additive, Breaking, Compatible}, "major"},
	} {
		var cs []Change
		for _, c := range tc.classes {
			cs = append(cs, Change{Class: c})
		}
		if got := Bump(cs); got != tc.want {
			t.Errorf("Bump(%v) = %s, want %s", tc.classes, got, tc.want)
		}
	}
}

func TestContractRenameWithoutAliasAlwaysFails(t *testing.T) {
	base, head := deltaMini(t), deltaMini(t)
	m := head.Modules["dns"]
	m.Resources["AddressRecord"] = m.Resources["ARecord"]
	delete(m.Resources, "ARecord")
	cs := Delta(base, head)
	c := findChange(cs, Breaking, "unifi:dns:ARecord", "without an alias")
	if c == nil || !c.Unacknowledgeable {
		t.Fatalf("a rename without an alias is not an unacknowledgeable break: %v", cs)
	}
	if u := Unacknowledged(cs, []string{"`unifi:dns:ARecord` is now `unifi:dns:AddressRecord`."}); len(u) != 1 {
		t.Errorf("a CHANGELOG entry acknowledged a rename without an alias: %v", u)
	}
}

// TestContractAcknowledgement: a breaking change passes only when a
// `### Breaking` bullet of `## [Unreleased]` names its token.
func TestContractAcknowledgement(t *testing.T) {
	changelog := []byte(`# Changelog

## [Unreleased]

### Breaking

<!--
- a commented bullet naming unifi:dns:Gone does not count
-->

- **Records.** ` + "`dns:ARecord`" + ` lost its
  natural key.

### Added

- unifi:dns:Other is new.

## [0.1.0]

### Breaking

- unifi:dns:Old was removed.
`)
	ack := BreakingBullets(changelog)
	if len(ack) != 1 || !strings.Contains(ack[0], "natural key") {
		t.Fatalf("bullets %q", ack)
	}
	cs := []Change{
		{Class: Breaking, Subject: "unifi:dns:ARecord", Detail: "natural key"},
		{Class: Breaking, Subject: "unifi:dns:ARecordResult.domain", Detail: "no longer secret"},
		{Class: Breaking, Subject: "unifi:dns:Other", Detail: "removed"},
		{Class: Breaking, Subject: "unifi:dns:Old", Detail: "removed"},
		{Class: Breaking, Subject: "unifi:dns:Gone", Detail: "removed"},
		{Class: Additive, Subject: "unifi:dns:New", Detail: "new resource"},
	}
	var got []string
	for _, c := range Unacknowledged(cs, ack) {
		got = append(got, c.Subject)
	}
	if want := "unifi:dns:ARecordResult.domain unifi:dns:Other unifi:dns:Old unifi:dns:Gone"; strings.Join(got, " ") != want {
		t.Errorf("unacknowledged %q, want %q", got, want)
	}
}

// TestContractDelta is make contract-delta: the contract at the base
// (CONTRACT_BASE, a directory holding the base's contract/ and bindings/)
// against the working tree's. It logs every change by class (the version
// bump they need, §7.3) and fails on a breaking change CHANGELOG.md does
// not acknowledge. Skips without a base (local dev) or when the base has no
// contract (first introduction).
func TestContractDelta(t *testing.T) {
	dir := os.Getenv("CONTRACT_BASE")
	if dir == "" {
		t.Skip("CONTRACT_BASE unset: make contract-delta CONTRACT_BASE_REF=<ref> supplies the base")
	}
	if _, err := os.Stat(filepath.Join(dir, ContractDir, ProviderFile)); err != nil {
		t.Skipf("the base has no contract (first introduction): %v", err)
	}
	base, err := Load(dir)
	if err != nil {
		t.Fatalf("the base contract: %v", err)
	}
	head := load(t)
	cs := Delta(base, head)
	cs = append(cs, schemaDeltaFromBase(t, head)...)
	count := map[string]int{}
	for _, c := range cs {
		count[c.Class]++
		t.Log(c)
	}
	t.Logf("contract delta: %d breaking, %d additive, %d compatible: a %s version bump", count[Breaking], count[Additive], count[Compatible], Bump(cs))
	cl, err := os.ReadFile(filepath.Join(repoRoot(t), "CHANGELOG.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range Unacknowledged(cs, BreakingBullets(cl)) {
		if c.Unacknowledgeable {
			t.Errorf("%s (no CHANGELOG entry makes this pass)", c)
		} else {
			t.Errorf("%s: not acknowledged (name %s in a `### Breaking` bullet under `## [Unreleased]` in CHANGELOG.md, or revert it)", c, c.Subject)
		}
	}
}

// schemaDeltaFromBase compares the schema the base's own emitter emitted
// (CONTRACT_BASE_SCHEMA, written by make contract-delta from an archive of
// the base ref) with the schema the working tree emits: a change to the
// emitter, or to a borrowed description's source, moves the schema with no
// contract edit, so Delta alone would not see it.
func schemaDeltaFromBase(t *testing.T, head *Package) []Change {
	t.Helper()
	path := os.Getenv("CONTRACT_BASE_SCHEMA")
	if path == "" {
		t.Log("CONTRACT_BASE_SCHEMA unset: the emitted schemas are not compared")
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the base schema: %v", err)
	}
	docs, _ := specDocs(t, head)
	cs, err := EmittedDelta(b, head, docs)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return cs
}

// TestSchemaDeltaClasses mutates the emitted schema once per schema-level
// class and expects a breaking change on that subject; an unchanged schema
// has none.
func TestSchemaDeltaClasses(t *testing.T) {
	fresh := func() pschema.PackageSpec {
		b, err := MarshalSchema(loadGoldenSchema(t))
		if err != nil {
			t.Fatal(err)
		}
		var pkg pschema.PackageSpec
		if err := json.Unmarshal(b, &pkg); err != nil {
			t.Fatal(err)
		}
		return pkg
	}
	if cs := SchemaDelta(fresh(), fresh()); len(cs) != 0 {
		t.Fatalf("an unchanged schema has changes: %v", cs)
	}
	const res = "unifi:dns:ARecord"
	pkg := fresh()
	r, ok := pkg.Resources[res]
	if !ok {
		t.Fatalf("%s is not in the schema", res)
	}
	var input, secretOwner, secretProp, enum string
	for _, n := range sortedKeys(r.InputProperties) {
		input = n
		break
	}
	for _, tok := range sortedKeys(pkg.Types) {
		for _, n := range sortedKeys(pkg.Types[tok].Properties) {
			if pkg.Types[tok].Properties[n].Secret && secretOwner == "" {
				secretOwner, secretProp = tok, n
			}
		}
	}
	for _, tok := range sortedKeys(pkg.Types) {
		if len(pkg.Types[tok].Enum) > 1 {
			enum = tok
			break
		}
	}
	if input == "" || secretOwner == "" || enum == "" {
		t.Fatalf("no input (%q), secret property (%q) or enum (%q) to mutate", input, secretOwner, enum)
	}
	for _, c := range []struct {
		name, subject, detail string
		mutate                func(p *pschema.PackageSpec)
	}{
		{"removed resource", res, "resource removed", func(p *pschema.PackageSpec) { delete(p.Resources, res) }},
		{"removed input", res + "." + input, "input removed", func(p *pschema.PackageSpec) { delete(p.Resources[res].InputProperties, input) }},
		{"new required input", res + ".ttl", "new required input", func(p *pschema.PackageSpec) {
			r := p.Resources[res]
			r.RequiredInputs = append(r.RequiredInputs, "ttl")
			p.Resources[res] = r
		}},
		{"type changed", res + "." + input, "input type", func(p *pschema.PackageSpec) {
			p.Resources[res].InputProperties[input] = pschema.PropertySpec{TypeSpec: pschema.TypeSpec{Type: "boolean"}}
		}},
		{"replaceOnChanges", res + "." + input, "now replaces", func(p *pschema.PackageSpec) {
			ps := p.Resources[res].InputProperties[input]
			ps.ReplaceOnChanges = true
			p.Resources[res].InputProperties[input] = ps
		}},
		{"removed secret", secretOwner + "." + secretProp, "no longer secret", func(p *pschema.PackageSpec) {
			ps := p.Types[secretOwner].Properties[secretProp]
			ps.Secret = false
			p.Types[secretOwner].Properties[secretProp] = ps
		}},
		{"removed enum value", enum, "removed", func(p *pschema.PackageSpec) {
			ty := p.Types[enum]
			ty.Enum = ty.Enum[1:]
			p.Types[enum] = ty
		}},
		{"removed function", "unifi:dns:getARecord", "function removed", func(p *pschema.PackageSpec) { delete(p.Functions, "unifi:dns:getARecord") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			head := fresh()
			c.mutate(&head)
			cs := SchemaDelta(fresh(), head)
			if findChange(cs, Breaking, c.subject, c.detail) == nil {
				t.Errorf("no breaking %q on %s: %v", c.detail, c.subject, cs)
			}
			if u := Unacknowledged(cs, []string{"`" + strings.SplitN(c.subject, ".", 2)[0] + "` changed."}); len(u) != 0 {
				t.Errorf("a bullet naming the token did not acknowledge it: %v", u)
			}
		})
	}
}
