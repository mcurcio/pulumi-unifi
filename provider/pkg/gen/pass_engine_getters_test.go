package gen

import (
	"encoding/json"
	"strings"
	"testing"

	pschema "github.com/pulumi/pulumi/pkg/v3/codegen/schema"
)

func engineGetterPkg() pschema.PackageSpec {
	return pschema.PackageSpec{
		Name: "unifi",
		Resources: map[string]pschema.ResourceSpec{
			"unifi:qos:Rule": {ObjectTypeSpec: pschema.ObjectTypeSpec{Type: "object", Required: []string{"name"},
				Properties: map[string]pschema.PropertySpec{
					"name":  {TypeSpec: pschema.TypeSpec{Type: "string"}, Description: "The rule's name."},
					"token": {TypeSpec: pschema.TypeSpec{Type: "string"}, Secret: true},
					"tags":  {TypeSpec: pschema.TypeSpec{Type: "array", Items: &pschema.TypeSpec{Type: "string"}}},
				}}},
			"unifi:system:NtpSettings": {ObjectTypeSpec: pschema.ObjectTypeSpec{Type: "object",
				Properties: map[string]pschema.PropertySpec{"mode": {TypeSpec: pschema.TypeSpec{Type: "string"}}}}},
		},
		Functions: map[string]pschema.FunctionSpec{},
		Types:     map[string]pschema.ComplexTypeSpec{},
	}
}

// TestAddEngineGetters: every engine-served resource gets get<Name>(id,
// siteId?) returning <Name>Result, its outputs (types, secrets, descriptions
// and required list kept) plus a required id; the lint's getter rules hold;
// the pass is deterministic and refuses a clash.
func TestAddEngineGetters(t *testing.T) {
	gs := []EngineGetter{{Resource: "unifi:system:NtpSettings", KeyedBySite: true},
		{Resource: "unifi:qos:Rule", NaturalKey: []string{"name"}}}
	pkg := engineGetterPkg()
	fns, err := AddEngineGetters(&pkg, gs)
	if err != nil {
		t.Fatal(err)
	}
	if fns["unifi:qos:Rule"] != "unifi:qos:getRule" || fns["unifi:system:NtpSettings"] != "unifi:system:getNtpSettings" {
		t.Fatalf("getter tokens %v", fns)
	}
	f := pkg.Functions["unifi:qos:getRule"]
	if f.Description != "Reads one QoS rule." || !strings.Contains(f.Inputs.Properties["id"].Description, "id or name") ||
		strings.Join(f.Inputs.Required, ",") != "id" || f.Inputs.Properties[siteIDInput].Description == "" {
		t.Errorf("qos:getRule %+v", f)
	}
	res := pkg.Types["unifi:qos:RuleResult"]
	if strings.Join(res.Required, ",") != "id,name" || !res.Properties["token"].Secret ||
		res.Properties["tags"].Items == nil || res.Properties["name"].Description != "The rule's name." {
		t.Errorf("qos:RuleResult %+v", res)
	}
	ntp := pkg.Functions["unifi:system:getNtpSettings"]
	if ntp.Description != "Reads a site's NTP settings." || !strings.Contains(ntp.Inputs.Properties["id"].Description, "The site (its name or id)") ||
		!strings.Contains(ntp.Inputs.Properties[siteIDInput].Description, "must name the same site") {
		t.Errorf("system:getNtpSettings %+v", ntp)
	}
	for _, v := range LintPublicSurface(pkg) {
		if v.Rule == RuleGetterResult || v.Rule == RuleGetterID || v.Rule == RuleFunctionVerb || v.Rule == RuleDescription {
			t.Errorf("lint: %s", v)
		}
	}
	// Deterministic, whatever the order of the getters.
	again := engineGetterPkg()
	if _, err := AddEngineGetters(&again, []EngineGetter{gs[1], gs[0]}); err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(pkg)
	b, _ := json.Marshal(again)
	if string(a) != string(b) {
		t.Error("two runs differ")
	}
	// A second run clashes with the first's getters; an unknown resource fails.
	if _, err := AddEngineGetters(&pkg, gs); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("clash: %v", err)
	}
	if _, err := AddEngineGetters(&again, []EngineGetter{{Resource: "unifi:qos:Nope"}}); err == nil {
		t.Error("an unknown resource must fail")
	}
}
