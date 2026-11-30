package regression

import (
	"fmt"
	"strings"
	"testing"
)

// ModelKind is an engine-served model kind (private v2 or classic) as data.
// Its wire names are the model's (snake_case for most), not the schema's, so
// the expected wire values are given separately from the inputs: the check is
// independent of the provider's own name mapping. modelSuite derives the
// whole CRUDFixture from it.
type ModelKind struct {
	Token string
	Store Store
	// Create and Update are the inputs (schema names) of the two steps.
	Create, Update Values
	// WantCreate and WantUpdate are the wire values (dotted paths) after
	// each step; a nil value means absent or null (a dropped input reset).
	WantCreate, WantUpdate Values
	// Drift sets one managed field behind the provider's back (wire names,
	// at a value Update does not have); DriftField is its schema property.
	Drift      Values
	DriftField string
	// Unmanaged sets fields the program never declares, before the update
	// (wire names), which the update must keep; nil with NoUnmanaged.
	Unmanaged   map[string]any
	NoUnmanaged string
	// ImportID is the documented import id (nil: the id).
	ImportID func(l *Live, id string) string
	// Name is the wire field carrying the run's prefix (for the sweep).
	Name string
}

// modelSuite is the crud suite of a model kind.
func modelSuite(name string, k ModelKind) *Suite {
	if k.Drift == nil || k.DriftField == "" {
		panic("regression: " + name + ": Drift and DriftField are required")
	}
	set := func(fields Values) func(l *Live, t testing.TB, id string) {
		return func(l *Live, t testing.TB, id string) {
			k.Store.Put(l, t, id, func(o map[string]any) { setPaths(o, fields(l)) })
		}
	}
	fx := CRUDFixture{
		Token:  k.Token,
		Create: k.Create, Update: k.Update,
		Get:        func(l *Live, t testing.TB, id string) (map[string]any, bool) { return k.Store.Get(l, t, id) },
		WantCreate: k.WantCreate, WantUpdate: k.WantUpdate,
		Drift:      set(k.Drift),
		DriftField: k.DriftField,
		// Undo puts the drifted wire fields back at their updated values.
		Undo: set(func(l *Live) map[string]any {
			back := map[string]any{}
			for f := range k.Drift(l) {
				back[f] = k.WantUpdate(l)[f]
			}
			return back
		}),
		Remove: func(l *Live, t testing.TB, id string) {
			if code := k.Store.Delete(l, t, id); code/100 != 2 {
				t.Fatalf("raw DELETE of %s %s: %d", k.Token, id, code)
			}
		},
		NoUnmanaged: k.NoUnmanaged,
		ImportID:    k.ImportID,
		Sweep: func(l *Live, t testing.TB) {
			field := k.Name
			if field == "" {
				field = "name"
			}
			for _, o := range k.Store.List(l, t) {
				if n, _ := o[field].(string); strings.HasPrefix(n, l.Prefix) {
					code := k.Store.Delete(l, t, k.Store.ID(o))
					t.Errorf("swept leftover %s %s (%s): %d", k.Token, k.Store.ID(o), n, code)
				}
			}
		},
	}
	if k.Unmanaged != nil {
		fx.Unmanaged = &Unmanaged{Set: set(Fixed(k.Unmanaged)), Want: Fixed(k.Unmanaged)}
	}
	return crudSuite(name, fx)
}

// byName is an ImportID: the kind's natural key, the name Update declares.
func byName(update Values) func(l *Live, _ string) string {
	return func(l *Live, _ string) string { return fmt.Sprint(update(l)["name"]) }
}

// setPaths sets dotted wire paths in o (creating the nested objects).
func setPaths(o map[string]any, fields map[string]any) {
	for p, v := range fields {
		cur := o
		parts := strings.Split(p, ".")
		for _, k := range parts[:len(parts)-1] {
			next, ok := cur[k].(map[string]any)
			if !ok {
				next = map[string]any{}
				cur[k] = next
			}
			cur = next
		}
		cur[parts[len(parts)-1]] = v
	}
}
