// Package contract is the committed, hand-reviewed public API of the provider
// and its wire mapping (docs/design/contract-first.md §4):
//
//	contract/provider.yaml     the package, its config and the pinned versions
//	contract/<module>.yaml     one domain module: resources, functions, types
//	bindings/<module>.yaml     the wire facts of that module, keyed by public name
//
// It loads and validates both (contract.schema.json, bindings.schema.json),
// lints their separation (C2: a contract file names no wire fact, a binding
// names no public fact but the name it binds), emits schema.json from the
// contract (C1) and compiles the runtime inputs from contract + bindings: the
// engine surface (surface.json's kinds and functions).
//
// Since contract-first.md §8 step 2 it is the only author of the public API;
// since step 5 the engine is the only runtime, so the surface is the only
// runtime input.
package contract

import (
	"fmt"
	"strconv"

	"gopkg.in/yaml.v3"
)

// Package is a loaded contract with its bindings.
type Package struct {
	Provider *Provider
	// Modules by module name (index, network, ...).
	Modules map[string]*Module
	// Bindings by module name.
	Bindings map[string]*BindingModule
}

// Provider is contract/provider.yaml.
type Provider struct {
	Name              string    `yaml:"name"`
	DisplayName       string    `yaml:"displayName"`
	Description       string    `yaml:"description"`
	Keywords          []string  `yaml:"keywords"`
	Homepage          string    `yaml:"homepage"`
	License           string    `yaml:"license"`
	Repository        string    `yaml:"repository"`
	PluginDownloadURL string    `yaml:"pluginDownloadURL"`
	Publisher         string    `yaml:"publisher"`
	Language          yaml.Node `yaml:"language"` // per-language SDK settings, emitted in this key order
	Versions          Versions  `yaml:"versions"`
	// ProviderDescription describes the provider resource itself.
	ProviderDescription string `yaml:"providerDescription"`
	// SiteInput holds the descriptions of the common optional siteId input
	// that every siteScoped resource and function takes.
	SiteInput SiteInput               `yaml:"siteInput"`
	Config    map[string]*ConfigEntry `yaml:"config"`
}

// Versions are the pins a release is built and tested for.
type Versions struct {
	Network string `yaml:"network"`
	UOS     string `yaml:"uos"`
}

// SiteInput is the text of the common siteId input.
type SiteInput struct {
	Resource string `yaml:"resource"`
	Function string `yaml:"function"`
}

// ConfigEntry is one provider configuration key.
type ConfigEntry struct {
	Type        string   `yaml:"type"`
	Description string   `yaml:"description"`
	Secret      bool     `yaml:"secret,omitempty"`
	Env         []string `yaml:"env,omitempty"`
}

// Module is contract/<module>.yaml.
type Module struct {
	Module    string               `yaml:"module"`
	Resources map[string]*Resource `yaml:"resources,omitempty"`
	Functions map[string]*Function `yaml:"functions,omitempty"`
	Types     map[string]*Type     `yaml:"types,omitempty"`
}

// Resource is one managed kind.
type Resource struct {
	Description string   `yaml:"description,omitempty"`
	Aliases     []string `yaml:"aliases,omitempty"`
	// SiteScoped: the resource takes the common optional siteId input.
	SiteScoped bool `yaml:"siteScoped,omitempty"`
	// Shape is empty (a collection) or "singleton": one object per site.
	Shape string `yaml:"shape,omitempty"`
	// KeyedBySite: a singleton whose id is its site's.
	KeyedBySite bool `yaml:"keyedBySite,omitempty"`
	// Create is empty (a create makes a new object) or "takeOverOnly": a
	// create takes over the object the controller already holds with the
	// natural key and never makes one (docs/design/device-take-over.md §2;
	// compiled to engine.Kind.Create). It needs a naturalKey.
	Create string `yaml:"create,omitempty"`
	// Delete is empty (a delete deletes the object) or "release": a delete
	// drops it from the stack and the controller keeps it (engine.Kind.Delete).
	Delete string `yaml:"delete,omitempty"`
	// NaturalKey names the fields an import by name matches.
	NaturalKey []string `yaml:"naturalKey,omitempty"`
	// Getter is the name of the function that reads one of these.
	Getter string `yaml:"getter,omitempty"`
	Fields Fields `yaml:"fields"`
}

