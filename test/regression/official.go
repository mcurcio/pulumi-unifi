package regression

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"testing"
)

// OfficialKind is an official (Integration API) crud kind, framework- or
// engine-served, as
// data. The official API's wire names are the schema's, so the expected wire
// values are the inputs plus the variant's discriminator, and every wire
// check is the kind's item path under the run's site. officialSuite derives
// the whole CRUDFixture from it.
type OfficialKind struct {
	Token string
	// Coll is the collection under the site, e.g. "/dns/policies".
	Coll string
	// Variant is the discriminator on the wire, e.g. {"type": "A_RECORD"}.
	Variant map[string]any
	// Create and Update are the inputs (schema names) of the two steps.
	Create, Update Values
	// Dropped are inputs Create declares and Update leaves out: the update
	// resets them (absent on the wire afterwards).
	Dropped []string
	// Drift is a managed input changed behind the provider's back (one
	// field, at a value Update does not have).
	Drift map[string]any
	// Unmanaged is a set of inputs the program never declares, written
	// behind its back before the update (nil with NoUnmanaged).
	Unmanaged   map[string]any
	NoUnmanaged string
	// Sets are top-level wire fields the API treats as sets (it answers them
	// in an order of its own, measured: broadcastingFrequenciesGHz [2.4, 5]
	// comes back as [5, 2.4]); both sides compare them sorted.
	Sets []string
	// ByName imports by the name input (the natural key) instead of the id.
	ByName bool
	// Owned reports whether a listed object is this run's (for the sweep).
	Owned func(l *Live, o map[string]any) bool
}

// officialSuite is the crud suite of an official kind.
func officialSuite(name string, k OfficialKind) *Suite {
	if len(k.Drift) != 1 {
		panic("regression: " + name + ": Drift must change exactly one field")
	}
	item := func(id string) string { return k.Coll + "/" + id }
	wire := func(in Values) Values {
		return func(l *Live) map[string]any {
			w := map[string]any{}
			for f, v := range k.Variant {
				w[f] = v
			}
			// The inputs are schema names; the object holds wire names.
			for f, v := range wireNames(in(l)).(map[string]any) {
				w[f] = v
			}
			return sortSets(w, k.Sets)
		}
	}
	set := func(fields Values) func(l *Live, t testing.TB, id string) {
		return func(l *Live, t testing.TB, id string) {
			officialPut(l, t, item(id), func(o map[string]any) {
				for f, v := range fields(l) {
					o[f] = v
				}
			})
		}
	}
	var field string
	for f := range k.Drift {
		field = f
	}
	fx := CRUDFixture{
		Token:  k.Token,
		Create: k.Create, Update: k.Update,
		Get: func(l *Live, t testing.TB, id string) (map[string]any, bool) {
			o, ok := officialGet(l, t, item(id))
			return sortSets(o, k.Sets), ok
		},
		WantCreate: wire(k.Create),
		WantUpdate: func(l *Live) map[string]any {
			w := wire(k.Update)(l)
			for _, f := range k.Dropped {
				w[f] = nil
			}
			return w
		},
		Drift:      set(Fixed(k.Drift)),
		DriftField: field,
		Undo:       set(func(l *Live) map[string]any { return map[string]any{field: k.Update(l)[field]} }),
		Remove: func(l *Live, t testing.TB, id string) {
			if code, b := l.Ctl.With(t).Do("DELETE", l.official(item(id)), nil); code/100 != 2 {
				t.Fatalf("raw DELETE %s: %d %.300s", item(id), code, b)
			}
		},
		NoUnmanaged: k.NoUnmanaged,
		Sweep: func(l *Live, t testing.TB) {
			for _, o := range officialList(l, t, k.Coll) {
				if !variantOf(o, k.Variant) || !k.Owned(l, o) {
					continue
				}
				code, _ := l.Ctl.With(t).Do("DELETE", l.official(item(fmt.Sprint(o["id"]))), nil)
				t.Errorf("swept leftover %s %s: %d", k.Token, o["id"], code)
			}
		},
	}
	if k.Unmanaged != nil {
		fx.Unmanaged = &Unmanaged{Set: set(Fixed(k.Unmanaged)), Want: Fixed(k.Unmanaged)}
	}
	if k.ByName {
		fx.ImportID = func(l *Live, _ string) string { return fmt.Sprint(k.Update(l)["name"]) }
	}
	return crudSuite(name, fx)
}

// variantOf reports whether o carries the discriminator values v.
func variantOf(o, v map[string]any) bool {
	for f, want := range v {
		if fmt.Sprint(o[f]) != fmt.Sprint(want) {
			return false
		}
	}
	return true
}

// named is an Owned for kinds whose name carries the run's prefix.
func named(l *Live, o map[string]any) bool {
	n, _ := o["name"].(string)
	return strings.HasPrefix(n, l.Prefix)
}

// domained is an Owned for kinds whose domain carries the run's prefix.
func domained(l *Live, o map[string]any) bool {
	d, _ := o["domain"].(string)
	return strings.HasPrefix(d, l.Prefix)
}

// sortSets sorts the arrays at the set fields of o (by JSON value), in place.
func sortSets(o map[string]any, sets []string) map[string]any {
	for _, f := range sets {
		b, err := json.Marshal(o[f])
		if err != nil {
			continue
		}
		var xs []any
		if json.Unmarshal(b, &xs) != nil || xs == nil {
			continue
		}
		sort.Slice(xs, func(i, j int) bool {
			a, _ := json.Marshal(xs[i])
			c, _ := json.Marshal(xs[j])
			return string(a) < string(c)
		})
		o[f] = xs
	}
	return o
}
