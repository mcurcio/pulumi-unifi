// Package engine is the one resource engine of the engine-served kinds
// (docs/design/private-binding.md §S2.2, L3): rules 1-3 and G-Q1 of the frame,
// Check, Diff, import by natural key, the stored id, and the Kind facts
// (collection or singleton shape, the pinned variant, the merge strategy of a
// field), over the generated surface (surface.json). It serves the private
// kinds (v2, classic) and the official engine-served kinds (AclRuleOrdering)
// with one lifecycle. It knows nothing about HTTP, paths, envelopes or which
// API it talks to: a Binding per Kind.API does the wire calls, and the
// stored-id prefix comes from Binding.API().
package engine

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// The APIs a kind can be served by (Kind.API); each has its own Binding.
const (
	APIOfficial = "official" // the Integration API (/proxy/network/integration/v1/...)
	APIV2       = "v2"       // the Network app's v2 API (/v2/api/site/{site}/...)
	APIClassic  = "classic"  // the Network app's classic API (/api/s/{site}/...)
)

// Surface is surface.json: every kind the engine serves, each tagged with the
// API that serves it (the official collections and singletons, and the
// model kinds), and every function. The contract compiles it
// (provider/pkg/contract Surface, from contract/ and bindings/); the engine
// reads only this (design §3). It is a gitignored build artifact.
type Surface struct {
	// Source records the pins the model kinds were built from.
	Source SurfaceSource `json:"source"`
	Kinds  []*Kind       `json:"kinds"`
	// Functions are the engine-served functions that are not a kind's
	// getter (function.go).
	Functions []*Function `json:"functions,omitempty"`
}

// SurfaceSource is the pin the surface was generated for.
type SurfaceSource struct {
	UOSVersion     string `json:"uosVersion,omitempty"`
	NetworkVersion string `json:"networkVersion,omitempty"`
}

