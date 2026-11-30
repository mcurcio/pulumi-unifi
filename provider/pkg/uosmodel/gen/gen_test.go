package gen

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	pschema "github.com/pulumi/pulumi/pkg/v3/codegen/schema"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/contract"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/engine"
	officialgen "github.com/mcurcio/pulumi-unifi/provider/pkg/gen"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/kind"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/uos"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/uosmodel"
)

// pinnedSpec is the pinned spec's bytes.
func pinnedSpec(t *testing.T) []byte {
	t.Helper()
	p, err := uos.FindRepoFile("openapi/" + officialgen.SpecFileName())
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// loadContract is the committed contract.
func loadContract(t *testing.T) *contract.Package {
	t.Helper()
	cp, err := uos.FindRepoFile("contract/provider.yaml")
	if err != nil {
		t.Fatal(err)
	}
	p, err := contract.Load(filepath.Dir(filepath.Dir(cp)))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// golden is the base the model kinds are merged into: the one schema the
// contract emits (with the descriptions it borrows from the pinned spec).
func golden(t *testing.T) []byte {
	t.Helper()
	p := loadContract(t)
	docs, err := p.ResolveDocs(pinnedSpec(t))
	if err != nil {
		t.Fatal(err)
	}
	out, err := p.Emit(docs)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func raw(s string) json.RawMessage { return json.RawMessage(s) }

// The synthetic kinds have no kinds.yaml description; the real ones must.
func init() {
	real := describeResource
	describeResource = func(o *uosmodel.Overrides, tok string) (string, bool) {
		if d, ok := real(o, tok); ok {
			return d, true
		}
		switch tok {
		case "Widget", "Gadget", "Crew", "SettingTick", "Rule6", "Thing", "AclRuleIpv6":
			return "A synthetic " + tok + ".", true
		}
		return "", false
	}
}

// synthModel is a small model with self-written names (no Ubiquiti text).
func synthModel() *kind.Model {
	str := func(req bool) *kind.Field {
		return &kind.Field{Type: kind.TypeString, Required: req, Source: kind.SourceBytecode}
	}
	return &kind.Model{
		Source: kind.Source{UOSVersion: "0.0.1", NetworkVersion: "0.0.0-test"},
		Kinds: []*kind.Kind{
			{
				Name: "widgets", API: kind.APIV2, Collection: "widgets", ItemPath: "widgets/{id}", CreatePath: "widgets",
				Verbs: "CRUD", ListGet: true, ItemGet: true, IDField: "_id", Envelope: kind.EnvelopeBare,
				Fields: map[string]*kind.Field{
					"_id":        {Type: kind.TypeString, Source: kind.SourceBytecode},
					"label":      {Type: kind.TypeString, Source: kind.SourceBytecode},
					"rate_kbps":  {Type: kind.TypeInt, Source: kind.SourceBytecode, Constraints: &kind.Constraints{Min: ptr(0.0)}},
					"mode":       {Type: kind.TypeEnum, Enum: []string{"ON", "OFF"}, Required: true, Default: raw(`"ON"`), Source: kind.SourceBytecode},
					"wifi_psk":   {Type: kind.TypeString, Secret: true, Source: kind.SourceBytecode},
					"created_at": {Type: kind.TypeDateTime, ReadOnly: true, Source: kind.SourceBytecode},
					"origin":     {Type: kind.TypeString, Optional: true, Source: kind.SourceBytecode},
					"tags":       {Type: kind.TypeArray, Items: &kind.Field{Type: kind.TypeString}, Constraints: &kind.Constraints{Size: &kind.Range{Max: ptr(int64(4))}}, Source: kind.SourceBytecode},
					"target": {Type: kind.TypeObject, Required: true, Source: kind.SourceBytecode,
						Fields: map[string]*kind.Field{"by": {Type: kind.TypeEnum, Enum: []string{"ALL", "IP"}, Required: true, Default: raw(`"ALL"`), Source: kind.SourceBytecode}},
						Polymorph: &kind.Polymorph{Prop: "by", Variants: map[string]map[string]*kind.Field{
							"ALL": {},
							"IP":  {"ips": {Type: kind.TypeArray, Items: &kind.Field{Type: kind.TypeString}, Required: true, Source: kind.SourceBytecode}},
						}}},
				},
			},
			{
				Name: "gadgets", API: kind.APIV2, Collection: "gadget", ItemPath: "gadget/{id}", CreatePath: "gadget",
				Verbs: "CRUD", ItemGet: true, IDField: "id", Envelope: kind.EnvelopeBare,
				Fields: map[string]*kind.Field{"id": str(false), "name": str(true), "members": {Type: kind.TypeArray, Items: str(false), Source: kind.SourceBytecode}},
			},
			{Name: "twins", API: kind.APIV2, Collection: "twins", ItemPath: "twins/{id}", Verbs: "CRUD", ListGet: true, ItemGet: true, IDField: "_id",
				Envelope: kind.EnvelopeBare, Fields: map[string]*kind.Field{"name": str(true)}},
			{Name: "readonly", API: kind.APIV2, Collection: "readonly", ItemPath: "readonly/{id}", Verbs: "-R--", ListGet: true, ItemGet: true, IDField: "_id",
				Envelope: kind.EnvelopeBare, Fields: map[string]*kind.Field{"name": str(true)}},
			{Name: "urnish", API: kind.APIV2, Collection: "urnish", ItemPath: "urnish/{id}", Verbs: "CRUD", ListGet: true, ItemGet: true, IDField: "_id",
				Envelope: kind.EnvelopeBare, Fields: map[string]*kind.Field{"name": str(true), "urn": str(false)}},
		},
	}
}

func ptr[T any](v T) *T { return &v }

const synthYAML = `version: 1
expose:
  - {kind: widgets, token: Widget, naturalKey: [label], source: "test"}
  - {kind: gadgets, token: Gadget, naturalKey: [name], source: "test"}
officialTwins:
  - {kind: twins, official: ["resource:unifi:sites/v1:FirewallZone"], source: "test"}
listPath:
  - {kind: gadgets, path: gadgets-all, source: "test"}
defaults:
  - {kind: widgets, field: rate_kbps, value: 0, source: "test"}
createOnly:
  - {kind: widgets, fields: [label], source: "test"}
rename:
  - {kind: urnish, field: urn, property: urnName, source: "test"}
`

func synthOverrides(t *testing.T, extra string) *uosmodel.Overrides {
	t.Helper()
	o, err := uosmodel.Parse([]byte(synthYAML + extra))
	if err != nil {
		t.Fatal(err)
	}
	return o
}

// There is no build without the model (docs/design/public-surface.md §7.5).
func TestGenerateRequiresModel(t *testing.T) {
	o, err := uosmodel.Load()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Generate(nil, o, golden(t)); err == nil || !strings.Contains(err.Error(), "model is required") {
		t.Fatalf("Generate without a model: %v", err)
	}
}

func TestGenerateSynthetic(t *testing.T) {
	g := golden(t)
	out, err := Generate(synthModel(), synthOverrides(t, ""), g)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(out.Tokens, ",") != "resource:unifi:network:Gadget,resource:unifi:network:Widget" {
		t.Errorf("tokens %v", out.Tokens)
	}
	if err := Lint(g, out.Schema, out.Surface); err != nil {
		t.Fatal(err)
	}
	var spec pschema.PackageSpec
	if err := json.Unmarshal(out.Schema, &spec); err != nil {
		t.Fatal(err)
	}
	w := spec.Resources["unifi:network:Widget"]
	if _, ok := w.InputProperties["id"]; ok {
		t.Error("the id field is the resource id, not a property")
	}
	if _, ok := w.InputProperties["createdAt"]; ok {
		t.Error("read-only fields are outputs only")
	}
	if _, ok := w.Properties["createdAt"]; !ok {
		t.Error("read-only fields are outputs")
	}
	if !w.InputProperties["wifiPsk"].Secret {
		t.Error("secret not flagged")
	}
	if !w.InputProperties["label"].ReplaceOnChanges {
		t.Error("createOnly must be replaceOnChanges")
	}
	// mode has a default (not required); target is required; label is the
	// natural key (required).
	if got := strings.Join(w.RequiredInputs, ","); got != "label,target" {
		t.Errorf("required inputs %s", got)
	}
	tt, ok := spec.Types["unifi:network:WidgetTarget"]
	if !ok {
		t.Fatal("nested object type missing")
	}
	if _, ok := tt.Properties["ips"]; !ok || len(tt.Required) != 0 {
		t.Errorf("variant fields are flattened and optional: %+v", tt)
	}
	if _, ok := spec.Config.Variables["networkBaseUrl"]; ok || len(spec.Config.Variables) != 4 {
		t.Errorf("the model kinds add no config key (one connection model): %v", spec.Config.Variables)
	}
	s, err := engine.ParseSurface(out.Surface)
	if err != nil {
		t.Fatal(err)
	}
	gk := s.Find("unifi:network:Gadget")
	if gk.ListPath != "gadgets-all" || !gk.ListGet || gk.IDField != "id" {
		t.Errorf("gadget kind %+v", gk)
	}
	wk := s.Find("unifi:network:Widget")
	if string(wk.Fields["rate_kbps"].Default) != "0" || !wk.Fields["origin"].Nullable || wk.Fields["tags"].Constraints.MaxItems == nil {
		t.Errorf("widget facts %+v %+v", wk.Fields["rate_kbps"], wk.Fields["origin"])
	}
	// Deterministic.
	again, _ := Generate(synthModel(), synthOverrides(t, ""), g)
	if !bytes.Equal(again.Schema, out.Schema) || !bytes.Equal(again.Surface, out.Surface) {
		t.Error("two runs differ")
	}
}

func TestGenerateRejects(t *testing.T) {
	g := golden(t)
	cases := map[string]string{
		"twin":     "  - {kind: twins, token: Twin, naturalKey: [name], source: t}\n",
		"verbs":    "  - {kind: readonly, token: Ro, naturalKey: [name], source: t}\n",
		"official": "  - {kind: readonly, token: Ro, naturalKey: [nope], source: t}\n",
	}
	wants := map[string]string{"twin": "official", "verbs": "verbs", "official": "nope"}
	for name, entry := range cases {
		y := strings.Replace(synthYAML, "officialTwins:", entry+"officialTwins:", 1)
		o, err := uosmodel.Parse([]byte(y))
		if err == nil {
			_, err = Generate(synthModel(), o, g)
		}
		if err == nil || !strings.Contains(err.Error(), wants[name]) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	// A field named like a reserved property needs a rename.
	m := synthModel()
	m.Find("v2", "gadgets").Fields["urn"] = &kind.Field{Type: kind.TypeString, Source: kind.SourceBytecode}
	if _, err := Generate(m, synthOverrides(t, ""), g); err == nil || !strings.Contains(err.Error(), "reserved") {
		t.Errorf("reserved: %v", err)
	}
	// A body-level polymorph needs an opt-in.
	m = synthModel()
	m.Find("v2", "gadgets").Polymorph = &kind.Polymorph{Prop: "name", Variants: map[string]map[string]*kind.Field{}}
	if _, err := Generate(m, synthOverrides(t, ""), g); err == nil || !strings.Contains(err.Error(), "polymorphic") {
		t.Errorf("polymorph: %v", err)
	}
}

func TestLowerCamel(t *testing.T) {
	for in, want := range map[string]string{"download_limit_kbps": "downloadLimitKbps", "name": "name", "for_wlanconf": "forWlanconf", "a-b": "aB"} {
		if got := lowerCamel(in); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

// TestFieldShape is docs/design/public-surface.md §6.2 as gen output: a
// hidden field is no property (but stays in the kind, so a PUT body still
// treats it as modelled), an outputOnly field is an output only, a closed
// value set is an enum type, and a renamed field keeps its default name
// readable from state.
func TestFieldShape(t *testing.T) {
	g := golden(t)
	o := synthOverrides(t, `hidden:
  - {kind: widgets, fields: [created_at, origin], source: "test"}
outputOnly:
  - {kind: widgets, fields: [wifi_psk], source: "test"}
`)
	o.Rename = append(o.Rename, uosmodel.Rename{Ref: uosmodel.Ref{Kind: "widgets"}, Field: "rate_kbps", Property: "downloadLimitKbps", Source: "test"})
	out, err := Generate(synthModel(), o, g)
	if err != nil {
		t.Fatal(err)
	}
	if err := Lint(g, out.Schema, out.Surface); err != nil {
		t.Fatal(err)
	}
	var spec pschema.PackageSpec
	if err := json.Unmarshal(out.Schema, &spec); err != nil {
		t.Fatal(err)
	}
	w := spec.Resources["unifi:network:Widget"]
	for _, p := range []string{"createdAt", "origin"} {
		if _, ok := w.Properties[p]; ok {
			t.Errorf("hidden %s is an output", p)
		}
		if _, ok := w.InputProperties[p]; ok {
			t.Errorf("hidden %s is an input", p)
		}
	}
	if _, ok := w.InputProperties["wifiPsk"]; ok {
		t.Error("outputOnly wifiPsk is an input")
	}
	if _, ok := w.Properties["wifiPsk"]; !ok {
		t.Error("outputOnly wifiPsk is not an output")
	}
	if ref := w.InputProperties["mode"].Ref; ref != "#/types/unifi:network:WidgetMode" {
		t.Errorf("mode is %q, want the enum type", ref)
	} else if et := spec.Types["unifi:network:WidgetMode"]; len(et.Enum) != 2 || et.Type != "string" {
		t.Errorf("enum type %+v", et)
	}
	if strings.Contains(w.InputProperties["mode"].Description, "One of") {
		t.Errorf("an enum type restates its values: %q", w.InputProperties["mode"].Description)
	}
	if _, ok := w.InputProperties["downloadLimitKbps"]; !ok {
		t.Error("rename not applied")
	}
	s, err := engine.ParseSurface(out.Surface)
	if err != nil {
		t.Fatal(err)
	}
	wk := s.Find("unifi:network:Widget")
	if f := wk.Fields["created_at"]; f == nil || !f.Hidden || !f.ReadOnly {
		t.Errorf("hidden created_at in the kind: %+v", f)
	}
	if f := wk.Fields["rate_kbps"]; strings.Join(f.Legacy, ",") != "rateKbps" {
		t.Errorf("rate_kbps legacy names %v, want [rateKbps]", f.Legacy)
	}
	// A hidden field cannot be required: it is never an input.
	bad := synthOverrides(t, "hidden:\n  - {kind: widgets, fields: [label], source: \"test\"}\n")
	if _, err := Generate(synthModel(), bad, g); err == nil || !strings.Contains(err.Error(), "hidden but required") {
		t.Errorf("hidden natural key: %v", err)
	}
}
