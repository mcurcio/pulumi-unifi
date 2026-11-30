package dispatch

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/common/resource/plugin"
	pulumirpc "github.com/pulumi/pulumi/sdk/v3/proto/go"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/engine"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/internal/fakectl"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/provider"
)

// transcriptSite is the site the transcripts are taken on: an id, so the one
// resolver makes no call (a name is resolved once, at Configure, either way).
const transcriptSite = "5f8a0c3e-0000-4000-8000-00000000a001"

func artifact(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "cmd", "pulumi-resource-unifi", name))
	if os.IsNotExist(err) {
		t.Skipf("generated artifact %s not found (run `make build` first)", name)
	}
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestFunctionWireTranscripts (docs/design/contract-first.md §8 step 3): every
// function the engine serves sends exactly the requests the framework sent
// for it (method, path and query, in order: an object's GET, a collection's
// first page then its offset/limit pages), on the same fake controller, and
// answers what the framework answered for every field its result declares
// (each controller-sent secret now marked secret; undeclared wire fields are
// no longer results).
//
// The framework is the reference: it is built from the generated files with
// each engine-served function given back its read path in the CRUD map, as
// it was before the step.
func TestFunctionWireTranscripts(t *testing.T) {
	schema, doc, meta, surf := artifact(t, "schema.json"), artifact(t, "openapi_generated.yml"),
		artifact(t, "metadata.json"), artifact(t, "surface.json")
	s, err := engine.ParseSurface(surf)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Functions) == 0 {
		t.Skip("no engine-served functions in surface.json")
	}
	var md map[string]any
	if err := json.Unmarshal(meta, &md); err != nil {
		t.Fatal(err)
	}
	crud := md["crudMap"].(map[string]any)
	for _, fn := range s.Functions {
		if crud[fn.Token] != nil {
			t.Errorf("%s is in the framework's CRUD map and in the surface", fn.Token)
		}
		crud[fn.Token] = map[string]any{"r": fn.Path}
	}
	refMeta, err := json.Marshal(md)
	if err != nil {
		t.Fatal(err)
	}

	srv := fakectl.NewReads("transcript-key")
	defer srv.Close()
	args := map[string]map[string]any{}
	for i, fn := range s.Functions {
		id := fmt.Sprintf("id-%02d", i)
		path := strings.ReplaceAll(fn.Path, "{siteId}", transcriptSite)
		if fn.List {
			items := fn.Result.Fields["data"]
			if items == nil || items.Items == nil {
				t.Fatalf("%s: a list's result has no data", fn.Token)
			}
			var rows []any
			for r := 0; r < 30; r++ { // more than the first page (25)
				rows = append(rows, sample(items.Items, r, fmt.Sprintf("%s-%02d", id, r)))
			}
			srv.PutCollection(path, rows)
			args[fn.Token] = map[string]any{}
			continue
		}
		obj := sample(fn.Result, 0, id).(map[string]any)
		if v := fn.Variant; v != nil {
			obj[v.Field] = v.Value
		}
		if fn.HasID() {
			path = regexp.MustCompile(`\{[^}]+\}`).ReplaceAllString(path, id)
			args[fn.Token] = map[string]any{"id": id}
		} else {
			args[fn.Token] = map[string]any{}
		}
		srv.PutObject(path, obj)
	}

	ctx := context.Background()
	cfg := &pulumirpc.ConfigureRequest{Variables: map[string]string{
		"unifi:config:apiKey": "transcript-key", "unifi:config:apiHost": srv.Host(),
		"unifi:config:siteId": transcriptSite, "unifi:config:allowInsecure": "true"}}
	fw, err := provider.New("unifi", "0.0.0-test", schema, doc, refMeta)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Configure(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	d, err := NewDispatcher(fw, "unifi", schema, surf)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Configure(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	srv.Requests()

	call := func(server pulumirpc.ResourceProviderServer, fn *engine.Function) (resource.PropertyMap, []string) {
		t.Helper()
		resp, err := server.Invoke(ctx, &pulumirpc.InvokeRequest{Tok: fn.Token, Args: mustStruct(t, args[fn.Token])})
		if err != nil {
			t.Fatalf("%s: %v", fn.Token, err)
		}
		out, err := plugin.UnmarshalProperties(resp.GetReturn(), marshalOpts)
		if err != nil {
			t.Fatal(err)
		}
		var lines []string
		for _, r := range srv.Requests() {
			q, _ := url.ParseQuery(r.Query)
			lines = append(lines, r.Method+" "+r.Path+" "+q.Encode())
		}
		return out, lines
	}
	frozen := map[string]any{}
	for _, fn := range s.Functions {
		t.Run(fn.Token, func(t *testing.T) {
			want, wantWire := call(fw, fn)
			got, gotWire := call(d, fn)
			frozen[fn.Token] = map[string]any{"wire": gotWire, "result": goldenValue(resource.NewObjectProperty(got))}
			if !reflect.DeepEqual(gotWire, wantWire) {
				t.Errorf("wire transcript:\n engine    %q\n framework %q", gotWire, wantWire)
			}
			if fn.List && len(gotWire) != 2 {
				t.Errorf("a list of 30 rows is two pages: %q", gotWire)
			}
			sameResult(t, fn.Result, resource.NewObjectProperty(want), resource.NewObjectProperty(got), "")
		})
	}
	checkGolden(t, "functions.json", frozen)
}

// goldenValue is a result as the frozen transcript holds it: plain JSON, a
// secret as {"secret": value}.
func goldenValue(v resource.PropertyValue) any {
	switch {
	case v.IsSecret():
		return map[string]any{"secret": goldenValue(v.SecretValue().Element)}
	case v.IsObject():
		o := map[string]any{}
		for k, e := range v.ObjectValue() {
			o[string(k)] = goldenValue(e)
		}
		return o
	case v.IsArray():
		a := []any{}
		for _, e := range v.ArrayValue() {
			a = append(a, goldenValue(e))
		}
		return a
	case v.IsNull():
		return nil
	default:
		return v.V
	}
}

// sample is a wire value of a shape: every field set, union rows cycling
// through the variants, lists of two.
func sample(f *engine.Field, n int, id string) any {
	switch f.Type {
	case "object":
		o := map[string]any{}
		for _, w := range keysOf(f.Fields) {
			o[w] = sample(f.Fields[w], n, id+"."+w)
		}
		if _, ok := f.Fields["id"]; ok {
			o["id"] = id
		}
		return o
	case "array":
		return []any{sample(f.Items, n, id+".0"), sample(f.Items, n+1, id+".1")}
	case engine.TypeUnion:
		vals := keysOf(f.Variants)
		v := vals[n%len(vals)]
		o := sample(f.Variants[v], n, id).(map[string]any)
		o[f.Discriminator] = v
		return o
	case "int":
		return float64(n + 1)
	case "number":
		return float64(n) + 0.5
	case "bool":
		return n%2 == 0
	case "any":
		return map[string]any{"free": id}
	default:
		return "v-" + id
	}
}

// sameResult compares the engine's result with the framework's on every
// field the shape declares; the engine answers nothing else, and marks a
// secret field secret.
func sameResult(t *testing.T, f *engine.Field, want, got resource.PropertyValue, at string) {
	t.Helper()
	if f.Secret && !got.IsNull() && !got.IsSecret() {
		t.Errorf("%s: a secret field is not a secret result", at)
	}
	for got.IsSecret() {
		got = got.SecretValue().Element
	}
	switch {
	case f.Type == "object" && want.IsObject() && got.IsObject():
		w, g := want.ObjectValue(), got.ObjectValue()
		declared := map[resource.PropertyKey]*engine.Field{}
		for _, sf := range f.Fields {
			declared[resource.PropertyKey(sf.Property)] = sf
		}
		for _, k := range keysOf(g) {
			if declared[resource.PropertyKey(k)] == nil {
				t.Errorf("%s.%s: an undeclared result", at, k)
			}
		}
		for k, sf := range declared {
			wv, wok := w[k]
			gv, gok := g[k]
			if wok != gok {
				t.Errorf("%s.%s: framework has it %v, engine %v", at, k, wok, gok)
				continue
			}
			if wok {
				sameResult(t, sf, wv, gv, at+"."+string(k))
			}
		}
	case f.Type == "array" && want.IsArray() && got.IsArray():
		w, g := want.ArrayValue(), got.ArrayValue()
		if len(w) != len(g) {
			t.Errorf("%s: %d items, framework %d", at, len(g), len(w))
			return
		}
		for i := range w {
			sameResult(t, f.Items, w[i], g[i], fmt.Sprintf("%s[%d]", at, i))
		}
	case f.Type == engine.TypeUnion && want.IsObject():
		var prop resource.PropertyKey
		for _, v := range f.Variants {
			if d := v.Fields[f.Discriminator]; d != nil {
				prop = resource.PropertyKey(d.Property)
			}
		}
		if dv := want.ObjectValue()[prop]; dv.IsString() && f.Variants[dv.StringValue()] != nil {
			sameResult(t, f.Variants[dv.StringValue()], want, got, at)
			return
		}
		fallthrough
	default:
		if !reflect.DeepEqual(want.Mappable(), got.Mappable()) {
			t.Errorf("%s: engine %v, framework %v", at, got, want)
		}
	}
}

func keysOf[V any, K ~string](m map[K]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, string(k))
	}
	sort.Strings(out)
	return out
}
