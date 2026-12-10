package dispatch

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/common/resource/plugin"
	pulumirpc "github.com/pulumi/pulumi/sdk/v3/proto/go"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/controller"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/engine"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/internal/fakectl"
)

// transcriptSite is the site the transcripts are taken on: an id, so the one
// resolver makes no call (a name is resolved once, at Configure, either way).
const transcriptSite = "5f8a0c3e-0000-4000-8000-00000000a001"

func artifact(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "cmd", "pulumi-resource-unifi-native", name))
	if os.IsNotExist(err) {
		t.Skipf("generated artifact %s not found (run `make build` first)", name)
	}
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestFunctionWireTranscripts (docs/design/contract-first.md §8 steps 3 and
// 5): every function the engine serves sends exactly the requests of its
// frozen transcript (method, path and query, in order: an object's GET, a
// collection's first page then its offset/limit pages) on the fake
// controller, and answers its frozen result (every field its result
// declares, each controller-sent secret marked secret, no undeclared wire
// field). The transcripts were the framework's, recorded while it still
// served as the reference (golden_test.go).
func TestFunctionWireTranscripts(t *testing.T) {
	schema, surf := artifact(t, "schema.json"), artifact(t, "surface.json")
	s, err := engine.ParseSurface(surf)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Functions) == 0 {
		t.Skip("no engine-served functions in surface.json")
	}

	srv := fakectl.NewReads("transcript-key")
	defer srv.Close()
	args := map[string]map[string]any{}
	for i, fn := range s.Functions {
		id := fmt.Sprintf("id-%02d", i)
		path := strings.ReplaceAll(fn.Path, "{siteId}", transcriptSite)
		if fn.List {
			items := fn.Items()
			if items == nil || items.Items == nil {
				t.Fatalf("%s: a list's result has no items", fn.Token)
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
		"unifi-native:config:apiKey": "transcript-key", "unifi-native:config:apiHost": srv.Host(),
		"unifi-native:config:siteId": transcriptSite, "unifi-native:config:allowInsecure": "true"}}
	d, err := NewDispatcher("unifi-native", "0.0.0-test", schema, surf)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Configure(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	srv.Requests()

	frozen := map[string]any{}
	for _, fn := range s.Functions {
		t.Run(fn.Token, func(t *testing.T) {
			resp, err := d.Invoke(ctx, &pulumirpc.InvokeRequest{Tok: fn.Token, Args: mustStruct(t, args[fn.Token])})
			if err != nil {
				t.Fatalf("%s: %v", fn.Token, err)
			}
			got, err := plugin.UnmarshalProperties(resp.GetReturn(), marshalOpts)
			if err != nil {
				t.Fatal(err)
			}
			var wire []string
			for _, r := range srv.Requests() {
				q, _ := url.ParseQuery(r.Query)
				wire = append(wire, r.Method+" "+r.Path+" "+q.Encode())
				// Not frozen: the version moves with every release.
				if r.UserAgent != controller.UserAgent() {
					t.Errorf("%s %s: User-Agent %q, want %q", r.Method, r.Path, r.UserAgent, controller.UserAgent())
				}
			}
			if fn.List && len(wire) != 2 {
				t.Errorf("a list of 30 rows is two pages: %q", wire)
			}
			declaredOnly(t, fn.Result, resource.NewObjectProperty(got), "")
			frozen[fn.Token] = map[string]any{"wire": wire, "result": goldenValue(resource.NewObjectProperty(got))}
		})
	}
	checkGolden(t, "functions.json", frozen)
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

// declaredOnly checks a result against its shape: no field it does not
// declare, and a secret field marked secret.
func declaredOnly(t *testing.T, f *engine.Field, got resource.PropertyValue, at string) {
	t.Helper()
	if f.Secret && !got.IsNull() && !got.IsSecret() {
		t.Errorf("%s: a secret field is not a secret result", at)
	}
	for got.IsSecret() {
		got = got.SecretValue().Element
	}
	switch {
	case f.Type == "object" && got.IsObject():
		declared := map[resource.PropertyKey]*engine.Field{}
		for _, sf := range f.Fields {
			declared[resource.PropertyKey(sf.Property)] = sf
		}
		for _, k := range keysOf(got.ObjectValue()) {
			sf := declared[resource.PropertyKey(k)]
			if sf == nil {
				t.Errorf("%s.%s: an undeclared result", at, k)
				continue
			}
			declaredOnly(t, sf, got.ObjectValue()[resource.PropertyKey(k)], at+"."+k)
		}
	case f.Type == "array" && got.IsArray():
		for i, e := range got.ArrayValue() {
			declaredOnly(t, f.Items, e, fmt.Sprintf("%s[%d]", at, i))
		}
	case f.Type == engine.TypeUnion && got.IsObject():
		var prop resource.PropertyKey
		for _, v := range f.Variants {
			if d := v.Fields[f.Discriminator]; d != nil {
				prop = resource.PropertyKey(d.Property)
			}
		}
		if dv := got.ObjectValue()[prop]; dv.IsString() && f.Variants[dv.StringValue()] != nil {
			declaredOnly(t, f.Variants[dv.StringValue()], got, at)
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
