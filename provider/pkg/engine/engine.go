package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/common/util/logging"
)

// legacyPrefixes are the stored-id prefixes of the provider before the one
// public surface (docs/design/public-surface.md §3.3): "private:<_id>" and
// "official:<site id>". They are still accepted everywhere (Read, Diff,
// Update, Delete, import) and Read returns the canonical id, so `pulumi
// refresh` rewrites them in place; they are never written.
var legacyPrefixes = []string{"private:", "official:"}

// stripLegacy returns id without a legacy prefix, and whether it had one.
func stripLegacy(id string) (string, bool) {
	for _, p := range legacyPrefixes {
		if rest, ok := strings.CutPrefix(id, p); ok {
			return rest, true
		}
	}
	return id, false
}

// Binding does one API's wire calls. Values are decoded JSON (numbers as
// json.Number), with the response envelope removed. A binding maps wire
// outcomes to domain outcomes (found=false for gone, ErrIncomplete, its own
// typed refusals); it never decides what to send.
type Binding interface {
	// API names the API, for routing and logs only (never in an id, a
	// message or the schema).
	API() string
	// SiteID turns the configured site (a name or an id) into the form this
	// API addresses sites by. Used for kinds keyed by their site.
	SiteID(ctx context.Context, site string) (string, error)
	// List returns the kind's collection.
	List(ctx context.Context, k *Kind) ([]map[string]any, error)
	// Get returns one object by its controller id (a site-keyed singleton:
	// the site's id); found is false on 404. Called only for kinds whose item
	// path answers GET.
	Get(ctx context.Context, k *Kind, id string) (obj map[string]any, found bool, err error)
	// Create posts body (an object, or for CreateList kinds the whole
	// collection: the live objects plus the new one) and returns the
	// decoded response.
	Create(ctx context.Context, k *Kind, body any) (any, error)
	// Update puts the full body on the item path and returns the decoded
	// response.
	Update(ctx context.Context, k *Kind, id string, body map[string]any) (any, error)
	// Delete deletes the item; found is false on 404.
	Delete(ctx context.Context, k *Kind, id string) (found bool, err error)
}

// ErrNotFound reports an object that is gone.
var ErrNotFound = errors.New("not found")

// notFound is an error that Is ErrNotFound with its own message.
type notFound string

func (e notFound) Error() string        { return string(e) }
func (e notFound) Is(target error) bool { return target == ErrNotFound }

// missingf is a not-found error with its own message.
func missingf(format string, a ...any) error { return notFound(fmt.Sprintf(format, a...)) }

// ErrIncomplete is a binding's outcome for a write the server refuses because
// it does not list every live entry (a leadingBlock PUT that misses an entry
// created elsewhere between the GET and the PUT).
var ErrIncomplete = errors.New("the order does not list every live entry")

// Engine runs the lifecycle of every engine-served kind.
type Engine struct {
	Surface *Surface
	// Bindings holds one binding per API (Kind.API).
	Bindings map[string]Binding
	// Site is the provider-level site (config siteId), for kinds keyed by
	// their site when the resource does not set its own; nil or empty is
	// "default".
	Site func() string
	// SiteUUID is the one site resolver (a site name or id to the site's
	// id): the identity of a kind keyed by its site, whatever its backend.
	// Nil falls back to the kind's binding.
	SiteUUID func(ctx context.Context, site string) (string, error)
	// Warn reports something the user should see (a singleton's release on
	// Delete); nil drops it.
	Warn func(msg string)

	// writes serializes the writes of a kind whose create replaces its
	// whole collection (Kind.CreateList): one *sync.Mutex per token.
	writes sync.Map
}