// Function is one function (a getter or a list).
type Function struct {
	Description string `yaml:"description,omitempty"`
	SiteScoped  bool   `yaml:"siteScoped,omitempty"`
	// TypedInputs emits the inputs as an explicitly typed object (the form
	// the engine getters were generated in; no SDK differs on it).
	TypedInputs bool   `yaml:"typedInputs,omitempty"`
	Inputs      Fields `yaml:"inputs,omitempty"`
	// Returns is the result type. A list (list<Plural>) returns its items:
	// a <Singular>Page whose one field is ItemsField (IsItemsPage), every
	// row of the collection; how the console pages it is no public fact.
	Returns string `yaml:"returns"`
}

// ItemsField is the one field of a list's result: the list of its items.
const ItemsField = "items"

// IsItemsPage says whether t is a list's result: an object type whose one
// field is ItemsField, a required list.
func IsItemsPage(t *Type) bool {
	if t == nil || t.Enum != "" || t.Fields.Len() != 1 {
		return false
	}
	f := t.Fields.Get(ItemsField)
	return f != nil && f.Type == "list" && f.Items != nil && f.Required
}

// Type is a named object type (Fields) or an enum (Enum + Values).
type Type struct {
	Description string `yaml:"description,omitempty"`
	// Enum is the underlying type of an enum: string or integer.
	Enum   string      `yaml:"enum,omitempty"`
	Values []EnumValue `yaml:"values,omitempty"`
	Fields Fields      `yaml:"fields,omitempty"`
	// FieldsOf names an object type of the same module whose fields this
	// type has: the same fields, in the same order, with the same text (a
	// list item that answers what the getter answers: <X>Summary of
	// <X>Result). Load copies them into Fields, so every reader sees them;
	// their description locations stay the source's (DocLocations).
	FieldsOf string `yaml:"fieldsOf,omitempty"`
}

// EnumValue is one value of an enum.
type EnumValue struct {
	Name        string `yaml:"name,omitempty"`
	Value       any    `yaml:"value"`
	Description string `yaml:"description,omitempty"`
}

// Field is one property of a resource, a function's input or a type.
//
// Type is a primitive (string, integer, number, boolean, any), list (with
// Items) or a named type (Name in the same module, module:Name in another);
// a union names its member types in OneOf instead, with the member property
// that tells them apart in Discriminator.
type Field struct {
	Type          string   `yaml:"type,omitempty"`
	Items         *Field   `yaml:"items,omitempty"`
	OneOf         []string `yaml:"oneOf,omitempty"`
	Discriminator string   `yaml:"discriminator,omitempty"`
	Description   string   `yaml:"description,omitempty"`
	// Required: a required input (a resource or function), or a property
	// always present (a type, or an output-only resource field).
	Required bool `yaml:"required,omitempty"`
	// OutputRequired overrides Required on a resource's output side.
	OutputRequired *bool `yaml:"outputRequired,omitempty"`
	OutputOnly     bool  `yaml:"outputOnly,omitempty"`
	// Const and Default are input facts on a resource field (a type field
	// keeps them on its one side).
	Const           any  `yaml:"const,omitempty"`
	Default         any  `yaml:"default,omitempty"`
	ReplaceOnChange bool `yaml:"replaceOnChange,omitempty"`
	Secret          bool `yaml:"secret,omitempty"`
	// Ordering marks a list of ids that orders other objects: leadingBlock
	// (the list is the leading block of the live order).
	Ordering string `yaml:"ordering,omitempty"`
	// Set marks an order-free list: the console answers it in an order of
	// its own, and the same members in another order are no change.
	Set bool `yaml:"set,omitempty"`
	// Output replaces the field's output-side shape on a resource, where the
	// output differs from the input.
	Output *Field `yaml:"output,omitempty"`
}

// Fields is an ordered map of fields: the order is the declaration order,
// which is the order a resource's required inputs are listed in.
type Fields struct {
	names []string
	m     map[string]*Field
}

// Names lists the fields in declaration order.
func (f Fields) Names() []string { return f.names }

// Get returns a field by name.
func (f Fields) Get(name string) *Field { return f.m[name] }

