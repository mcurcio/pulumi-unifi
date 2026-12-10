package contract

import (
	"os"
	"strings"
	"testing"

	pschema "github.com/pulumi/pulumi/pkg/v3/codegen/schema"
)

// TestLeakLintCatchesMutations is the lint's own mutation test
// (docs/design/public-surface.md §9.1, I2): each mutation plants one backend
// leak or one name the naming rules removed in the clean schema the contract emits,
// and the lint must report it under a rule the allowlist may not hold. A rule
// that stops catching its class of leak fails here, not silently in a shipped
// schema.
func TestLeakLintCatchesMutations(t *testing.T) {
	allow, err := os.ReadFile("testdata/leak-allowlist.txt")
	if err != nil {
		t.Fatal(err)
	}
	const res = "unifi-native:dns:ARecord"
	descr := func(d string) func(*pschema.PackageSpec) {
		return func(p *pschema.PackageSpec) {
			r := p.Resources[res]
			r.Description = d
			p.Resources[res] = r
		}
	}
	prop := func(name string) func(*pschema.PackageSpec) {
		return func(p *pschema.PackageSpec) {
			r := p.Resources[res]
			r.Properties[name] = pschema.PropertySpec{TypeSpec: pschema.TypeSpec{Type: "string"}}
			p.Resources[res] = r
		}
	}
	objType := func(tok string) func(*pschema.PackageSpec) {
		return func(p *pschema.PackageSpec) {
			p.Types[tok] = pschema.ComplexTypeSpec{ObjectTypeSpec: pschema.ObjectTypeSpec{Type: "object"}}
		}
	}
	renameFn := func(from, to string) func(*pschema.PackageSpec) {
		return func(p *pschema.PackageSpec) {
			p.Functions[to] = p.Functions[from]
			delete(p.Functions, from)
		}
	}
	cases := map[string]func(*pschema.PackageSpec){
		"v2 request line":       descr("A QoS rule (POST /v2/api/site/default/qos-rules)."),
		"v2 word":               descr("A QoS rule served by the v2 API of the Network app."),
		"classic path":          descr("Stored at /api/s/default/rest/usergroup."),
		"integration path":      descr("See /integration for details."),
		"unquoted request line": descr("Answers GET /sites/{siteId}/dns/policies."),
		"request path field":    descr("The error names its requestPath."),
		"classic word":          descr("A classic setting."),
		"snake property":        prop("qos_rate_max_down"),
		"underscore id":         prop("_id"),
		"attr property":         prop("attrHiddenId"),
		"backend word property": prop("integrationId"),
		"removed config key": func(p *pschema.PackageSpec) {
			p.Config.Variables["networkBaseUrl"] = pschema.PropertySpec{TypeSpec: pschema.TypeSpec{Type: "string"}}
		},
		"removed provider input": func(p *pschema.PackageSpec) {
			p.Provider.InputProperties["networkBaseUrl"] = pschema.PropertySpec{TypeSpec: pschema.TypeSpec{Type: "string"}}
		},
		"stage token": func(p *pschema.PackageSpec) {
			p.Resources["unifi:sites/v1:DnsARecord"] = p.Resources[res]
		},
		"dto type": func(p *pschema.PackageSpec) {
			p.Types["unifi-native:qos:QosRuleDto"] = pschema.ComplexTypeSpec{ObjectTypeSpec: pschema.ObjectTypeSpec{Type: "object"}}
		},
		// The naming rules (never allowlisted): each mutation brings back
		// one name the rules removed.
		"module word in a type":   objType("unifi-native:wifi:WifiDevicesFilter"),
		"module word in a getter": renameFn("unifi-native:dns:getARecord", "unifi-native:dns:getDnsARecord"),
		"getter without its domain": func(p *pschema.PackageSpec) {
			f := p.Functions["unifi-native:dns:getARecord"]
			f.Description = "Reads one A record."
			p.Functions["unifi-native:dns:getARecord"] = f
		},
		"detail noise":             objType("unifi-native:wifi:Wpa2PersonalSecurityConfigurationDetail"),
		"overview noise":           objType("unifi-native:client:WiredClientOverview"),
		"properties noise":         objType("unifi-native:wifi:OpenSecurityConfigurationPropertiesEncryption"),
		"item noise":               objType("unifi-native:firewall:ConnectionStateFilterItem"),
		"family noise":             objType("unifi-native:firewall:Policy_family"),
		"numeric suffix":           objType("unifi-native:dns:Record12"),
		"repeated word":            objType("unifi-native:client:GuestAuthorizationAuthorizationMethod"),
		"capital acronym in type":  objType("unifi-native:network:PXEConfiguration"),
		"capital unit in property": prop("frequencyGHz"),
		"capital acronym property": prop("ipv4DNSServers"),
		"getter result name": func(p *pschema.PackageSpec) {
			f := p.Functions["unifi-native:dns:getARecord"]
			f.ReturnType = &pschema.ReturnTypeSpec{TypeSpec: &pschema.TypeSpec{Ref: "#/types/unifi-native:dns:DnsARecord"}}
			p.Functions["unifi-native:dns:getARecord"] = f
		},
		"getter id input": func(p *pschema.PackageSpec) {
			f := p.Functions["unifi-native:dns:getARecord"]
			in := *f.Inputs
			in.Properties = map[string]pschema.PropertySpec{"dnsPolicyId": in.Properties["id"], "siteId": in.Properties["siteId"]}
			f.Inputs = &in
			p.Functions["unifi-native:dns:getARecord"] = f
		},
		"list result name": func(p *pschema.PackageSpec) {
			f := p.Functions["unifi-native:dns:listRecords"]
			f.ReturnType = &pschema.ReturnTypeSpec{TypeSpec: &pschema.TypeSpec{Ref: "#/types/unifi-native:firewall:PolicyPage"}}
			p.Functions["unifi-native:dns:listRecords"] = f
		},
		// A list item is <X>Summary: <X>Result is a getter's answer alone.
		"list union item named Result": func(p *pschema.PackageSpec) {
			pageItems(p, "unifi-native:dns:RecordPage", func(items *pschema.TypeSpec) {
				items.OneOf = append([]pschema.TypeSpec{}, items.OneOf...)
				items.OneOf[0] = pschema.TypeSpec{Ref: "#/types/unifi-native:dns:ARecordResult"}
			})
		},
		"list item named Result": func(p *pschema.PackageSpec) {
			pageItems(p, "unifi-native:firewall:PolicyPage", func(items *pschema.TypeSpec) {
				items.Ref = "#/types/unifi-native:firewall:PolicyResult"
			})
		},
		"list item named as its resource": func(p *pschema.PackageSpec) {
			pageItems(p, "unifi-native:firewall:PolicyPage", func(items *pschema.TypeSpec) {
				items.Ref = "#/types/unifi-native:firewall:Policy"
			})
		},
		// A list returns its items alone (owner decision P1): the page
		// envelope, or items under another name, is a leak.
		"list page count": func(p *pschema.PackageSpec) {
			pageEdit(p, "unifi-native:dns:RecordPage", func(props map[string]pschema.PropertySpec, req *[]string) {
				props["count"] = pschema.PropertySpec{TypeSpec: pschema.TypeSpec{Type: "integer"}}
				*req = append(*req, "count")
			})
		},
		"list page totalCount": func(p *pschema.PackageSpec) {
			pageEdit(p, "unifi-native:firewall:PolicyPage", func(props map[string]pschema.PropertySpec, _ *[]string) {
				props["totalCount"] = pschema.PropertySpec{TypeSpec: pschema.TypeSpec{Type: "integer"}}
			})
		},
		"list page offset and limit": func(p *pschema.PackageSpec) {
			pageEdit(p, "unifi-native:dpi:ApplicationPage", func(props map[string]pschema.PropertySpec, _ *[]string) {
				props["offset"] = pschema.PropertySpec{TypeSpec: pschema.TypeSpec{Type: "integer"}}
				props["limit"] = pschema.PropertySpec{TypeSpec: pschema.TypeSpec{Type: "integer"}}
			})
		},
		"list items named data": func(p *pschema.PackageSpec) {
			pageEdit(p, "unifi-native:firewall:PolicyPage", func(props map[string]pschema.PropertySpec, req *[]string) {
				props["data"] = props[ItemsField]
				delete(props, ItemsField)
				*req = []string{"data"}
			})
		},
		"list items optional": func(p *pschema.PackageSpec) {
			pageEdit(p, "unifi-native:firewall:PolicyPage", func(_ map[string]pschema.PropertySpec, req *[]string) {
				*req = nil
			})
		},
		"list not plural":  renameFn("unifi-native:dns:listRecords", "unifi-native:dns:listRecord"),
		"no function verb": renameFn("unifi-native:dns:listRecords", "unifi-native:dns:records"),
		"digit enum value": func(p *pschema.PackageSpec) {
			ct := p.Types["unifi-native:device:PoeStandard"]
			ct.Enum = append([]pschema.EnumValueSpec{}, ct.Enum...)
			ct.Enum[0].Name = "8023af"
			p.Types["unifi-native:device:PoeStandard"] = ct
		},
	}
	// Each list mutation must be caught by the list-item rule itself, not
	// only by some other rule a type change happens to trip.
	listItemCases := map[string]bool{"list union item named Result": true, "list item named Result": true, "list item named as its resource": true}
	// Each page mutation must be caught by the page-envelope rule itself.
	pageCases := map[string]bool{"list page count": true, "list page totalCount": true, "list page offset and limit": true,
		"list items named data": true, "list items optional": true}
	if errs := LeakAllowlistErrors(loadGoldenSchema(t), allow, false); len(errs) != 0 {
		t.Fatalf("the baseline is not clean: %s", strings.Join(errs, "; "))
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			pkg := loadGoldenSchema(t)
			mutate(&pkg)
			errs := LeakAllowlistErrors(pkg, allow, false)
			if len(errs) == 0 {
				t.Fatalf("the lint passes a schema with a %s", name)
			}
			for _, e := range errs {
				if !strings.HasPrefix(e, "leak: ") {
					t.Errorf("not reported as a leak: %s", e)
				}
			}
			if listItemCases[name] && !strings.Contains(strings.Join(errs, "\n"), "leak: "+RuleListItem+" ") {
				t.Errorf("not reported under %s: %s", RuleListItem, strings.Join(errs, "; "))
			}
			if pageCases[name] && !strings.Contains(strings.Join(errs, "\n"), "leak: "+RulePageEnvelope+" ") {
				t.Errorf("not reported under %s: %s", RulePageEnvelope, strings.Join(errs, "; "))
			}
		})
	}
}