// lockWrites serializes the writes of a CreateList kind and returns the
// unlock; any other kind needs no lock (its writes touch one object). A
// create of such a kind sends the live collection plus the new object, so a
// write between its list and its post would be undone by the post.
func (e *Engine) lockWrites(k *Kind) func() {
	if !k.CreateList {
		return func() {}
	}
	m, _ := e.writes.LoadOrStore(k.Token, &sync.Mutex{})
	mu := m.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// bind returns the kind's binding; a kind whose API has no binding gets one
// whose every call fails, naming it.
func (e *Engine) bind(k *Kind) Binding {
	if b, ok := e.Bindings[k.API]; ok && b != nil {
		return b
	}
	return unbound(k.API)
}

// StoredID is the id of a controller object of the kind: its canonical
// identity with no prefix (docs/design/public-surface.md §3.1): the object's
// id field, or, for a kind keyed by its site, the site's id. Which backend
// serves the kind never shows in it.
func (e *Engine) StoredID(k *Kind, raw string) string { return raw }

// ParseID returns the controller id of a stored id: the canonical id, or a
// legacy "private:"/"official:" id (accepted until at least 1.0).
func (e *Engine) ParseID(k *Kind, id string) (string, error) {
	raw, _ := stripLegacy(id)
	if raw == "" {
		return "", fmt.Errorf("%q is not a %s id", id, k.Token)
	}
	return raw, nil
}

type unbound string

func (u unbound) err() error {
	logging.V(3).Infof("engine: no binding for api %q", string(u))
	return errors.New("internal error: this resource cannot be served")
}
func (u unbound) API() string                                           { return string(u) }
func (u unbound) SiteID(context.Context, string) (string, error)        { return "", u.err() }
func (u unbound) List(context.Context, *Kind) ([]map[string]any, error) { return nil, u.err() }
func (u unbound) Get(context.Context, *Kind, string) (map[string]any, bool, error) {
	return nil, false, u.err()
}
func (u unbound) Create(context.Context, *Kind, any) (any, error) { return nil, u.err() }
func (u unbound) Update(context.Context, *Kind, string, map[string]any) (any, error) {
	return nil, u.err()
}
func (u unbound) Delete(context.Context, *Kind, string) (bool, error) { return false, u.err() }

func (e *Engine) warn(f string, a ...any) {
	if e.Warn != nil {
		e.Warn(fmt.Sprintf(f, a...))
	}
}

// Failure is one Check failure.
type Failure struct {
	Property string
	Reason   string
}

// ---------------------------------------------------------------- Check

// Check validates the declared values (rule 1: only values that differ from
// the old inputs are validated, so a value read back is never rejected),
// required fields, and G-Q1: a managed path dropped since the old inputs must
// have a default to reset to.
func (e *Engine) Check(k *Kind, olds, news resource.PropertyMap) []Failure {
	if k.IsOrdering() {
		return checkSiteKeyed(k, news)
	}
	var fails []Failure
	add := func(p, f string, a ...any) { fails = append(fails, Failure{Property: p, Reason: fmt.Sprintf(f, a...)}) }
	nw, err := ToWire(k, news)
	if err != nil {
		add("", "%v", err)
		return fails
	}
	ow, err := ToWire(k, olds)
	if err != nil {
		ow = map[string]any{} // old inputs that no longer convert are not the user's fault
	}
	checkObject(k.Fields, nw, ow, nil, add)
	// G-Q1: dropped managed paths need a default, unless the PUT replaces the
	// object (the console resets what the body leaves out).
	for _, p := range Dropped(k, ow, nw) {
		if k.Replace {
			break
		}
		f := FieldAt(k, p)
		if f == nil || f.ReadOnly || f.OutputOnly {
			continue
		}
		if !f.HasDefault() {
			add(propPath(k, p), "%s was removed from the program, but it has no known default to reset it to (G-Q1). "+
				"Keep it declared, or record its default in kinds.yaml `defaults:`", propPath(k, p))
		}
	}
	sort.Slice(fails, func(i, j int) bool {
		if fails[i].Property != fails[j].Property {
			return fails[i].Property < fails[j].Property
		}
		return fails[i].Reason < fails[j].Reason
	})
	return fails
}

func checkObject(fs map[string]*Field, nw, ow map[string]any, at Path, add func(string, string, ...any)) {
	for _, w := range sortedKeys(fs) {
		f := fs[w]
		p := append(append(Path{}, at...), w)
		v, has := nw[w]
		if !has || v == nil {
			if f.Required && !f.ReadOnly && !f.OutputOnly {
				add(pathProps(fs, p, at), "%s is required", f.Property)
			}
			continue
		}
		if _, unk := v.(Unknown); unk {
			continue
		}
		old, hadOld := ow[w]
		if f.Type == "object" {
			m, _ := v.(map[string]any)
			om, _ := old.(map[string]any)
			if om == nil {
				om = map[string]any{}
			}
			checkObject(f.Fields, m, om, p, add)
			continue
		}
		if hadOld && Equal(old, v) {
			continue // rule 1: a value read back is never rejected
		}
		for _, r := range checkValue(f, v) {
			add(pathProps(fs, p, at), "%s %s", f.Property, r)
		}
	}
}

// pathProps names a path by its last property (Pulumi reports failures per
// top-level property; nested ones carry their dotted name in the reason).
func pathProps(fs map[string]*Field, p, at Path) string {
	if len(at) == 0 && fs[p[0]] != nil {
		return fs[p[0]].Property
	}
	return ""
}

func propPath(k *Kind, p Path) string {
	fs := k.Fields
	var out []string
	for _, s := range p {
		f := fs[s]
		if f == nil {
			out = append(out, s)
			continue
		}
		out = append(out, f.Property)
		fs = f.Fields
	}
	return strings.Join(out, ".")
}

var patternCache = map[string]*regexp.Regexp{}

func checkValue(f *Field, v any) []string {
	if v == nil {
		return nil
	}
	if _, unk := v.(Unknown); unk {
		return nil
	}
	var out []string
	if s, ok := v.(string); ok && f.Const != "" && s != f.Const {
		out = append(out, fmt.Sprintf("must be %q, got %q", f.Const, s))
	}
	c := f.Constraints
	switch f.Type {
	case "enum":
		s, _ := v.(string)
		if len(f.Enum) > 0 && !contains(f.Enum, s) {
			out = append(out, fmt.Sprintf("must be one of %s, got %q", strings.Join(f.Enum, ", "), s))
		}
	case "string", "uuid", "date", "datetime":
		s, _ := v.(string)
		if c != nil {
			n := int64(utf8.RuneCountInString(s))
			if c.NonEmpty && n == 0 {
				out = append(out, "must not be empty")
			}
			if c.MinLen != nil && n < *c.MinLen {
				out = append(out, fmt.Sprintf("must be at least %d characters", *c.MinLen))
			}
			if c.MaxLen != nil && n > *c.MaxLen {
				out = append(out, fmt.Sprintf("must be at most %d characters", *c.MaxLen))
			}
		}
		if f.Pattern != "" {
			re, ok := patternCache[f.Pattern]
			if !ok {
				re, _ = regexp.Compile("^(?:" + f.Pattern + ")$") // a Java-only pattern is not checked
				patternCache[f.Pattern] = re
			}
			if re != nil && !re.MatchString(s) {
				out = append(out, fmt.Sprintf("must match %s", f.Pattern))
			}
		}
	case "int", "number":
		n := toFloat(v)
		if c != nil {
			if c.Min != nil && n < *c.Min {
				out = append(out, fmt.Sprintf("must be at least %v", *c.Min))
			}
			if c.Max != nil && n > *c.Max {
				out = append(out, fmt.Sprintf("must be at most %v", *c.Max))
			}
		}
	case "array":
		a, _ := v.([]any)
		if c != nil {
			n := int64(len(a))
			if c.NonEmpty && n == 0 {
				out = append(out, "must not be empty")
			}
			if c.MinItems != nil && n < *c.MinItems {
				out = append(out, fmt.Sprintf("must have at least %d items", *c.MinItems))
			}
			if c.MaxItems != nil && n > *c.MaxItems {
				out = append(out, fmt.Sprintf("must have at most %d items", *c.MaxItems))
			}
		}
		if f.Items != nil {
			for i, e := range a {
				if f.Items.Type == "object" {
					if m, ok := e.(map[string]any); ok {
						checkObject(f.Items.Fields, m, map[string]any{}, Path{fmt.Sprintf("[%d]", i)}, func(_ string, r string, a ...any) {
							out = append(out, fmt.Sprintf("[%d]: ", i)+fmt.Sprintf(r, a...))
						})
					}
					continue
				}
				for _, r := range checkValue(f.Items, e) {
					out = append(out, fmt.Sprintf("[%d] %s", i, r))
				}
			}
		}
	}
	return out
}

func toFloat(v any) float64 {
	switch t := Normalize(v).(type) {
	case float64:
		return t
	default:
		return math.NaN()
	}
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

// Dropped lists the managed paths of the old inputs that the new inputs no
// longer carry (G-Q1). A path is not dropped when the new inputs set one of
// its ancestors to a leaf value (that value replaces the whole subtree).
func Dropped(k *Kind, olds, news map[string]any) []Path {
	var out []Path
	for _, p := range LeafPaths(k, olds) {
		if _, ok := Get(news, p); ok {
			continue
		}
		covered := false
		for i := 1; i < len(p); i++ {
			if v, ok := Get(news, p[:i]); ok {
				if _, isObj := v.(map[string]any); !isObj {
					covered = true
					break
				}
			}
		}
		if !covered {
			out = append(out, p)
		}
	}
	return out
}

// sameMembers says whether two wire lists hold the same members, in any
// order.
func sameMembers(a, b any) bool {
	x, ok1 := Normalize(a).([]any)
	y, ok2 := Normalize(b).([]any)
	if !ok1 || !ok2 || len(x) != len(y) {
		return false
	}
	used := make([]bool, len(y))
	for _, e := range x {
		found := false
		for i, f := range y {
			if !used[i] && reflect.DeepEqual(e, f) {
				used[i], found = true, true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// ---------------------------------------------------------------- Diff

// DiffResult is the outcome of Diff.
type DiffResult struct {
	Changed  []string // top-level property names that differ, sorted
	Replaces []string // the subset whose change needs a replace (createOnly)
	// Detailed maps each changed managed path, as a dotted property path
	// ("destination.portMatchingType"), to "add", "update" or "delete".
	Detailed map[string]string
}

// Diff compares old and new inputs over managed paths only: unmanaged fields
// never diff. A createOnly field's change needs a replace.
func (e *Engine) Diff(k *Kind, oldInputs, newInputs resource.PropertyMap) (DiffResult, error) {
	return e.DiffLive(k, oldInputs, newInputs, nil)
}

// DiffLive is Diff with the outputs last read from the controller. A path the
// new inputs start to manage is no change when its value equals what the
// controller returned (rule 1: adopting a field at its live value changes
// nothing). This is what makes a program that declares more than an import
// adopted (natural key + required fields) preview with no changes.
func (e *Engine) DiffLive(k *Kind, oldInputs, newInputs, oldOutputs resource.PropertyMap) (DiffResult, error) {
	oldInputs, oldOutputs = fromState(k, oldInputs), CurrentNames(k, oldOutputs)
	if k.IsOrdering() {
		return diffSiteKeyed(k, oldInputs, newInputs), nil
	}
	ow, err := ToWire(k, oldInputs)
	if err != nil {
		return DiffResult{}, err
	}
	nw, err := ToWire(k, newInputs)
	if err != nil {
		return DiffResult{}, err
	}
	var live map[string]any
	if oldOutputs != nil {
		// The outputs as last read hold more than the inputs (the id, a
		// response-only field, an undeclared one a former runtime kept):
		// only the declared properties are compared, and outputs that do
		// not convert are no live value to match.
		if live, err = ToWire(k, declaredOnly(k, oldOutputs)); err != nil {
			live = nil
		}
	}
	res := DiffResult{Detailed: map[string]string{}}
	mark := func(p Path, kind string) {
		f := k.Fields[p[0]]
		if f == nil {
			return
		}
		res.Detailed[propPath(k, p)] = kind
		if !contains(res.Changed, f.Property) {
			res.Changed = append(res.Changed, f.Property)
		}
		if cf := FieldAt(k, p); cf != nil && cf.CreateOnly || f.CreateOnly {
			if !contains(res.Replaces, f.Property) {
				res.Replaces = append(res.Replaces, f.Property)
			}
		}
	}
	for _, p := range LeafPaths(k, nw) {
		nv, _ := Get(nw, p)
		ov, had := Get(ow, p)
		switch {
		case !had:
			if lv, ok := Get(live, p); ok && Equal(lv, nv) {
				continue
			}
			mark(p, "add")
		case !Equal(ov, nv):
			if f := FieldAt(k, p); f != nil && f.Set && sameMembers(ov, nv) {
				continue // the console's own order of a set
			}
			mark(p, "update")
		}
	}
	for _, p := range Dropped(k, ow, nw) {
		mark(p, "delete")
	}
	if siteInput(oldInputs) != siteInput(newInputs) {
		// The resource moves to another site: a replacement.
		res.Changed = append(res.Changed, PropSiteID)
		res.Replaces = append(res.Replaces, PropSiteID)
		res.Detailed[PropSiteID] = "update"
	}
	sort.Strings(res.Changed)
	sort.Strings(res.Replaces)
	return res, nil
}

// fromState reads old inputs from the state under their current names; a
// replace kind's, without a top-level property the kind does not declare
// (one the framework's runtime recorded, such as the object's id). nil stays
// nil (no old inputs: an import).
func fromState(k *Kind, pm resource.PropertyMap) resource.PropertyMap {
	pm = CurrentNames(k, pm)
	if pm == nil || !k.Replace {
		return pm
	}
	return declaredOnly(k, pm)
}

// declaredOnly is pm without the top-level properties k does not declare.
func declaredOnly(k *Kind, pm resource.PropertyMap) resource.PropertyMap {
	props := byProperty(k.Fields)
	out := resource.PropertyMap{}
	for key, v := range pm {
		if _, ok := props[string(key)]; ok || key == PropSiteID {
			out[key] = v
		}
	}
	return out
}

// ---------------------------------------------------------------- Create

// Create posts a body built only from the inputs and returns the stored id
// and the outputs.
func (e *Engine) Create(ctx context.Context, k *Kind, inputs resource.PropertyMap) (string, resource.PropertyMap, error) {
	ctx = e.scoped(ctx, inputs)
	if k.IsOrdering() {
		return e.adoptSite(ctx, k, inputs)
	}
	body, err := ToWire(k, inputs)
	if err != nil {
		return "", nil, err
	}
	if hasUnknown(body) {
		return "", nil, errors.New("create: inputs hold unknown values")
	}
	if k.IsSingleton() {
		return e.adopt(ctx, k, inputs, body)
	}
	if k.TakesOverOnly() {
		return e.takeOver(ctx, k, inputs, body)
	}
	declared := DeepCopy(body).(map[string]any)
	// Rule 3: a natural key names one object. The controller does not
	// enforce it everywhere (classic accepts duplicate names, probe f1), so a
	// create never makes a second object with the same key.
	if k.ListGet && len(k.NaturalKey) > 0 && !k.Replace {
		hits, err := e.matchKey(ctx, k, body)
		if err != nil {
			return "", nil, err
		}
		if len(hits) > 0 {
			var ids []string
			for _, h := range hits {
				ids = append(ids, e.StoredID(k, idOf(k, h)))
			}
			sort.Strings(ids)
			return "", nil, fmt.Errorf("a %s with %s already exists (id %s); import it instead of creating a second one",
				k.Token, describeKey(k, keyValues(k, body)), strings.Join(ids, ", "))
		}
	}
	for _, w := range sortedKeys(k.CreateDefaults) {
		if _, set := body[w]; set {
			continue
		}
		var v any
		if err := jsonUnmarshal(k.CreateDefaults[w], &v); err != nil {
			return "", nil, fmt.Errorf("create default %s: %w", w, err)
		}
		body[w] = v
	}
	if k.Variant != nil {
		body[k.Variant.Field] = k.Variant.Value
	}
	var send any = body
	var known map[string]bool
	if k.CreateList {
		// The post replaces the whole collection, keeping the ids it is sent
		// (measured on Network 10.4.57: a post of one app block deletes every
		// other one), so it carries the live collection and the new object.
		defer e.lockWrites(k)()
		live, err := e.bind(k).List(ctx, k)
		if err != nil {
			return "", nil, err
		}
		known = map[string]bool{}
		all := make([]any, 0, len(live)+1)
		for _, o := range live {
			all = append(all, o)
			known[idOf(k, o)] = true
		}
		send = append(all, body)
	}
	resp, err := e.bind(k).Create(ctx, k, send)
	if err != nil {
		return "", nil, err
	}
	obj := firstObject(resp)
	if k.CreateList {
		obj = newObject(k, resp, known)
	}
	id := idOf(k, obj)
	if id == "" {
		// The response does not carry the new object: find it by natural key.
		live, err := e.lookupByKey(ctx, k, body)
		if err != nil {
			return "", nil, fmt.Errorf("create succeeded but the new object could not be found: %w", err)
		}
		obj, id = live, idOf(k, live)
	} else if (k.ItemGet || k.ListGet) && !k.Replace {
		// Read back, so the outputs are what the controller holds (a replace
		// kind's create answers the object as the console holds it).
		if live, err := e.fetch(ctx, k, id); err == nil {
			obj = live
		}
	}
	return e.StoredID(k, id), e.withSite(ctx, e.outputs(k, obj, declared), inputs), nil
}

// adopt is a singleton's Create: nothing can be created, so it reads the one
// live document, merges the managed fields onto it and PUTs it (§S2.8).
func (e *Engine) adopt(ctx context.Context, k *Kind, inputs resource.PropertyMap, body map[string]any) (string, resource.PropertyMap, error) {
	stored, err := e.singletonID(ctx, k, inputs)
	if err != nil {
		return "", nil, err
	}
	live, err := e.single(ctx, k)
	if err != nil {
		return "", nil, err
	}
	id := idOf(k, live)
	if stored == "" {
		stored = e.StoredID(k, id)
	}
	merged, err := MergeBody(k, live, map[string]any{}, body)
	if err != nil {
		return "", nil, err
	}
	resp, err := e.bind(k).Update(ctx, k, id, merged)
	if err != nil {
		return "", nil, err
	}
	obj := firstObject(resp)
	if idOf(k, obj) != id {
		if obj, err = e.single(ctx, k); err != nil {
			obj = merged
		}
	}
	return stored, e.withSite(ctx, e.outputs(k, obj, body), inputs), nil
}

// singletonID is the stored id of a document singleton keyed by its site:
// the site's id (docs/design/public-surface.md §3.1), the same whatever
// backend serves it. "" for a singleton named by its document id.
func (e *Engine) singletonID(ctx context.Context, k *Kind, in resource.PropertyMap) (string, error) {
	if !k.KeyedBySite {
		return "", nil
	}
	return e.siteUUID(ctx, k, e.siteOf(in))
}

// siteUUID resolves a site name or id to the site's id.
func (e *Engine) siteUUID(ctx context.Context, k *Kind, site string) (string, error) {
	if e.SiteUUID != nil {
		return e.SiteUUID(ctx, site)
	}
	return e.bind(k).SiteID(ctx, site)
}

// readSingleton reads a document singleton for Read. A singleton keyed by its
// site is stored by the site's id; an import names the site (its name or
// id), and the legacy forms (the document's own id, a legacy prefixed id, the
// singleton key) are accepted, so a refresh rewrites them to the site's id.
func (e *Engine) readSingleton(ctx context.Context, k *Kind, id string, in resource.PropertyMap, importing bool) (map[string]any, string, error) {
	live, err := e.single(ctx, k)
	if err != nil {
		return nil, "", err
	}
	raw, legacy := stripLegacy(id)
	docID := idOf(k, live)
	if !k.KeyedBySite {
		if raw != docID && !(importing && !legacy && raw == k.SingletonKey) {
			return nil, "", fmt.Errorf("%q is not the id of the %s of this site (import it by its id or %s)", id, k.Token, strconv.Quote(k.SingletonKey))
		}
		return live, e.StoredID(k, docID), nil
	}
	site, err := e.siteUUID(ctx, k, e.siteOf(in))
	if err != nil {
		return nil, "", err
	}
	ok := strings.EqualFold(raw, site) || raw == docID || k.SingletonKey != "" && raw == k.SingletonKey
	if !ok && importing && !legacy {
		if u, err := e.siteUUID(ctx, k, raw); err == nil && strings.EqualFold(u, site) {
			ok = true
		}
	}
	if !ok {
		return nil, "", fmt.Errorf("%q does not name this provider's site (%s): a %s is imported by the site's name or id", id, site, k.Token)
	}
	return live, site, nil
}

// single reads a singleton's one document.
func (e *Engine) single(ctx context.Context, k *Kind) (map[string]any, error) {
	all, err := e.bind(k).List(ctx, k)
	if err != nil {
		return nil, err
	}
	if len(all) != 1 || idOf(k, all[0]) == "" {
		return nil, fmt.Errorf("%s: the controller holds %d documents for this site, want exactly one", k.Token, len(all))
	}
	return all[0], nil
}

// checkVariant is the G-Q4 variant exception's read check: a live object
// whose discriminator is not the pinned value is served by another token. It
// is a loud error, never "gone", so Pulumi does not create a duplicate rule.
func (e *Engine) checkVariant(k *Kind, obj map[string]any) error {
	if k.Variant == nil || obj == nil {
		return nil
	}
	got := keyString(obj[k.Variant.Field])
	if got == k.Variant.Value {
		return nil
	}
	served := "resource of another type"
	if len(k.OfficialTokens) > 0 {
		served = strings.Join(k.OfficialTokens, " or ")
	}
	return fmt.Errorf("%s %s now has %s=%s (changed outside Pulumi): this object is now a %s; "+
		"remove it from state (pulumi state delete) and import it as %s",
		k.Token, idOf(k, obj), k.Variant.Field, got, served, served)
}

// inVariant says whether a listed object belongs to the kind.
func inVariant(k *Kind, obj map[string]any) bool {
	return k.Variant == nil || keyString(obj[k.Variant.Field]) == k.Variant.Value
}

// newObject returns the object of a collection post's answer whose id is
// not among known (the ids the post was sent), or nil.
func newObject(k *Kind, v any, known map[string]bool) map[string]any {
	l, _ := v.([]any)
	for _, o := range l {
		if m, ok := o.(map[string]any); ok && !known[idOf(k, m)] {
			return m
		}
	}
	return nil
}

func firstObject(v any) map[string]any {
	switch t := v.(type) {
	case map[string]any:
		return t
	case []any:
		if len(t) > 0 {
			if m, ok := t[0].(map[string]any); ok {
				return m
			}
		}
	}
	return nil
}

func idOf(k *Kind, obj map[string]any) string {
	if obj == nil {
		return ""
	}
	switch v := obj[k.IDField].(type) {
	case string:
		return v
	case nil:
		return ""
	default:
		return fmt.Sprint(Normalize(v))
	}
}

// outputs: every returned modelled field except undeclared secrets; declared
// secrets and notReturned fields come from the inputs when the controller
// does not return them.
func (e *Engine) outputs(k *Kind, live, declared map[string]any) resource.PropertyMap {
	merged := DeepCopy(live).(map[string]any)
	if merged == nil {
		merged = map[string]any{}
	}
	for _, p := range LeafPaths(k, declared) {
		f := FieldAt(k, p)
		if f == nil {
			continue
		}
		if _, ok := Get(merged, p); !ok && (f.Secret || f.NotReturned) {
			v, _ := Get(declared, p)
			Set(merged, p, v)
		}
	}
	return FromWire(k, merged, func(p Path, f *Field) bool {
		if !f.Secret {
			return true
		}
		_, ok := Get(declared, p)
		return ok
	})
}

// ---------------------------------------------------------------- Read

// ReadResult is the outcome of Read.
type ReadResult struct {
	ID      string
	Outputs resource.PropertyMap
	Inputs  resource.PropertyMap
}

// Read refreshes one object. With old inputs, the new inputs are the live
// object projected onto their managed paths. With none (an import), id may be
// a stored id or a natural-key value, and the inputs are every writable,
// non-secret field the controller returns (Pulumi narrows them to the
// import's `properties`). A gone object returns (nil, nil).
func (e *Engine) Read(ctx context.Context, k *Kind, id string, oldInputs resource.PropertyMap, importing bool) (*ReadResult, error) {
	oldInputs = fromState(k, oldInputs)
	ctx = e.scoped(ctx, oldInputs)
	if k.IsOrdering() {
		return e.readSite(ctx, k, id, oldInputs, importing)
	}
	var live map[string]any
	stored := ""
	raw, legacy := stripLegacy(id)
	switch {
	case k.IsSingleton():
		var err error
		if live, stored, err = e.readSingleton(ctx, k, id, oldInputs, importing); err != nil {
			return nil, err
		}
	case importing && !legacy:
		// One import convention (docs/design/public-surface.md §3.4): the
		// id, or the natural key.
		var err error
		if k.Replace || k.TakesOverOnly() {
			// An official collection: resolve the id, then read the item
			// (its list answers summaries).
			live, err = e.importItem(ctx, k, raw)
		} else {
			live, err = e.importLookup(ctx, k, raw)
		}
		if err != nil {
			return nil, err
		}
	default:
		raw, err := e.ParseID(k, id)
		if err != nil {
			return nil, err
		}
		live, err = e.fetch(ctx, k, raw)
		if errors.Is(err, ErrNotFound) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
	}
	if err := e.checkVariant(k, live); err != nil {
		return nil, err
	}
	if stored == "" {
		stored = e.StoredID(k, idOf(k, live))
	}
	res := &ReadResult{ID: stored}
	if importing || oldInputs == nil {
		// The adopted managed paths are the natural key plus the required
		// fields (nested: required within required). Pulumi does not pass an
		// import's `properties` to the provider, so returning every writable
		// field would make each one the program leaves out a dropped field
		// (G-Q1). Paths the program adds at their live value diff as no change
		// (DiffLive).
		nk := map[string]bool{}
		for _, w := range k.NaturalKey {
			nk[w] = true
		}
		res.Inputs = FromWire(k, live, func(p Path, f *Field) bool {
			return !f.ReadOnly && !f.OutputOnly && !f.Secret && (f.Required || len(p) == 1 && nk[p[0]] || f.Const != "")
		})
		res.Outputs = e.outputs(k, live, nil)
		return res, nil
	}
	ow, err := ToWire(k, oldInputs)
	if err != nil {
		return nil, err
	}
	proj := map[string]any{}
	for _, p := range LeafPaths(k, ow) {
		f := FieldAt(k, p)
		if v, ok := Get(live, p); ok && !(f != nil && f.NotReturned) && !(k.Replace && v == nil) {
			Set(proj, p, v)
		} else if f != nil && (f.NotReturned || f.Secret || k.Replace) {
			ov, _ := Get(ow, p)
			Set(proj, p, ov)
		}
		// else: absent on the controller, so it drops out of the inputs and
		// the next diff shows it (rule 1: every managed path round-trips). A
		// replace kind keeps it: the console leaves an unset optional field
		// out of its answer (or answers it null).
	}
	// A declared object container (a {} included) stays declared while the
	// controller still returns that object, so the refreshed inputs keep the
	// program's shape without adopting the object's unmanaged subfields.
	for _, p := range ObjectPaths(k, ow) {
		if _, ok := Get(proj, p); ok {
			continue
		}
		if lv, ok := Get(live, p); ok {
			if _, isObj := lv.(map[string]any); isObj {
				Set(proj, p, map[string]any{})
			}
		}
	}
	res.Inputs = withSiteInput(FromWire(k, proj, nil), oldInputs)
	res.Outputs = e.withSite(ctx, e.outputs(k, live, ow), oldInputs)
	return res, nil
}

// fetch reads one object by controller id: item GET, or list + filter.
func (e *Engine) fetch(ctx context.Context, k *Kind, id string) (map[string]any, error) {
	if k.ItemGet {
		obj, found, err := e.bind(k).Get(ctx, k, id)
		if err != nil {
			return nil, err
		}
		if !found || obj == nil {
			return nil, ErrNotFound
		}
		return obj, nil
	}
	all, err := e.bind(k).List(ctx, k)
	if err != nil {
		return nil, err
	}
	for _, o := range all {
		if idOf(k, o) == id {
			return o, nil
		}
	}
	return nil, ErrNotFound
}

// parseNaturalKey reads an import id: the bare value for a one-field key, or
// "field=value;field=value" (wire or property names).
func (e *Engine) parseNaturalKey(k *Kind, id string) (map[string]any, error) {
	key := map[string]any{}
	if id == "" {
		return nil, errors.New("import id is empty")
	}
	names := map[string]string{}
	for _, w := range k.NaturalKey {
		names[w] = w
		if f := FieldAt(k, strings.Split(w, ".")); f != nil {
			names[f.Property] = w
		}
	}
	if len(k.NaturalKey) == 1 && !strings.Contains(id, "=") {
		Set(key, strings.Split(k.NaturalKey[0], "."), id)
		return key, nil
	}
	for _, part := range strings.Split(id, ";") {
		name, val, ok := strings.Cut(part, "=")
		w, known := names[name]
		if !ok || !known {
			if len(k.NaturalKey) == 1 {
				Set(key, strings.Split(k.NaturalKey[0], "."), id)
				return key, nil
			}
			return nil, fmt.Errorf("import id %q: want %s", id, e.keyHint(k))
		}
		Set(key, strings.Split(w, "."), val)
	}
	for _, w := range k.NaturalKey {
		if _, ok := Get(key, strings.Split(w, ".")); !ok {
			return nil, fmt.Errorf("import id %q misses %s: want %s", id, w, e.keyHint(k))
		}
	}
	return key, nil
}

func (e *Engine) keyHint(k *Kind) string {
	var parts []string
	for _, w := range k.NaturalKey {
		parts = append(parts, w+"=<value>")
	}
	return "<id> or " + strings.Join(parts, ";")
}

// importLookup finds the object an import id names: the object with that id,
// else (a collection) the one whose natural key it is. An id that names no
// object is an error that Is ErrNotFound (a getter's not found).
func (e *Engine) importLookup(ctx context.Context, k *Kind, id string) (map[string]any, error) {
	if k.ListGet {
		all, err := e.bind(k).List(ctx, k)
		if err != nil {
			return nil, err
		}
		for _, o := range all {
			if idOf(k, o) == id && inVariant(k, o) {
				return o, nil
			}
		}
	} else if obj, err := e.fetch(ctx, k, id); err == nil {
		return obj, nil
	}
	if len(k.NaturalKey) == 0 {
		return nil, missingf("import id %q is not the id of a %s (import it by its id)", id, k.Token)
	}
	key, err := e.parseNaturalKey(k, id)
	if err != nil {
		return nil, missingf("import id %q is not the id or name of a %s (%v)", id, k.Token, err)
	}
	return e.lookupByKey(ctx, k, key)
}

// importItem is a replace kind's import: the id names the object, or (a kind
// with a natural key) the collection resolves it, by id first, then by key,
// within the kind's variant; then the item is read.
func (e *Engine) importItem(ctx context.Context, k *Kind, id string) (map[string]any, error) {
	if len(k.NaturalKey) > 0 {
		all, err := e.bind(k).List(ctx, k)
		if err != nil {
			return nil, err
		}
		key, keyErr := e.parseNaturalKey(k, id)
		want := strings.Join(keyValues(k, key), "\x00")
		var hits, cands []string
		resolved := ""
		for _, o := range listed(k, all) {
			if idOf(k, o) == id {
				resolved = id
				break
			}
			got := keyValues(k, o)
			cands = append(cands, strings.Join(got, ";"))
			if keyErr == nil && strings.Join(got, "\x00") == want {
				hits = append(hits, idOf(k, o))
			}
		}
		if resolved == "" {
			switch len(hits) {
			case 1:
				resolved = hits[0]
			case 0:
				sort.Strings(cands)
				return nil, missingf("import id %q is not the id or %s of a %s (candidates: %s)", id,
					strings.Join(k.NaturalKey, "/"), k.Token, listOrNone(cands))
			default:
				sort.Strings(hits)
				return nil, fmt.Errorf("import id %q names %d %s objects: %s; import one by its id", id, len(hits), k.Token,
					strings.Join(hits, ", "))
			}
		}
		id = resolved
	}
	live, err := e.fetch(ctx, k, id)
	if errors.Is(err, ErrNotFound) {
		return nil, missingf("import id %q is not the id of a %s", id, k.Token)
	}
	return live, err
}

// lookupByKey lists the collection and returns the one object whose natural
// key matches; zero or several matches is an error naming the candidates.
func (e *Engine) lookupByKey(ctx context.Context, k *Kind, src map[string]any) (map[string]any, error) {
	hits, cands, err := e.byKey(ctx, k, src)
	if err != nil {
		return nil, err
	}
	desc := describeKey(k, keyValues(k, src))
	switch len(hits) {
	case 1:
		return hits[0], nil
	case 0:
		sort.Strings(cands)
		return nil, missingf("no %s has %s (candidates: %s)", k.Token, desc, listOrNone(cands))
	default:
		return nil, e.ambiguousKey(k, desc, hits)
	}
}

// ambiguousKey is the error of a natural key several objects have (rule 3:
// the controller does not keep every key unique), naming each one's id.
func (e *Engine) ambiguousKey(k *Kind, desc string, hits []map[string]any) error {
	var ids []string
	for _, h := range hits {
		ids = append(ids, e.StoredID(k, idOf(k, h)))
	}
	sort.Strings(ids)
	return fmt.Errorf("%d %s objects have %s: %s; name one by its id", len(hits), k.Token, desc, strings.Join(ids, ", "))
}

// matchKey returns the listed objects (of the kind's variant) whose natural
// key equals src's.
func (e *Engine) matchKey(ctx context.Context, k *Kind, src map[string]any) ([]map[string]any, error) {
	hits, _, err := e.byKey(ctx, k, src)
	return hits, err
}

func (e *Engine) byKey(ctx context.Context, k *Kind, src map[string]any) (hits []map[string]any, cands []string, err error) {
	all, err := e.bind(k).List(ctx, k)
	if err != nil {
		return nil, nil, err
	}
	want := strings.Join(keyValues(k, src), "\x00")
	for _, o := range listed(k, all) {
		got := keyValues(k, o)
		cands = append(cands, strings.Join(got, ";"))
		if strings.Join(got, "\x00") == want {
			hits = append(hits, o)
		}
	}
	return hits, cands, nil
}

// listed is a list's objects of the kind's variant, each once: one object
// listed twice (a page boundary that moved between two page reads) is still
// one object.
func listed(k *Kind, all []map[string]any) []map[string]any {
	var out []map[string]any
	seen := map[string]bool{}
	for _, o := range all {
		if !inVariant(k, o) {
			continue
		}
		if id := idOf(k, o); id != "" {
			if seen[id] {
				continue
			}
			seen[id] = true
		}
		out = append(out, o)
	}
	return out
}

func keyValues(k *Kind, obj map[string]any) []string {
	var out []string
	for _, w := range k.NaturalKey {
		v, _ := Get(obj, strings.Split(w, "."))
		out = append(out, keyString(v))
	}
	return out
}

func describeKey(k *Kind, vals []string) string {
	var parts []string
	for i, w := range k.NaturalKey {
		parts = append(parts, fmt.Sprintf("%s=%q", w, vals[i]))
	}
	return strings.Join(parts, ", ")
}

func listOrNone(ss []string) string {
	if len(ss) == 0 {
		return "none"
	}
	return strings.Join(ss, ", ")
}

func keyString(v any) string {
	switch t := Normalize(v).(type) {
	case nil:
		return ""
	case string:
		return t
	default:
		return fmt.Sprint(t)
	}
}

// ---------------------------------------------------------------- Update

// Update (rule 2, G-Q1): fresh read, reset every dropped managed path to its
// default, deep-merge the new inputs' managed paths onto it, full PUT.
// Unmanaged fields keep their live values; read-only fields are not sent.
func (e *Engine) Update(ctx context.Context, k *Kind, id string, oldInputs, newInputs resource.PropertyMap) (resource.PropertyMap, error) {
	oldInputs = fromState(k, oldInputs)
	ctx = e.scoped(ctx, newInputs)
	if k.IsOrdering() {
		return e.updateSite(ctx, k, id, newInputs)
	}
	if k.Writer != nil {
		return e.updateThroughWriter(ctx, k, id, newInputs)
	}
	defer e.lockWrites(k)()
	raw, err := e.ParseID(k, id)
	if err != nil {
		return nil, err
	}
	ow, err := ToWire(k, oldInputs)
	if err != nil {
		return nil, err
	}
	nw, err := ToWire(k, newInputs)
	if err != nil {
		return nil, err
	}
	if hasUnknown(nw) {
		return nil, errors.New("update: inputs hold unknown values")
	}
	var live map[string]any
	if k.IsSingleton() && k.KeyedBySite {
		// Stored by its site: the one document of the site, by its own id.
		live, err = e.single(ctx, k)
		raw = idOf(k, live)
	} else {
		live, err = e.fetch(ctx, k, raw)
	}
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, fmt.Errorf("%s %s is gone from the controller; run `pulumi refresh`", k.Token, id)
		}
		return nil, err
	}
	if err := e.checkVariant(k, live); err != nil {
		return nil, err
	}
	var body map[string]any
	if k.Replace {
		body = ReplaceBody(k, live, ow, nw)
	} else if body, err = MergeBody(k, live, ow, nw); err != nil {
		return nil, err
	}
	if k.Variant != nil {
		body[k.Variant.Field] = k.Variant.Value
	}
	resp, err := e.bind(k).Update(ctx, k, raw, body)
	if err != nil {
		return nil, err
	}
	obj := firstObject(resp)
	if idOf(k, obj) != raw {
		if fresh, err := e.fetch(ctx, k, raw); err == nil {
			obj = fresh
		} else {
			obj = body
		}
	}
	return e.withSite(ctx, e.outputs(k, obj, nw), newInputs), nil
}

// MergeBody builds the PUT body: the live object without read-only fields,
// every dropped managed path set to its default, then the new inputs' managed
// paths on top.
func MergeBody(k *Kind, live, olds, news map[string]any) (map[string]any, error) {
	body := DeepCopy(live).(map[string]any)
	stripReadOnly(k.Fields, body)
	if v, ok := live[k.IDField]; ok {
		body[k.IDField] = v // the id travels with the object
	}
	for _, p := range Dropped(k, olds, news) {
		f := FieldAt(k, p)
		if f == nil || f.ReadOnly || f.OutputOnly {
			continue
		}
		if !f.HasDefault() {
			return nil, fmt.Errorf("%s was removed from the program, but it has no known default to reset it to (G-Q1)", propPath(k, p))
		}
		d, err := f.DefaultValue()
		if err != nil {
			return nil, err
		}
		Set(body, p, d)
	}
	for _, p := range LeafPaths(k, news) {
		v, _ := Get(news, p)
		Set(body, p, DeepCopy(v))
	}
	return body, nil
}

// ReplaceBody builds a replace kind's PUT body: the new inputs as declared,
// and every other input the live object holds and the old inputs did not
// manage, at its live value (read through its declared shape, so no
// response-only subfield is sent). An input the program dropped (in the old
// inputs, not the new) is left out: the console resets it. Output-only and
// read-only fields are never sent.
func ReplaceBody(k *Kind, live, olds, news map[string]any) map[string]any {
	body := DeepCopy(news).(map[string]any)
	for _, w := range sortedKeys(k.Fields) {
		f := k.Fields[w]
		_, declared := news[w]
		_, managed := olds[w]
		lv, ok := live[w]
		if declared || managed || !ok || lv == nil || f.ReadOnly || f.OutputOnly || f.Hidden {
			continue
		}
		pv := fromWire(f, lv, Path{w}, nil)
		if v, err := toWire(f, pv, w); err == nil && !hasUnknown(v) {
			body[w] = v
		}
	}
	return body
}

func stripReadOnly(fs map[string]*Field, obj map[string]any) {
	for w, v := range obj {
		f := fs[w]
		if f == nil {
			continue // unmodelled: kept as the controller holds it
		}
		if f.ReadOnly {
			delete(obj, w)
			continue
		}
		if m, ok := v.(map[string]any); ok && f.Type == "object" {
			stripReadOnly(f.Fields, m)
		}
	}
}

// ---------------------------------------------------------------- Delete

// Delete deletes the object; one already gone counts as deleted.
// A singleton or a release kind (Kind.Releases) is released: no call, the
// live object stays as it is, and a warning says so (§S2.8;
// docs/design/device-take-over.md §1). A variant kind is checked first, so a rule whose
// discriminator changed outside Pulumi is never deleted through this token.
func (e *Engine) Delete(ctx context.Context, k *Kind, id string, inputs resource.PropertyMap) error {
	ctx = e.scoped(ctx, inputs)
	if k.IsOrdering() {
		e.warn("%s %s released: the site's order is left as it is", k.Token, id)
		return nil
	}
	defer e.lockWrites(k)()
	raw, err := e.ParseID(k, id)
	if err != nil {
		return err
	}
	if k.Releases() {
		e.warn("%s %s released: removed from the stack, the controller keeps its current values", k.Token, id)
		return nil
	}
	if k.Variant != nil {
		live, err := e.fetch(ctx, k, raw)
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := e.checkVariant(k, live); err != nil {
			return err
		}
	}
	_, err = e.bind(k).Delete(ctx, k, raw)
	return err
}

func jsonUnmarshal(b []byte, v any) error {
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.UseNumber()
	return dec.Decode(v)
}