// IsZero says whether there are no fields (omitempty).
func (f Fields) IsZero() bool { return len(f.names) == 0 }

// Len is the number of fields.
func (f Fields) Len() int { return len(f.names) }

// Add appends a field; a second field of the same name is an error.
func (f *Fields) Add(name string, fl *Field) error {
	if f.m == nil {
		f.m = map[string]*Field{}
	}
	if _, dup := f.m[name]; dup {
		return fmt.Errorf("field %q is declared twice", name)
	}
	f.names = append(f.names, name)
	f.m[name] = fl
	return nil
}

// UnmarshalYAML keeps the declaration order.
func (f *Fields) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: fields must be a mapping", n.Line)
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		fl := &Field{}
		if err := n.Content[i+1].Decode(fl); err != nil {
			return err
		}
		if err := f.Add(n.Content[i].Value, fl); err != nil {
			return fmt.Errorf("line %d: %w", n.Content[i].Line, err)
		}
	}
	return nil
}

// MarshalYAML writes the fields in declaration order.
func (f Fields) MarshalYAML() (any, error) {
	n := &yaml.Node{Kind: yaml.MappingNode}
	for _, name := range f.names {
		v := &yaml.Node{}
		if err := v.Encode(f.m[name]); err != nil {
			return nil, err
		}
		n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: name}, v)
	}
	return n, nil
}

// BindingModule is bindings/<module>.yaml: the wire facts of a module.
type BindingModule struct {
	Module    string                      `yaml:"module"`
	Resources map[string]*KindBinding     `yaml:"resources,omitempty"`
	Functions map[string]*FunctionBinding `yaml:"functions,omitempty"`
	// Docs borrows a description from the pinned spec, by JSON pointer, for
	// a contract location that has no description of our own yet (see
	// DocKey). Every entry is text still to be written in our own words.
	Docs map[string]string `yaml:"docs,omitempty"`
	// PropertyNames binds an official property whose wire name differs from
	// its public name, by public name (one global name map).
	PropertyNames map[string]*PropertyName `yaml:"propertyNames,omitempty"`
}

// PropertyName is the wire side of one renamed official property.
type PropertyName struct {
	Wire string `yaml:"wire"`
	// Legacy lists former public names still read from existing state.
	Legacy []string `yaml:"legacy,omitempty"`
}

// KindBinding binds one resource to the wire; the engine serves it.
type KindBinding struct {
	// Runtime is a former key (the lifecycle that served the kind until
	// contract-first.md §8 step 5): ignored, and read only so a contract
	// from before then still loads (contract-delta's base). The bindings
	// schema refuses it in a new binding.
	Runtime string `yaml:"runtime,omitempty"`
	API     string `yaml:"api"`
	// Kind is the controller's own name for the kind (engine kinds).
	Kind       string `yaml:"kind,omitempty"`
	Collection string `yaml:"collection,omitempty"`
	ListPath   string `yaml:"listPath,omitempty"`
	ItemPath   string `yaml:"itemPath,omitempty"`
	CreatePath string `yaml:"createPath,omitempty"`
	// Verbs are an official collection's operations: create (POST on the
	// collection), read, update (PUT), patch and delete (on the item).
	Verbs []string `yaml:"verbs,omitempty"`
	// DeleteQuery is the query an official collection's DELETE carries (a
	// parameter of the wire's delete, at its frozen value).
	DeleteQuery  map[string]string `yaml:"deleteQuery,omitempty"`
	ItemGet      bool              `yaml:"itemGet,omitempty"`
	ListGet      bool              `yaml:"listGet,omitempty"`
	CreateList   bool              `yaml:"createList,omitempty"`
	IDField      string            `yaml:"idField,omitempty"`
	Envelope     string            `yaml:"envelope,omitempty"`
	SingletonKey string            `yaml:"singletonKey,omitempty"`
	// Variant is the discriminator a variant kind pins on the wire.
	Variant        *Variant              `yaml:"variant,omitempty"`
	CreateDefaults map[string]any        `yaml:"createDefaults,omitempty"`
	OfficialTokens []string              `yaml:"officialTokens,omitempty"`
	VersionPolicy  string                `yaml:"versionPolicy,omitempty"`
	Fields         map[string]*BindField `yaml:"fields,omitempty"`
	// Write binds the kind's writes to another API, for an official
	// collection whose verbs are only read (docs/design/device-take-over.md
	// §2): compiled to engine.Kind.Writer. Nil: the kind writes through api.
	Write *WriteBinding `yaml:"write,omitempty"`
}