// Kind is one engine-served kind, as the engine and its binding need it.
type Kind struct {
	Token string `json:"token"` // unifi:network:<Name>, or an official token
	// Getter is the token of the kind's getter function (get<Name>; docs/
	// design/public-surface.md §6.3), which dispatch routes to Engine.Get
	// as it routes Token to the lifecycle. Set by the one generate path.
	Getter string `json:"getter,omitempty"`
	Kind   string `json:"kind"` // the model's kind name ("qos-rules"); empty for an official kind
	API    string `json:"api"`  // APIOfficial, APIV2 or APIClassic: the binding that serves it
	// Paths are relative to the API's site base (v2: /v2/api/site/{site}/;
	// official: the Integration API root, with {siteId}). ItemPath holds
	// "{id}" ("{siteId}" for a kind keyed by its site).
	Collection string `json:"collection"`
	ListPath   string `json:"listPath"`
	ItemPath   string `json:"itemPath"`
	CreatePath string `json:"createPath"`
	ItemGet    bool   `json:"itemGet"`
	ListGet    bool   `json:"listGet"`
	CreateList bool   `json:"createList,omitempty"`
	IDField    string `json:"idField"`
	Envelope   string `json:"envelope"`
	// NaturalKey lists wire paths (rule 3). Empty for a singleton.
	NaturalKey []string `json:"naturalKey"`
	// Shape is "collection" (empty) or "singleton": one document per site,
	// that Create adopts and Delete releases (private-binding.md §S2.5,
	// §S2.8).
	Shape string `json:"shape,omitempty"`
	// KeyedBySite marks a singleton named by its site (docs/design/public-
	// surface.md §3.1): stored as the site's id, imported by the site's name
	// or id, whatever backend serves it. With a leadingBlock field it is an
	// ordering (AclRuleOrdering): read and written on ItemPath with the
	// site's id, with a siteId input (replace on change). Without one it is
	// the site's one document of a settings section, which ListPath answers
	// and IDField names on the wire. A singleton not keyed by its site is
	// stored by its document id (IDField).
	KeyedBySite bool `json:"keyedBySite,omitempty"`
	// SingletonKey is the settings section name ("ntp"): accepted as a
	// legacy import id of a document singleton, never documented.
	SingletonKey string `json:"singletonKey,omitempty"`
	// Variant pins one discriminator value (the G-Q4 variant exception,
	// §S2.7): sent on create and update, kept in lists and natural-key
	// lookups, checked on every read. The discriminator is not a Field.
	Variant *Variant `json:"variant,omitempty"`
	// CreateDefaults are wire values sent on create when the inputs lack
	// them, never managed afterwards (§S2.7, `acl_index`).
	CreateDefaults map[string]json.RawMessage `json:"createDefaults,omitempty"`
	// OfficialTokens names the official tokens that serve the kind's other
	// variants, for the changed-variant error.
	OfficialTokens []string `json:"officialTokens,omitempty"`
	// VersionPolicy is VersionExact for a kind whose source carries no
	// compatibility guarantee (gen sets it on every model-sourced kind): it is
	// served only on the Network version the surface was built for
	// (docs/design/public-surface.md §5.2). Empty: no version coupling.
	VersionPolicy string `json:"versionPolicy,omitempty"`
	// Replace marks an object of the official API, whose PUT replaces it
	// whole (measured: a field the body leaves out goes back to its
	// default). Its fields are its contract's. Its lifecycle keeps the wire
	// the framework sent for it (docs/design/contract-first.md §8 step 4):
	//   - an update PUTs the inputs only: the managed ones as declared, every
	//     other input at its live value, a dropped one left out (the console
	//     resets it to its own default, so it needs no recorded default),
	//     output-only fields never;
	//   - a create's answer is the new object (no read-back);
	//   - the natural key is a lookup key (an import or a getter names the
	//     object by it), which the console does not keep unique, so a create
	//     never refuses a duplicate;
	//   - an import resolves its id (by id or natural key, in the
	//     collection) and then reads the item;
	//   - a refresh keeps a managed input the console does not return.
	Replace bool `json:"replace,omitempty"`
	// DeleteQuery is the query a replace kind's DELETE carries (the wire's
	// own parameters, at the values the framework sent: a broadcast's and a
	// network's force=false).
	DeleteQuery map[string]string `json:"deleteQuery,omitempty"`
	// Create is how Create meets the controller's object
	// (docs/design/device-take-over.md §2): empty (CreateMake) posts a new
	// object; CreateTakeOverOnly takes over the one object the controller
	// already holds with the natural key and never posts. A singleton's
	// create adopts its document whatever this says.
	Create string `json:"create,omitempty"`
	// Delete is how Delete meets it: empty (DeleteDelete) deletes the
	// object; DeleteRelease drops it from the stack and sends nothing (the
	// controller keeps it as it is). A singleton is always released.
	Delete string `json:"delete,omitempty"`
	// Writer is the kind as the API that writes it knows it, when the API
	// that reads it (API) has no write for it. It is a full Kind of its own
	// API (paths, id field, envelope, wire field names, version policy),
	// with no token and no getter. Its NaturalKey lists, in this kind's
	// NaturalKey order, the wire path of each key on its API: Update finds
	// the writer's object by the key's value, never by this kind's id (no
	// binding receives another API's id). Its Fields are the writable fields
	// only, by their wire names on its API, with this kind's Property names.
	// Nil: the kind writes through its own API.
	Writer *Kind             `json:"writer,omitempty"`
	Fields map[string]*Field `json:"fields"` // by wire name; the id field is not here
}

// Shapes of a kind.
const (
	ShapeCollection = "collection"
	ShapeSingleton  = "singleton"
)

// IsSingleton says whether the kind is one document per site.
func (k *Kind) IsSingleton() bool { return k.Shape == ShapeSingleton }

// The create and delete behaviours of a kind (Kind.Create, Kind.Delete).
const (
	CreateMake         = ""             // post a new object
	CreateTakeOverOnly = "takeOverOnly" // take over the object with the natural key; never post one
	DeleteDelete       = ""             // delete the object on the controller
	DeleteRelease      = "release"      // forget it; the controller keeps it
)

