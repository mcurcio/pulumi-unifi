package engine

// The engine-served functions (docs/design/contract-first.md §5.1, step 3):
// every function that is not an engine kind's getter (get.go) is a Function
// of the surface, a pure read the engine serves through the binding of its
// API. A function reads one object (a getter, by id or natural key, or a
// document such as the application's info) or a whole collection (a list,
// every page, answered as its items: a list's result holds one field, the
// list of every row, and nothing of how the console pages it). Its result is
// typed by the contract: Result is the shape the
// wire answer is read through (fields by wire name, each with its public
// property name and secrecy; a union by its discriminator), so a result holds
// exactly the fields the schema declares, each controller-sent secret marked
// secret, and each union member is the variant its discriminator selects.

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
)

// Function is one engine-served function.
type Function struct {
	Token string `json:"token"`
	API   string `json:"api"` // the binding that serves it
	// Path is the read's path relative to the API's root: "{siteId}" is the
	// call's site, any other "{...}" parameter the id.
	Path string `json:"path"`
	// List: Path is a collection, read whole (every page), and Result holds
	// one field, the list of its rows (Items); else one object.
	List bool `json:"list,omitempty"`
	// SiteScoped: Path names a site (the call's siteId, else the provider's).
	SiteScoped bool `json:"siteScoped,omitempty"`
	// Variant pins a getter's discriminator (a variant getter reads one wire
	// collection that holds every variant): another variant's object is not
	// found.
	Variant *Variant `json:"variant,omitempty"`
	// NaturalKey lists the wire paths a getter's id may name instead of the
	// object's id (rule 3); ListPath is the collection they are matched in.
	NaturalKey []string `json:"naturalKey,omitempty"`
	ListPath   string   `json:"listPath,omitempty"`
	// Result is the result's shape: an object field.
	Result *Field `json:"result"`
}

// The shape types a function result uses beyond the model types.
const (
	// TypeUnion is a union of object variants (Field.Variants), told apart by
	// the wire field Field.Discriminator.
	TypeUnion = "union"
)

// HasID says whether the function reads one object by an id.
func (f *Function) HasID() bool { return !f.List && pathHasID(f.Path) }

// pathHasID says whether a path has a parameter beyond the site.
func pathHasID(path string) bool {
	return strings.Contains(strings.ReplaceAll(path, "{siteId}", ""), "{")
}

// ErrRefusedID is a binding's outcome for a read the console refuses for its
// id (an id of the wrong form, such as a name where an id goes): a getter
// with a natural key then looks the id up as that key. The error keeps the
// console's own message.
var ErrRefusedID = errors.New("the console refuses the id")

// Reader is the binding side of the engine-served functions: the reads of an
// API. A binding that serves functions implements it beside Binding.
type Reader interface {
	// Read reads the one object at path (relative to the API's root), with
	// "{siteId}" the site's id and any other parameter the id. found is false
	// when the console has no such object; a refusal of the request that may
	// be about the id is an error that Is ErrRefusedID.
	Read(ctx context.Context, fn *Function, path, siteID, id string) (obj map[string]any, found bool, err error)
	// ReadAll reads the collection at path whole: every row of every page,
	// in the console's order. How the console pages a collection is the
	// binding's; the engine never sees a page.
	ReadAll(ctx context.Context, fn *Function, path, siteID string) ([]any, error)
}

// FindFunction returns the engine-served function with this token, or nil.
func (s *Surface) FindFunction(token string) *Function {
	for _, f := range s.Functions {
		if f.Token == token {
			return f
		}
	}
	return nil
}

// FunctionTokens lists the engine-served functions' tokens, sorted.
func (s *Surface) FunctionTokens() []string {
	out := make([]string, 0, len(s.Functions))
	for _, f := range s.Functions {
		out = append(out, f.Token)
	}
	sort.Strings(out)
	return out
}