// WriteBinding is the wire of a kind's writes on the API that takes them: a
// model kind's binding (api, kind, paths, idField, envelope, verbs, fields,
// versionPolicy), plus the wire path of each natural-key property there.
// Its fields are the writable ones only, each checked against the pinned
// model by conform. A key is an identity the controller sets (a MAC at
// adoption), which the model's field files do not list, so it is a Key
// entry, never a field.
type WriteBinding struct {
	KindBinding `yaml:",inline"`
	// Key maps each of the resource's naturalKey properties to its wire path
	// on this API ({macAddress: mac}).
	Key map[string]string `yaml:"key"`
}

// ContractTyped says whether the binding is a collection of the official
// API whose fields are its contract's (contract-first.md §8 step 4): it
// names its collection, item path, verbs and variant and no fields, and its
// wire names are the contract's (through propertyNames).
func (kb *KindBinding) ContractTyped() bool {
	return len(kb.Verbs) > 0
}

// Variant is a pinned discriminator: its wire field and value.
type Variant struct {
	Field string `yaml:"field"`
	Value string `yaml:"value"`
}

// FunctionBinding binds one function: a read on Path, or (no Path) the
// engine's read of the kind whose getter it is.
type FunctionBinding struct {
	// Runtime is a former key, as KindBinding's.
	Runtime string `yaml:"runtime,omitempty"`
	API     string `yaml:"api,omitempty"`
	Path    string `yaml:"path,omitempty"`
}

// BindField is the wire side of one field of an engine kind, keyed by its
// public name (a hidden field by its internal name).
type BindField struct {
	// Wire is the wire name, when it is not the public one.
	Wire string `yaml:"wire,omitempty"`
	// Type is the wire type (string|int|number|bool|uuid|enum|array|object|
	// map|date|datetime|any).
	Type   string                `yaml:"type"`
	Enum   []string              `yaml:"enum,omitempty"`
	Items  *BindField            `yaml:"items,omitempty"`
	Values *BindField            `yaml:"values,omitempty"`
	Fields map[string]*BindField `yaml:"fields,omitempty"`
	// Pattern is read from a contract written before modelPattern (a base
	// make contract-delta loads); the binding schema no longer takes it.
	Pattern string `yaml:"pattern,omitempty"`
	// ModelPattern: the field's value check is the pinned model's
	// validation pattern, taken at generate and never committed (licence).
	ModelPattern bool         `yaml:"modelPattern,omitempty"`
	Constraints  *Constraints `yaml:"constraints,omitempty"`
	// Default is the wire value a dropped field resets to.
	Default     any  `yaml:"default,omitempty"`
	Nullable    bool `yaml:"nullable,omitempty"`
	ReadOnly    bool `yaml:"readOnly,omitempty"`
	CreateOnly  bool `yaml:"createOnly,omitempty"`
	NotReturned bool `yaml:"notReturned,omitempty"`
	// Hidden: a controller-internal field, never public, kept on write.
	Hidden bool `yaml:"hidden,omitempty"`
	// Legacy lists former public names still read from existing state.
	Legacy []string `yaml:"legacy,omitempty"`
}

// Constraints are the wire's checkable validation facts.
type Constraints struct {
	MinLen   *int64  `yaml:"minLen,omitempty"`
	MaxLen   *int64  `yaml:"maxLen,omitempty"`
	MinItems *int64  `yaml:"minItems,omitempty"`
	MaxItems *int64  `yaml:"maxItems,omitempty"`
	Min      *Number `yaml:"min,omitempty"`
	Max      *Number `yaml:"max,omitempty"`
	NonEmpty bool    `yaml:"nonEmpty,omitempty"`
}

// Number is a bound written in plain decimal (2147483647, not 2.147483647e+09).
type Number float64

// MarshalYAML writes the number in plain decimal.
func (n Number) MarshalYAML() (any, error) {
	return &yaml.Node{Kind: yaml.ScalarNode, Value: strconv.FormatFloat(float64(n), 'f', -1, 64)}, nil
}