// TakesOverOnly says whether Create takes over an existing object and never
// makes one.
func (k *Kind) TakesOverOnly() bool { return k.Create == CreateTakeOverOnly }

// Releases says whether Delete only drops the object from the stack (a
// singleton, or a kind whose Delete is DeleteRelease).
func (k *Kind) Releases() bool { return k.IsSingleton() || k.Delete == DeleteRelease }

// Variant is a pinned discriminator value.
type Variant struct {
	Field string `json:"field"`
	Value string `json:"value"`
}

// Field is one field of an exposed kind.
type Field struct {
	Wire     string `json:"wire,omitempty"`
	Property string `json:"property,omitempty"`
	// Type is the model type (string|int|number|bool|uuid|enum|array|object|
	// map|date|datetime|any).
	Type        string            `json:"type"`
	Enum        []string          `json:"enum,omitempty"`
	Items       *Field            `json:"items,omitempty"`
	Values      *Field            `json:"values,omitempty"`
	Fields      map[string]*Field `json:"fields,omitempty"`
	Pattern     string            `json:"pattern,omitempty"`
	Constraints *Constraints      `json:"constraints,omitempty"`
	Required    bool              `json:"required,omitempty"`
	// Default is the value a dropped field resets to (G-Q1): the model's
	// decoded default, or an overrides `defaults:` entry. Nullable fields
	// (Java Optional<>) reset to null when they have no other default.
	Default     json.RawMessage `json:"default,omitempty"`
	Nullable    bool            `json:"nullable,omitempty"`
	ReadOnly    bool            `json:"readOnly,omitempty"`
	Secret      bool            `json:"secret,omitempty"`
	CreateOnly  bool            `json:"createOnly,omitempty"`
	NotReturned bool            `json:"notReturned,omitempty"`
	// OutputOnly: owned by the server; an output, never an input, and kept at
	// its live value in a PUT body (unlike ReadOnly, which is not sent).
	OutputOnly bool `json:"outputOnly,omitempty"`
	// Hidden: a controller-internal field (kinds.yaml hidden:). Never a
	// property, an input or an output; it stays in the kind so a PUT body
	// treats it as modelled (read-only stripped, else the live value kept).
	Hidden bool `json:"hidden,omitempty"`
	// Legacy lists former property names of the field (a kinds.yaml
	// rename), still read from existing state so it migrates in place.
	Legacy []string `json:"legacy,omitempty"`
	// Discriminator and Variants make a union (Type TypeUnion, a function
	// result's): the wire field that tells the variants apart, and each
	// variant's object shape by that field's value.
	Discriminator string            `json:"discriminator,omitempty"`
	Variants      map[string]*Field `json:"variants,omitempty"`
	// Const is the one value of a constant input (the discriminator a
	// variant resource pins, which its SDK sets). It is the kind's
	// Variant: an import reads it back and Check refuses another value.
	Const string `json:"const,omitempty"`
	// Set: an order-free list (the console answers it in an order of its
	// own), so the same members in another order are no change.
	Set bool `json:"set,omitempty"`
	// Merge is how the declared value meets the live one on write: empty
	// (MergeReplace, the declared value replaces the live one) or
	// MergeLeadingBlock (a list of ids that forms the leading block of the
	// live order; private-binding.md §S2.5).
	Merge string `json:"merge,omitempty"`
}

// Merge strategies of a field.
const (
	MergeReplace      = "replace"
	MergeLeadingBlock = "leadingBlock"
)

// Constraints are the checkable validation facts.
type Constraints struct {
	MinLen   *int64   `json:"minLen,omitempty"`
	MaxLen   *int64   `json:"maxLen,omitempty"`
	MinItems *int64   `json:"minItems,omitempty"`
	MaxItems *int64   `json:"maxItems,omitempty"`
	Min      *float64 `json:"min,omitempty"`
	Max      *float64 `json:"max,omitempty"`
	NonEmpty bool     `json:"nonEmpty,omitempty"`
}

