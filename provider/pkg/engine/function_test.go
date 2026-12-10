package engine_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/engine"
)

// reads is a stub binding that serves function reads from memory.
type reads struct {
	engine.Binding
	objs  map[string]map[string]any // by path with the site and id filled in
	lists map[string][]any          // a collection's rows, by path with the site filled in
	log   []string
}

func (r *reads) SiteID(_ context.Context, site string) (string, error) { return "uuid-" + site, nil }

func fill(path, site, id string) string {
	p := strings.ReplaceAll(path, "{siteId}", site)
	if i := strings.Index(p, "{"); i >= 0 {
		p = p[:i] + id + p[strings.Index(p, "}")+1:]
	}
	return p
}

func (r *reads) Read(_ context.Context, _ *engine.Function, path, site, id string) (map[string]any, bool, error) {
	p := fill(path, site, id)
	r.log = append(r.log, "read "+p)
	if strings.Contains(id, ".") {
		// The console refuses a name where an id goes.
		return nil, false, fmt.Errorf("%w: HTTP 400: bad id", engine.ErrRefusedID)
	}
	o, ok := r.objs[p]
	return o, ok, nil
}

func (r *reads) ReadAll(_ context.Context, _ *engine.Function, path, site string) ([]any, error) {
	p := fill(path, site, "")
	r.log = append(r.log, "list "+p)
	if rows, ok := r.lists[p]; ok {
		return rows, nil
	}
	return nil, errors.New("HTTP 404: no route")
}

var recordShape = &engine.Field{Type: "object", Fields: map[string]*engine.Field{
	"id":      {Property: "id", Type: "string"},
	"type":    {Property: "type", Type: "string"},
	"domain":  {Property: "domain", Type: "string"},
	"key":     {Property: "key", Type: "string", Secret: true},
	"freqGHz": {Property: "freqGhz", Type: "number"},
}}

func fnEngine(r *reads) *engine.Engine {
	return &engine.Engine{Surface: &engine.Surface{}, Site: func() string { return "default" },
		Bindings: map[string]engine.Binding{engine.APIOfficial: r}}
}

// TestInvokeGetter (contract-first.md §5.1): a getter reads its object by
// id, through the result shape (declared fields only, by public name,
// secrets marked secret); another variant's object and an unknown id are not
// found; the natural key finds the object in its collection.
func TestInvokeGetter(t *testing.T) {
	ctx := context.Background()
	a := map[string]any{"id": "r1", "type": "A", "domain": "a.example", "key": "s3cret", "freqGHz": 2.4, "extra": "x"}
	c := map[string]any{"id": "r2", "type": "CNAME", "domain": "c.example"}
	r := &reads{objs: map[string]map[string]any{"/s/uuid-default/r/r1": a, "/s/uuid-default/r/r2": c,
		"/s/uuid-other/r/r1": a},
		lists: map[string][]any{"/s/uuid-default/r": {a, c}}}
	e := fnEngine(r)
	fn := &engine.Function{Token: "unifi-native:dns:getARecord", API: engine.APIOfficial, Path: "/s/{siteId}/r/{policyId}",
		SiteScoped: true, Variant: &engine.Variant{Field: "type", Value: "A"}, NaturalKey: []string{"domain"},
		ListPath: "/s/{siteId}/r", Result: recordShape}
	for _, id := range []string{"r1", "official:r1", "a.example"} {
		out, err := e.Invoke(ctx, fn, resource.PropertyMap{"id": resource.NewStringProperty(id)})
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		if out["id"].StringValue() != "r1" || out["domain"].StringValue() != "a.example" || out["freqGhz"].NumberValue() != 2.4 {
			t.Errorf("%s: %v", id, out)
		}
		if !out["key"].IsSecret() {
			t.Errorf("%s: a secret field is a secret result: %v", id, out["key"])
		}
		if _, ok := out["extra"]; ok {
			t.Errorf("%s: an undeclared field is no result: %v", id, out)
		}
	}
	if out, err := e.Invoke(ctx, fn, resource.PropertyMap{"id": resource.NewStringProperty("r1"),
		"siteId": resource.NewStringProperty("other")}); err != nil || out["id"].StringValue() != "r1" {
		t.Errorf("siteId scopes the read: %v %v", out, err)
	}
	if r.log[len(r.log)-1] != "read /s/uuid-other/r/r1" {
		t.Errorf("siteId scopes the read: %v", r.log)
	}
	for _, id := range []string{"r2", "c.example", "nope"} {
		_, err := e.Invoke(ctx, fn, resource.PropertyMap{"id": resource.NewStringProperty(id)})
		if !errors.Is(err, engine.ErrNotFound) || !strings.Contains(err.Error(), id) {
			t.Errorf("%s: want not found, got %v", id, err)
		}
	}
	// Without a natural key, the console's refusal is the error.
	noKey := *fn
	noKey.NaturalKey, noKey.ListPath = nil, ""
	if _, err := e.Invoke(ctx, &noKey, resource.PropertyMap{"id": resource.NewStringProperty("a.example")}); !errors.Is(err, engine.ErrRefusedID) ||
		!strings.Contains(err.Error(), "HTTP 400") {
		t.Errorf("a refused id without a natural key: %v", err)
	}
	if _, err := e.Invoke(ctx, fn, resource.PropertyMap{}); err == nil || !strings.Contains(err.Error(), "id is required") {
		t.Errorf("no id: %v", err)
	}
	r.log = nil
	if _, err := e.Invoke(ctx, fn, resource.PropertyMap{"id": resource.NewStringProperty("r1")}); err != nil || len(r.log) != 1 {
		t.Errorf("a found id is one read: %v %v", r.log, err)
	}
}

