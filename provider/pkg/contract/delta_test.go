package contract

import (
	"encoding/json"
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
		{"new resource", Additive, "unifi-native:dns:TxtRecord", "new resource", func(t *testing.T, p *Package) {
			r := &Resource{Getter: "getARecord"}
			_ = r.Fields.Add("text", &Field{Type: "string", Required: true})
			p.Modules["dns"].Resources["TxtRecord"] = r
		}},
		{"new optional input", Additive, "unifi-native:dns:ARecord.ttl", "new optional field", func(t *testing.T, p *Package) {
			_ = p.Modules["dns"].Resources["ARecord"].Fields.Add("ttl", &Field{Type: "integer"})
		}},
		{"new output", Additive, "unifi-native:dns:ARecord.ttl", "new output", func(t *testing.T, p *Package) {
			_ = p.Modules["dns"].Resources["ARecord"].Fields.Add("ttl", &Field{Type: "integer", Required: true, OutputOnly: true})
		}},
		{"new enum value", Additive, "unifi-native:dns:Kind", "new value B", func(t *testing.T, p *Package) {
			p.Modules["dns"].Types["Kind"].Values = append(p.Modules["dns"].Types["Kind"].Values, EnumValue{Value: "B"})
		}},
		{"description", Compatible, "unifi-native:dns:ARecord", "description changed", func(t *testing.T, p *Package) {
			p.Modules["dns"].Resources["ARecord"].Description = "Another sentence."
		}},
		{"new alias", Compatible, "unifi-native:dns:ARecord", "new alias", func(t *testing.T, p *Package) {
			r := p.Modules["dns"].Resources["ARecord"]
			r.Aliases = append(r.Aliases, "unifi:old:Record")
		}},
		{"relaxed to optional", Compatible, "unifi-native:dns:ARecord.domain", "relaxed to optional", func(t *testing.T, p *Package) {
			p.Modules["dns"].Resources["ARecord"].Fields.Get("domain").Required = false
		}},
		{"default made explicit", Compatible, "unifi-native:dns:ARecord.domain", "made explicit", func(t *testing.T, p *Package) {
			p.Modules["dns"].Resources["ARecord"].Fields.Get("domain").Default = "x"
		}},
		{"binding only", Compatible, "bindings/dns.yaml", "no public change", func(t *testing.T, p *Package) {
			p.Bindings["dns"].Resources["ARecord"].Collection = "/v2/c"
		}},
		{"rename with alias", Compatible, "unifi-native:dns:ARecord", "keeps it as an alias", func(t *testing.T, p *Package) {
			m := p.Modules["dns"]
			r := m.Resources["ARecord"]
			r.Aliases = append(r.Aliases, "unifi-native:dns:ARecord")
			m.Resources["AddressRecord"] = r
			delete(m.Resources, "ARecord")
		}},
		{"removed resource", Breaking, "unifi-native:dns:ARecord", "removed", func(t *testing.T, p *Package) {
			delete(p.Modules["dns"].Resources, "ARecord")
		}},
		{"removed field", Breaking, "unifi-native:dns:ARecord.domain", "removed", func(t *testing.T, p *Package) {
			r := p.Modules["dns"].Resources["ARecord"]
			var fs Fields
			for _, n := range r.Fields.Names() {
				if n != "domain" {
					_ = fs.Add(n, r.Fields.Get(n))
				}
			}
			r.Fields = fs
		}},
		{"new required input", Breaking, "unifi-native:dns:ARecord.ttl", "new required input", func(t *testing.T, p *Package) {
			_ = p.Modules["dns"].Resources["ARecord"].Fields.Add("ttl", &Field{Type: "integer", Required: true})
		}},
		{"narrowed type", Breaking, "unifi-native:dns:ARecord.domain", "type string became Kind", func(t *testing.T, p *Package) {
			p.Modules["dns"].Resources["ARecord"].Fields.Get("domain").Type = "Kind"
		}},
		{"enum value removed", Breaking, "unifi-native:dns:Kind", "value A removed", func(t *testing.T, p *Package) {
			p.Modules["dns"].Types["Kind"].Values = nil
		}},
		{"replaceOnChange added", Breaking, "unifi-native:dns:ARecord.domain", "now replaces", func(t *testing.T, p *Package) {
			p.Modules["dns"].Resources["ARecord"].Fields.Get("domain").ReplaceOnChange = true
		}},
		{"secret removed", Breaking, "unifi-native:dns:ARecordResult.domain", "no longer secret", func(t *testing.T, p *Package) {
			p.Modules["dns"].Types["ARecordResult"].Fields.Get("domain").Secret = false
		}},
		{"identity", Breaking, "unifi-native:dns:ARecord", "natural key", func(t *testing.T, p *Package) {
			p.Modules["dns"].Resources["ARecord"].NaturalKey = nil
		}},
		{"alias removed", Breaking, "unifi-native:dns:ARecord", "alias unifi:sites/v1:DnsARecord removed", func(t *testing.T, p *Package) {
			p.Modules["dns"].Resources["ARecord"].Aliases = nil
		}},
		{"no longer an input", Breaking, "unifi-native:dns:ARecord.domain", "no longer an input", func(t *testing.T, p *Package) {
			p.Modules["dns"].Resources["ARecord"].Fields.Get("domain").OutputOnly = true
		}},
		{"function input removed", Breaking, "unifi-native:dns:getARecord.id", "input removed", func(t *testing.T, p *Package) {
			p.Modules["dns"].Functions["getARecord"].Inputs = Fields{}
		}},
		{"a rename is compared through its alias", Breaking, "unifi-native:dns:AddressRecord.ttl", "new required input", func(t *testing.T, p *Package) {
			m := p.Modules["dns"]
			r := m.Resources["ARecord"]
			r.Aliases = append(r.Aliases, "unifi-native:dns:ARecord")
			_ = r.Fields.Add("ttl", &Field{Type: "integer", Required: true})
			m.Resources["AddressRecord"] = r
			delete(m.Resources, "ARecord")
		}},
		{"function removed", Breaking, "unifi-native:dns:getARecord", "removed", func(t *testing.T, p *Package) {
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

// TestContractRenameWithoutAliasAlwaysFails: a resource renamed with no
// alias orphans its state; no breaking marker acknowledges it (make
// contract-delta fails on it whatever the commits declare: package release).
func TestContractRenameWithoutAliasAlwaysFails(t *testing.T) {
	base, head := deltaMini(t), deltaMini(t)
	m := head.Modules["dns"]
	m.Resources["AddressRecord"] = m.Resources["ARecord"]
	delete(m.Resources, "ARecord")
	cs := Delta(base, head)
	c := findChange(cs, Breaking, "unifi-native:dns:ARecord", "without an alias")
	if c == nil || !c.Unacknowledgeable {
		t.Fatalf("a rename without an alias is not an unacknowledgeable break: %v", cs)
	}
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
	const res = "unifi-native:dns:ARecord"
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
		{"removed function", "unifi-native:dns:getARecord", "function removed", func(p *pschema.PackageSpec) { delete(p.Functions, "unifi-native:dns:getARecord") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			head := fresh()
			c.mutate(&head)
			cs := SchemaDelta(fresh(), head)
			if findChange(cs, Breaking, c.subject, c.detail) == nil {
				t.Errorf("no breaking %q on %s: %v", c.detail, c.subject, cs)
			}
		})
	}
}