// HasDefault says whether a dropped field has a value to reset to.
func (f *Field) HasDefault() bool { return len(f.Default) > 0 || f.Nullable }

// DefaultValue is the reset value (nil for a nullable field without one).
func (f *Field) DefaultValue() (any, error) {
	if len(f.Default) == 0 {
		return nil, nil
	}
	var v any
	if err := json.Unmarshal(f.Default, &v); err != nil {
		return nil, fmt.Errorf("default of %s: %w", f.Wire, err)
	}
	return v, nil
}

// ParseSurface reads surface.json and indexes it.
func ParseSurface(b []byte) (*Surface, error) {
	s := &Surface{}
	if len(strings.TrimSpace(string(b))) == 0 {
		return s, nil
	}
	if err := json.Unmarshal(b, s); err != nil {
		return nil, fmt.Errorf("parsing surface.json: %w", err)
	}
	for _, k := range s.Kinds {
		if err := checkKind(k); err != nil {
			return nil, fmt.Errorf("surface.json: %w", err)
		}
		fillWire(k.Fields)
		if k.Writer != nil {
			fillWire(k.Writer.Fields)
		}
	}
	for _, f := range s.Functions {
		if err := checkFunction(f); err != nil {
			return nil, fmt.Errorf("surface.json: %w", err)
		}
		fillWire(f.Result.Fields)
	}
	return s, nil
}

// checkKind checks the facts the engine relies on.
func checkKind(k *Kind) error {
	// The token says nothing about the backend (docs/design/public-surface.md
	// I2, I3): only api routes the kind.
	switch k.API {
	case APIOfficial, APIV2, APIClassic:
	default:
		return fmt.Errorf("%s has api %q (want %s, %s or %s)", k.Token, k.API, APIOfficial, APIV2, APIClassic)
	}
	for _, f := range k.Fields {
		switch f.Merge {
		case "", MergeReplace:
		case MergeLeadingBlock:
			if !k.KeyedBySite {
				return fmt.Errorf("%s.%s: a leadingBlock field needs a singleton keyed by its site", k.Token, f.Property)
			}
		default:
			return fmt.Errorf("%s.%s has merge %q", k.Token, f.Property, f.Merge)
		}
	}
	switch k.Shape {
	case "", ShapeCollection:
		if k.KeyedBySite {
			return fmt.Errorf("%s: only a singleton is keyed by its site", k.Token)
		}
	case ShapeSingleton:
		if len(k.NaturalKey) != 0 || k.Variant != nil {
			return fmt.Errorf("singleton %s has a natural key or a variant", k.Token)
		}
		if k.IsOrdering() {
			// One leadingBlock list of ids.
			lb := k.LeadingBlock()
			if !k.ItemGet || !strings.Contains(k.ItemPath, "{siteId}") || k.IDField != "" || len(k.Fields) != 1 || lb == nil ||
				lb.Type != "array" || lb.Items == nil || lb.Items.Type != "string" {
				return fmt.Errorf("singleton %s keyed by its site needs an item GET on a {siteId} path, no id field, "+
					"and exactly one field: a leadingBlock list of string ids", k.Token)
			}
			return nil
		}
		if !k.ListGet {
			return fmt.Errorf("singleton %s needs a list path", k.Token)
		}
	default:
		return fmt.Errorf("%s has shape %q", k.Token, k.Shape)
	}
	if k.IDField == "" || k.IDParam() == "" {
		return fmt.Errorf("%s has no id field or item path", k.Token)
	}
	if k.Replace && (k.API != APIOfficial || !k.ItemGet || !k.ListGet || k.CreateList || k.IsSingleton()) {
		return fmt.Errorf("%s: a replace kind is a collection with an item GET and a list", k.Token)
	}
	if len(k.DeleteQuery) > 0 && !k.Replace {
		return fmt.Errorf("%s: only a replace kind names a delete query", k.Token)
	}
	if v := k.Variant; v != nil {
		// The discriminator is no field, or (a replace kind) the constant
		// input that is the variant.
		f := k.Fields[v.Field]
		if v.Field == "" || v.Value == "" || f != nil && (!k.Replace || f.Const != v.Value) {
			return fmt.Errorf("%s variant %+v is incomplete or still a field", k.Token, *v)
		}
	}
	for w, f := range k.Fields {
		if f.Const != "" && (k.Variant == nil || w != k.Variant.Field) {
			return fmt.Errorf("%s.%s: a constant field is the kind's variant", k.Token, f.Property)
		}
	}
	return checkLifecycle(k)
}

