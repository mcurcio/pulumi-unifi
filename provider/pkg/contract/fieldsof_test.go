package contract

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestContractFieldsOf: a fieldsOf type emits exactly its source's
// properties (names, types, flags and text, borrowed text included) under
// its own name, and its fields add no description location of their own.
func TestContractFieldsOf(t *testing.T) {
	p := load(t)
	docs, _ := specDocs(t, p)
	pkg, err := p.Schema(docs)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, mn := range sortedKeys(p.Modules) {
		m := p.Modules[mn]
		locs := DocLocations(m)
		for _, tn := range sortedKeys(m.Types) {
			ty := m.Types[tn]
			if ty.FieldsOf == "" {
				continue
			}
			n++
			got, src := pkg.Types[p.Token(mn, tn)], pkg.Types[p.Token(mn, ty.FieldsOf)]
			if len(got.Properties) == 0 || !reflect.DeepEqual(got.Properties, src.Properties) || !reflect.DeepEqual(got.Required, src.Required) {
				t.Errorf("%s:%s does not emit the fields of %s", mn, tn, ty.FieldsOf)
			}
			if !reflect.DeepEqual(ty.Fields.Names(), m.Types[ty.FieldsOf].Fields.Names()) {
				t.Errorf("%s:%s: fields %v, not its source's order %v", mn, tn, ty.Fields.Names(), m.Types[ty.FieldsOf].Fields.Names())
			}
			for k := range locs {
				if strings.HasPrefix(k, DocKey("types", tn)+".") {
					t.Errorf("%s: %s is a description location; a fieldsOf type's fields have their source's", mn, k)
				}
			}
		}
	}
	if n == 0 {
		t.Error("no fieldsOf type in the contract: the list items it names are gone")
	}
}

// TestContractFieldsOfRefusals: a fieldsOf type names one object type of
// its module, declares nothing of its own, and its copy is its own.
func TestContractFieldsOfRefusals(t *testing.T) {
	for _, c := range []struct {
		name, want string
		ty         *Type
	}{
		{"unknown source", "is not a type of the module", &Type{FieldsOf: "Nope"}},
		{"itself", "names the type itself", &Type{FieldsOf: "ARecordSummary"}},
		{"chain", "is itself a fieldsOf type", &Type{FieldsOf: "Chained"}},
		{"enum source", "is not an object type", &Type{FieldsOf: "Mode"}},
		{"own enum", "declares no fields or enum", &Type{FieldsOf: "ARecordResult", Enum: "string"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := mini(t)
			m := p.Modules["dns"]
			m.Types["Mode"] = &Type{Enum: "string", Values: []EnumValue{{Value: "X"}}}
			m.Types["Chained"] = &Type{FieldsOf: "ARecordResult"}
			m.Types["ARecordSummary"] = c.ty
			wantErr(t, p.resolveFieldsOf(), c.want)
		})
	}
	t.Run("own fields", func(t *testing.T) {
		p := mini(t)
		s := &Type{FieldsOf: "ARecordResult"}
		_ = s.Fields.Add("domain", &Field{Type: "string"})
		p.Modules["dns"].Types["ARecordSummary"] = s
		wantErr(t, p.resolveFieldsOf(), "declares no fields or enum")
	})
	t.Run("a copy", func(t *testing.T) {
		p := mini(t)
		m := p.Modules["dns"]
		m.Types["ARecordSummary"] = &Type{FieldsOf: "ARecordResult"}
		if errs := p.resolveFieldsOf(); len(errs) > 0 {
			t.Fatal(errs)
		}
		m.Types["ARecordSummary"].Fields.Get("domain").Secret = true
		if m.Types["ARecordResult"].Fields.Get("domain").Secret {
			t.Error("an edit of the copy moved its source")
		}
		if errs := append(p.Check(), p.LintSeparation()...); len(errs) > 0 {
			t.Error(errs)
		}
	})
	t.Run("format refuses fields beside fieldsOf", func(t *testing.T) {
		v, err := compileSchema(filepath.Join(repoRoot(t), ContractDir, ContractSchemaFile))
		if err != nil {
			t.Fatal(err)
		}
		doc := []byte("module: dns\ntypes:\n  ARecordSummary:\n    fieldsOf: ARecordResult\n    fields: {domain: {type: string}}\n")
		if err := decode("dns.yaml", doc, v, "#/$defs/module", &Module{}); err == nil {
			t.Error("contract.schema.json takes a type with both fieldsOf and fields")
		}
		ok := []byte("module: dns\ntypes:\n  ARecordSummary: {fieldsOf: ARecordResult}\n")
		if err := decode("dns.yaml", ok, v, "#/$defs/module", &Module{}); err != nil {
			t.Errorf("contract.schema.json refuses a fieldsOf type: %v", err)
		}
	})
}