// TestInvokeList: a list reads the collection whole and types every row,
// a union row as the variant its discriminator selects.
func TestInvokeList(t *testing.T) {
	ctx := context.Background()
	row := func(id, typ string) map[string]any {
		return map[string]any{"id": id, "type": typ, "domain": id + ".example", "key": "k", "mx": 10.0}
	}
	r := &reads{lists: map[string][]any{"/s/uuid-default/r": {row("a", "A"), row("m", "MX"), row("z", "OTHER")},
		"/s/uuid-empty/r": nil}}
	e := fnEngine(r)
	aShape := &engine.Field{Type: "object", Fields: map[string]*engine.Field{"id": {Property: "id", Type: "string"},
		"type": {Property: "type", Type: "string"}, "key": {Property: "key", Type: "string", Secret: true}}}
	mxShape := &engine.Field{Type: "object", Fields: map[string]*engine.Field{"id": {Property: "id", Type: "string"},
		"type": {Property: "type", Type: "string"}, "mx": {Property: "priority", Type: "int"}}}
	fn := &engine.Function{Token: "unifi-native:dns:listRecords", API: engine.APIOfficial, Path: "/s/{siteId}/r", List: true,
		SiteScoped: true, Result: &engine.Field{Type: "object", Fields: map[string]*engine.Field{
			"items": {Wire: "items", Property: "items", Type: "array", Items: &engine.Field{Type: engine.TypeUnion,
				Discriminator: "type", Variants: map[string]*engine.Field{"A": aShape, "MX": mxShape}}},
		}}}
	out, err := e.Invoke(ctx, fn, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 {
		t.Errorf("a list's result is its items only: %v", out)
	}
	rows := out["items"].ArrayValue()
	if len(rows) != 3 {
		t.Fatalf("rows: %v", rows)
	}
	// An empty collection is an empty list, not a missing one.
	empty, err := e.Invoke(ctx, fn, resource.PropertyMap{"siteId": resource.NewStringProperty("empty")})
	if err != nil || !empty["items"].IsArray() || len(empty["items"].ArrayValue()) != 0 {
		t.Errorf("an empty list: %v %v", empty, err)
	}
	a, m, z := rows[0].ObjectValue(), rows[1].ObjectValue(), rows[2].ObjectValue()
	if !a["key"].IsSecret() || a["domain"].HasValue() {
		t.Errorf("an A row: %v", a)
	}
	if m["priority"].NumberValue() != 10 || m["key"].HasValue() {
		t.Errorf("an MX row: %v", m)
	}
	if z["domain"].StringValue() != "z.example" {
		t.Errorf("a row no variant claims is kept as it is: %v", z)
	}
}

// TestParseSurfaceChecksFunctions: the surface's function facts are checked.
func TestParseSurfaceChecksFunctions(t *testing.T) {
	for name, raw := range map[string]string{
		"no api":           `{"functions":[{"token":"t","path":"/x","result":{"type":"object"}}]}`,
		"no result":        `{"functions":[{"token":"t","api":"official","path":"/x"}]}`,
		"site not in path": `{"functions":[{"token":"t","api":"official","path":"/x","siteScoped":true,"result":{"type":"object"}}]}`,
		"list by id":       `{"functions":[{"token":"t","api":"official","path":"/x/{id}","list":true,"result":{"type":"object"}}]}`,
		"key of a list":    `{"functions":[{"token":"t","api":"official","path":"/x","list":true,"naturalKey":["name"],"listPath":"/x","result":{"type":"object"}}]}`,
		"list of no items": `{"functions":[{"token":"t","api":"official","path":"/x","list":true,"result":{"type":"object"}}]}`,
		"a page, not items": `{"functions":[{"token":"t","api":"official","path":"/x","list":true,"result":{"type":"object","fields":` +
			`{"items":{"type":"array","items":{"type":"string"}},"count":{"type":"int"}}}}]}`,
		"items not a list": `{"functions":[{"token":"t","api":"official","path":"/x","list":true,"result":{"type":"object","fields":` +
			`{"items":{"type":"string"}}}}]}`,
		"empty union": `{"functions":[{"token":"t","api":"official","path":"/x","result":{"type":"object","fields":` +
			`{"u":{"type":"union"}}}}]}`,
	} {
		if _, err := engine.ParseSurface([]byte(raw)); err == nil {
			t.Errorf("%s: parsed", name)
		}
	}
	s, err := engine.ParseSurface([]byte(`{"functions":[{"token":"t","api":"official","path":"/s/{siteId}/x/{xId}",` +
		`"siteScoped":true,"result":{"type":"object","fields":{"n":{"property":"n","type":"string"}}}}]}`))
	if err != nil || s.FindFunction("t") == nil || !s.FindFunction("t").HasID() || s.FindFunction("t").Result.Fields["n"].Wire != "n" {
		t.Errorf("a good function: %v %v", s, err)
	}
}