// reIDParam matches the id parameter an item path ends in.
var reIDParam = regexp.MustCompile(`\{([A-Za-z]+)\}$`)

// IDParam is the item path's id parameter: "{id}", or, for an official kind,
// the parameter its last segment is (the official paths name it,
// "{dnsPolicyId}"); "" when the item path has none.
func (k *Kind) IDParam() string {
	if strings.Contains(k.ItemPath, "{id}") {
		return "{id}"
	}
	if m := reIDParam.FindStringSubmatch(k.ItemPath); k.API == APIOfficial && m != nil && m[1] != "siteId" {
		return m[0]
	}
	return ""
}

// IsOrdering says whether the kind is a site's ordering: a singleton keyed by
// its site whose one field is a leadingBlock list of ids.
func (k *Kind) IsOrdering() bool { return k.KeyedBySite && k.LeadingBlock() != nil }

// LeadingBlock returns the kind's leadingBlock field, or nil.
func (k *Kind) LeadingBlock() *Field {
	for _, w := range sortedKeys(k.Fields) {
		if k.Fields[w].Merge == MergeLeadingBlock {
			return k.Fields[w]
		}
	}
	return nil
}

// VersionExact is the versionPolicy of a kind served on one Network version.
const VersionExact = "exact"

func fillWire(fs map[string]*Field) {
	for w, f := range fs {
		if f.Wire == "" {
			f.Wire = w
		}
		fillWire(f.Fields)
		for it := f.Items; it != nil; it = it.Items {
			fillWire(it.Fields)
			for _, v := range it.Variants {
				fillWire(v.Fields)
			}
		}
		if f.Values != nil {
			fillWire(f.Values.Fields)
		}
		for _, v := range f.Variants {
			fillWire(v.Fields)
		}
	}
}

// Find returns the kind with this token, or nil.
func (s *Surface) Find(token string) *Kind {
	for _, k := range s.Kinds {
		if k.Token == token {
			return k
		}
	}
	return nil
}

// FindGetter returns the kind whose getter function has this token, or nil.
func (s *Surface) FindGetter(token string) *Kind {
	if token == "" {
		return nil
	}
	for _, k := range s.Kinds {
		if k.Getter == token {
			return k
		}
	}
	return nil
}

// Tokens lists the surface's tokens, sorted.
func (s *Surface) Tokens() []string {
	out := make([]string, 0, len(s.Kinds))
	for _, k := range s.Kinds {
		out = append(out, k.Token)
	}
	sort.Strings(out)
	return out
}

// VersionCoupled lists the tokens of the kinds whose versionPolicy is exact,
// sorted.
func (s *Surface) VersionCoupled() []string {
	var out []string
	for _, k := range s.Kinds {
		if k.VersionPolicy == VersionExact {
			out = append(out, k.Token)
		}
	}
	sort.Strings(out)
	return out
}

// byProperty indexes fields by Pulumi property name.
func byProperty(fs map[string]*Field) map[string]*Field {
	out := make(map[string]*Field, len(fs))
	for _, f := range fs {
		for _, l := range f.Legacy {
			out[l] = f
		}
	}
	for _, f := range fs {
		out[f.Property] = f
	}
	return out
}

// sortedKeys returns a map's keys in order.
func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