// checkFunction checks the facts the engine relies on.
func checkFunction(f *Function) error {
	switch f.API {
	case APIOfficial, APIV2, APIClassic:
	default:
		return fmt.Errorf("%s has api %q (want %s, %s or %s)", f.Token, f.API, APIOfficial, APIV2, APIClassic)
	}
	if f.Path == "" || f.Result == nil || f.Result.Type != "object" {
		return fmt.Errorf("%s has no path or no object result", f.Token)
	}
	if f.SiteScoped != strings.Contains(f.Path, "{siteId}") {
		return fmt.Errorf("%s: siteScoped must be whether its path names the site", f.Token)
	}
	if f.List && pathHasID(f.Path) {
		return fmt.Errorf("%s: a list reads no id", f.Token)
	}
	if (len(f.NaturalKey) > 0) != (f.ListPath != "") || len(f.NaturalKey) > 0 && !f.HasID() {
		return fmt.Errorf("%s: a natural key needs a getter by id and the collection it is matched in", f.Token)
	}
	if f.Variant != nil && (f.Variant.Field == "" || f.Variant.Value == "" || f.List) {
		return fmt.Errorf("%s variant %+v is incomplete or on a list", f.Token, *f.Variant)
	}
	if f.List && f.Items() == nil {
		return fmt.Errorf("%s: a list's result holds exactly one field, the list of its items", f.Token)
	}
	return checkShape(f.Token, f.Result)
}

// Items is a list's one result field, the list of its rows; nil when the
// function is not a list or its result is not that one list field.
func (f *Function) Items() *Field {
	if !f.List || f.Result == nil || len(f.Result.Fields) != 1 {
		return nil
	}
	for _, it := range f.Result.Fields {
		if it.Type == "array" {
			return it
		}
	}
	return nil
}

func checkShape(token string, f *Field) error {
	switch f.Type {
	case "object":
		for _, w := range sortedKeys(f.Fields) {
			if err := checkShape(token, f.Fields[w]); err != nil {
				return err
			}
		}
	case "array":
		if f.Items == nil {
			return fmt.Errorf("%s: a list field has no items", token)
		}
		return checkShape(token, f.Items)
	case TypeUnion:
		if f.Discriminator == "" || len(f.Variants) == 0 {
			return fmt.Errorf("%s: a union has no discriminator or no variants", token)
		}
		for _, v := range sortedKeys(f.Variants) {
			if err := checkShape(token, f.Variants[v]); err != nil {
				return err
			}
		}
	}
	return nil
}

// Invoke serves an engine-served function: a pure read, never a write. args
// are the function's inputs (the id of a getter, the siteId of a
// site-scoped read).
func (e *Engine) Invoke(ctx context.Context, fn *Function, args resource.PropertyMap) (resource.PropertyMap, error) {
	b := e.Bindings[fn.API]
	r, ok := b.(Reader)
	if !ok {
		return nil, fmt.Errorf("internal error: %s cannot be served (no reader for it)", fn.Token)
	}
	site := ""
	if fn.SiteScoped {
		var err error
		if e.SiteUUID != nil {
			site, err = e.SiteUUID(ctx, e.siteOf(args))
		} else {
			site, err = b.SiteID(ctx, e.siteOf(args))
		}
		if err != nil {
			return nil, err
		}
	}
	if fn.List {
		rows, err := r.ReadAll(ctx, fn, fn.Path, site)
		if err != nil {
			return nil, err
		}
		if rows == nil {
			rows = []any{} // an empty collection is an empty list, never a missing one
		}
		return Result(fn.Result, map[string]any{fn.Items().Wire: rows}), nil
	}
	id := ""
	if fn.HasID() {
		v := unwrapPV(args[PropID])
		if v.IsString() {
			id = strings.TrimSpace(v.StringValue())
		}
		if id == "" {
			return nil, errors.New("id is required")
		}
		id, _ = stripLegacy(id)
	}
	obj, found, err := r.Read(ctx, fn, fn.Path, site, id)
	if errors.Is(err, ErrRefusedID) && len(fn.NaturalKey) > 0 {
		found, err = false, nil // the key may name it
	}
	if err != nil {
		return nil, err
	}
	if found && !fnVariant(fn, obj) {
		found = false // another variant's object is another getter's
	}
	if !found && len(fn.NaturalKey) > 0 {
		obj, err = e.fnByKey(ctx, r, fn, site, id)
		if err != nil {
			return nil, err
		}
		found = true
	}
	if !found {
		return nil, fnMissing(fn, id)
	}
	return Result(fn.Result, obj), nil
}