// pageItems edits the item type of a list page's data in place.
func pageItems(p *pschema.PackageSpec, page string, edit func(*pschema.TypeSpec)) {
	ct := p.Types[page]
	props := map[string]pschema.PropertySpec{}
	for k, v := range ct.Properties {
		props[k] = v
	}
	data := props[ItemsField]
	items := *data.Items
	edit(&items)
	data.Items = &items
	props[ItemsField] = data
	ct.Properties = props
	p.Types[page] = ct
}

// pageEdit edits a list page's properties (a copy) and required names.
func pageEdit(p *pschema.PackageSpec, page string, edit func(props map[string]pschema.PropertySpec, required *[]string)) {
	ct := p.Types[page]
	props := map[string]pschema.PropertySpec{}
	for k, v := range ct.Properties {
		props[k] = v
	}
	required := append([]string{}, ct.Required...)
	edit(props, &required)
	ct.Properties, ct.Required = props, required
	p.Types[page] = ct
}

// TestPageEnvelopeNeverAllowlisted: a list returns its items alone, and the
// page-envelope class is fixed, so the allowlist may not hold it again: a
// page that brings back the envelope fails even when its line is listed.
func TestPageEnvelopeNeverAllowlisted(t *testing.T) {
	allow, err := os.ReadFile("testdata/leak-allowlist.txt")
	if err != nil {
		t.Fatal(err)
	}
	pkg := loadGoldenSchema(t)
	pageEdit(&pkg, "unifi-native:dns:RecordPage", func(props map[string]pschema.PropertySpec, _ *[]string) {
		props["totalCount"] = pschema.PropertySpec{TypeSpec: pschema.TypeSpec{Type: "integer"}}
	})
	listed := append(append([]byte{}, allow...), []byte("\npage-envelope unifi-native:dns:listRecords\n")...)
	errs := strings.Join(LeakAllowlistErrors(pkg, listed, false), "\n")
	if !strings.Contains(errs, `rule page-envelope may not be allowlisted`) {
		t.Errorf("a page-envelope line is allowlisted: %s", errs)
	}
	for _, rule := range []string{RuleDiscOnly, RulePageEnvelope} {
		if AllowlistableRules[rule] {
			t.Errorf("%s is a fixed class, never allowlisted", rule)
		}
	}
}