// fnByKey is a getter's lookup by natural key: the one object of its variant
// in the collection whose key is id. Not found by id, or an id the console
// refuses, is looked up so.
func (e *Engine) fnByKey(ctx context.Context, r Reader, fn *Function, site, id string) (map[string]any, error) {
	rows, err := r.ReadAll(ctx, fn, fn.ListPath, site)
	if err != nil {
		return nil, err
	}
	var hits []map[string]any
	var cands []string
	for _, row := range rows {
		o, ok := row.(map[string]any)
		if !ok || !fnVariant(fn, o) {
			continue
		}
		var parts []string
		for _, w := range fn.NaturalKey {
			parts = append(parts, fmt.Sprint(lookup(o, strings.Split(w, "."))))
		}
		key := strings.Join(parts, "/")
		cands = append(cands, key)
		if key == id {
			hits = append(hits, o)
		}
	}
	switch len(hits) {
	case 1:
		return hits[0], nil
	case 0:
		sort.Strings(cands)
		return nil, missingf("%q not found: no object has that id or %s (candidates: %s)", id,
			strings.Join(fn.NaturalKey, "/"), listOrNone(cands))
	default:
		var ids []string
		for _, h := range hits {
			ids = append(ids, fmt.Sprint(h["id"]))
		}
		sort.Strings(ids)
		return nil, fmt.Errorf("%d objects have %s %q: %s; name one by its id", len(hits),
			strings.Join(fn.NaturalKey, "/"), id, strings.Join(ids, ", "))
	}
}

// lookup is the value at a wire path of obj, or nil.
func lookup(obj map[string]any, path []string) any {
	var cur any = obj
	for _, p := range path {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = m[p]
	}
	return cur
}

// fnVariant says whether obj is of the getter's pinned variant (any object
// when it pins none).
func fnVariant(fn *Function, obj map[string]any) bool {
	return fn.Variant == nil || fmt.Sprint(obj[fn.Variant.Field]) == fn.Variant.Value
}

// fnMissing is a function's not found: it names the id and what it may be.
func fnMissing(fn *Function, id string) error {
	if !fn.HasID() {
		return missingf("not found")
	}
	what := "id"
	if len(fn.NaturalKey) > 0 {
		what = "id or " + strings.Join(fn.NaturalKey, "/")
	}
	return missingf("%q not found: no object has that %s", id, what)
}

// Result reads a wire answer through a result shape: the declared fields
// only, by their property names, secrets marked secret.
func Result(shape *Field, obj map[string]any) resource.PropertyMap {
	if obj == nil {
		return resource.PropertyMap{}
	}
	return fromWireObject(shape.Fields, obj, nil, nil)
}

// fromWireUnion reads a union value as the variant its discriminator selects;
// a value no variant claims is kept as it is.
func fromWireUnion(f *Field, v any) resource.PropertyValue {
	m, ok := v.(map[string]any)
	if !ok {
		return resource.NewPropertyValue(Normalize(v))
	}
	if d, ok := m[f.Discriminator]; ok {
		if vf := f.Variants[fmt.Sprint(d)]; vf != nil {
			return resource.NewObjectProperty(fromWireObject(vf.Fields, m, nil, nil))
		}
	}
	return resource.NewPropertyValue(Normalize(v))
}
