package regression

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/mcurcio/pulumi-unifi/test/live/harness"
)

// The three lifecycles. Each is generic over a fixture, which supplies the
// inputs and the independent wire check; the lifecycle supplies the Pulumi
// steps and their assertions, the same for every kind of a class.

// Values are inputs or wire values that may depend on the run (its prefix,
// its site).
type Values func(l *Live) map[string]any

// Fixed is Values that do not depend on the run.
func Fixed(m map[string]any) Values { return func(*Live) map[string]any { return m } }

// CRUDFixture is one crud kind.
type CRUDFixture struct {
	Token          string
	Create, Update Values // inputs, schema names
	// Get reads the object independently (raw wire); found=false on 404.
	Get func(l *Live, t testing.TB, id string) (obj map[string]any, found bool)
	// WantCreate / WantUpdate are wire values (dotted paths) after each step.
	WantCreate, WantUpdate Values
	// Drift changes a managed field behind the provider's back (raw wire);
	// DriftField is the schema property the refreshing preview must show.
	Drift      func(l *Live, t testing.TB, id string)
	DriftField string
	// Undo puts the drifted field back (raw wire), when the provider did not.
	Undo func(l *Live, t testing.TB, id string)
	// Unmanaged changes, behind the provider's back, inputs the program never
	// declares; the update must keep them (rule 2). nil only with
	// NoUnmanaged, the reason the kind has none.
	Unmanaged   *Unmanaged
	NoUnmanaged string
	// ImportID is the id `import` takes (nil: the id).
	ImportID func(l *Live, id string) string
	// Remove deletes the object behind the provider's back (raw wire).
	Remove func(l *Live, t testing.TB, id string)
	// Sweep deletes what a failed run left behind (raw wire, by l.Prefix).
	Sweep func(l *Live, t testing.TB)
}

// Unmanaged is an out-of-band change of inputs the program does not declare.
type Unmanaged struct {
	Set  func(l *Live, t testing.TB, id string)
	Want Values // the wire values Set made, which the update must keep
}

// crudSuite is the suite that runs fx through CRUDSteps.
func crudSuite(name string, fx CRUDFixture) *Suite {
	if (fx.Unmanaged == nil) == (fx.NoUnmanaged == "") {
		panic("regression: crud suite " + name + ": give Unmanaged, or NoUnmanaged with the reason the kind has no unmanaged input")
	}
	if fx.Remove == nil || fx.Get == nil || fx.Drift == nil || fx.Undo == nil || fx.Sweep == nil {
		panic("regression: crud suite " + name + ": Get, Drift, Undo, Remove and Sweep are required")
	}
	return &Suite{Name: name, Covers: []string{fx.Token}, Run: func(r *Run) { runCRUD(r, name, fx) }}
}

func runCRUD(r *Run, name string, fx CRUDFixture) {
	item, l := fx.Token, r.Live
	r.T.Cleanup(func() { fx.Sweep(l, r.T) }) // runs after the stack's destroy
	s := r.Stack(name)
	decl := func(in Values, imp string) {
		s.Declare(Spec{Resources: []Resource{{Name: "res", Token: fx.Token, Inputs: in(l), Import: imp}}})
	}
	var id string
	get := func(t *testing.T) map[string]any {
		t.Helper()
		o, ok := fx.Get(l, t, id)
		if !ok {
			t.Fatalf("%s %s: not on the controller", item, id)
		}
		return o
	}

	// What a typed program can declare: the create inputs with every nested
	// object built from the SDK's typed Args (the lifecycle below passes them
	// as plain dicts, which reach the provider whatever the SDK types say).
	// A preview is enough: the program fails while it builds the inputs.
	r.Soft(item, "typed-inputs", func(t *testing.T) {
		for _, in := range []Values{fx.Create, fx.Update} {
			s.Declare(Spec{Resources: []Resource{{Name: "res", Token: fx.Token, Inputs: in(l), Typed: true}}})
			s.Preview()
		}
	})
	ok := r.Step(item, "create", func(t *testing.T) {
		decl(fx.Create, "")
		s.Up()
		id = s.IDs()["res"]
		if id == "" || strings.Contains(id, ":") {
			t.Fatalf("id %q: want the controller's plain id", id)
		}
		harness.Expect(t, item+" after create", get(t), fx.WantCreate(l))
	}) &&
		r.Step(item, "read", func(t *testing.T) {
			s.Must("refresh", "--yes", "--skip-preview", "-s", s.Name)
			if got := s.IDs()["res"]; got != id {
				t.Fatalf("refresh changed the id: %s -> %s", id, got)
			}
			s.NoChanges()
		}) &&
		r.Step(item, "no-op", func(t *testing.T) {
			s.Up("--expect-no-changes")
		}) &&
		r.Step(item, "update", func(t *testing.T) {
			// An unmanaged field set elsewhere first: the update keeps it.
			if u := fx.Unmanaged; u != nil {
				u.Set(l, t, id)
				harness.Expect(t, item+" after the out-of-band change of an unmanaged field", get(t), u.Want(l))
				s.NoChanges()
			} else {
				t.Logf("no unmanaged field: %s", fx.NoUnmanaged)
			}
			decl(fx.Update, "")
			s.Up()
			if got := s.IDs()["res"]; got != id {
				t.Fatalf("update replaced the object (%s -> %s); want an in-place update", id, got)
			}
			harness.Expect(t, item+" after update", get(t), fx.WantUpdate(l))
			if u := fx.Unmanaged; u != nil {
				harness.Expect(t, item+" after update (the unmanaged field kept)", get(t), u.Want(l))
			}
			s.NoChanges()
		})
	if !ok {
		return
	}
	r.Soft(item, "drift", func(t *testing.T) {
		// The later steps start from the updated object either way.
		defer func() {
			if o, ok := fx.Get(l, t, id); ok && !matches(o, fx.WantUpdate(l)) {
				fx.Undo(l, t, id)
			}
		}()
		fx.Drift(l, t, id)
		if matches(get(t), fx.WantUpdate(l)) {
			t.Fatalf("the out-of-band change did not land on the controller")
		}
		expectDrift(t, s.Preview("--refresh"), fx.DriftField)
		s.Up("--refresh")
		harness.Expect(t, item+" after the drift is undone", get(t), fx.WantUpdate(l))
		s.NoChanges()
	})
	// Import into a second stack, then release it there: the object stays
	// in the first stack for destroy, whatever the import does.
	imp := r.Stack(name + "-import")
	r.Soft(item, "import", func(t *testing.T) {
		impID := id
		if fx.ImportID != nil {
			impID = fx.ImportID(l, id)
		}
		imp.Declare(Spec{Resources: []Resource{{Name: "res", Token: fx.Token, Inputs: fx.Update(l), Import: impID}}})
		defer imp.Release("res") // also after a failed import, which can leave it in state
		out := imp.Up()
		if !regexp.MustCompile(`\b1 imported\b`).MatchString(out) {
			t.Fatalf("up with import %q imported nothing:\n%s", impID, harness.Tail(out, 15))
		}
		if got := imp.IDs()["res"]; got != id {
			t.Fatalf("import %q: id %q, want %q", impID, got, id)
		}
		imp.Declare(Spec{Resources: []Resource{{Name: "res", Token: fx.Token, Inputs: fx.Update(l)}}})
		imp.NoChanges()
	})
	destroyed := r.Step(item, "destroy", func(t *testing.T) {
		s.Must("destroy", "--yes", "--skip-preview", "-s", s.Name)
		if _, ok := fx.Get(l, t, id); ok {
			t.Fatalf("%s %s still on the controller after destroy", item, id)
		}
	})
	if !destroyed {
		return
	}
	// An object deleted behind the provider's back: a refresh finds it gone
	// (and plans its re-creation), and a destroy that does not refresh still
	// succeeds (the delete finds nothing to delete).
	r.Step(item, "gone", func(t *testing.T) {
		decl(fx.Create, "")
		s.Up()
		gid := s.IDs()["res"]
		fx.Remove(l, t, gid)
		if _, ok := fx.Get(l, t, gid); ok {
			t.Fatalf("the out-of-band delete of %s did not land", gid)
		}
		ch := s.Preview("--refresh")
		if len(ch) != 1 || ch[0].Op != "create" || !strings.HasSuffix(ch[0].URN, "::res") {
			t.Fatalf("preview --refresh after an out-of-band delete: %s; want res found gone and re-created", describe(ch))
		}
		s.Must("destroy", "--yes", "--skip-preview", "-s", s.Name)
		if _, ok := s.urn("res"); ok {
			t.Fatalf("destroy left the gone %s in the state", gid)
		}
	})
}

// SingletonFixture is one singleton kind: an object that always exists.
type SingletonFixture struct {
	Token          string
	Create, Update Values
	// Setup makes what the object refers to (raw wire; nil: nothing), before
	// the original is read. It registers the cleanup of what it makes with
	// t.Cleanup BEFORE it makes anything, recording each object as it is
	// made, so a setup that fails halfway leaves nothing behind.
	Setup func(l *Live, t testing.TB)
	// Get reads the one object independently (raw wire).
	Get func(l *Live, t testing.TB) map[string]any
	// ID is the id the provider must adopt (from the object or the run).
	ID                     func(l *Live, obj map[string]any) string
	WantCreate, WantUpdate Values
	Drift                  func(l *Live, t testing.TB)
	DriftField             string
	// Restore puts the object as it was before the run back (raw wire; nil:
	// the setup's cleanup does).
	Restore func(l *Live, t testing.TB, original map[string]any)
}

// singletonSuite is the suite that runs fx through SingletonSteps.
func singletonSuite(name string, fx SingletonFixture) *Suite {
	return &Suite{Name: name, Covers: []string{fx.Token}, Run: func(r *Run) { runSingleton(r, name, fx) }}
}

func runSingleton(r *Run, name string, fx SingletonFixture) {
	item, l := fx.Token, r.Live
	if fx.Setup != nil {
		fx.Setup(l, r.T)
	}
	original := fx.Get(l, r.T)
	if fx.Restore != nil {
		r.T.Cleanup(func() { fx.Restore(l, r.T, original) }) // after the destroy
	}
	s := r.Stack(name)
	decl := func(in Values) {
		s.Declare(Spec{Resources: []Resource{{Name: "res", Token: fx.Token, Inputs: in(l)}}})
	}

	_ = r.Step(item, "adopt", func(t *testing.T) {
		decl(fx.Create)
		s.Up()
		if got, want := s.IDs()["res"], fx.ID(l, original); got != want {
			t.Fatalf("id %q, want %q (the existing object, adopted)", got, want)
		}
		harness.Expect(t, item+" after adopt", fx.Get(l, t), fx.WantCreate(l))
		s.NoChanges()
	}) &&
		r.Step(item, "update", func(t *testing.T) {
			decl(fx.Update)
			s.Up()
			harness.Expect(t, item+" after update", fx.Get(l, t), fx.WantUpdate(l))
			s.NoChanges()
		}) &&
		r.Step(item, "drift", func(t *testing.T) {
			fx.Drift(l, t)
			if matches(fx.Get(l, t), fx.WantUpdate(l)) {
				t.Fatalf("the out-of-band change did not land on the controller")
			}
			expectDrift(t, s.Preview("--refresh"), fx.DriftField)
			s.Up("--refresh")
			harness.Expect(t, item+" after the drift is undone", fx.Get(l, t), fx.WantUpdate(l))
			s.NoChanges()
		}) &&
		r.Step(item, "release", func(t *testing.T) {
			before := fx.Get(l, t)
			s.Must("destroy", "--yes", "--skip-preview", "-s", s.Name)
			after := fx.Get(l, t)
			for k, v := range before {
				if fmt.Sprint(after[k]) != fmt.Sprint(v) {
					t.Errorf("destroy changed %s: %v -> %v; want the object released as it is", k, v, after[k])
				}
			}
		})
}

// matches reports whether o holds every wire value of want.
func matches(o, want map[string]any) bool {
	ok := true
	harness.Expect(silent{&ok}, "", o, want)
	return ok
}

// silent is a testing.TB that only records whether Expect found a mismatch.
type silent struct{ ok *bool }

func (s silent) Errorf(string, ...any) { *s.ok = false }
func (silent) Helper()                 {}

// expectDrift requires exactly one in-place update, of res, showing field.
func expectDrift(t *testing.T, ch []harness.Step, field string) {
	t.Helper()
	if len(ch) != 1 || ch[0].Op != "update" || !strings.HasSuffix(ch[0].URN, "::res") {
		t.Fatalf("drift: %s; want one update of res", describe(ch))
	}
	if _, ok := ch[0].DetailedDiff[field]; !ok {
		t.Fatalf("drift: %s; want %s in the diff", describe(ch), field)
	}
}

// ReadFixture is a set of read checks over fixtures the suite declares
// through the provider.
type ReadFixture struct {
	Setup func(l *Live) []Resource // nil: none
	// Raw makes fixtures no resource can (raw wire; nil: none): their ids
	// by name, for RawRefs and the wire paths. It registers their cleanup
	// with t.Cleanup before it makes them (so it runs on failure too, and
	// after the stacks' destroy).
	Raw    func(l *Live, t testing.TB) (ids map[string]string)
	Checks []ReadCheck
}

// ReadCheck is one check of one function.
type ReadCheck struct {
	Token string
	Check string // one of ReadChecks
	Args  Values // nil: none
	Refs  map[string]string
	// RawRefs: argument -> the id of a Raw fixture.
	RawRefs map[string]string
	// Wire is the raw path (from the edge root) that answers the same read,
	// the independent check: a get must equal its object field by field (in
	// the SDK's names), a list must hold exactly its ids and total, an empty
	// list must be empty there too. nil only for not-found.
	Wire func(l *Live, ids map[string]string) string
	// Want checks more of the result (nil: nothing more); ids are the
	// setup's ids.
	Want func(t testing.TB, result map[string]any, ids map[string]string)
	// Same, for a get of an engine-served kind (whose wire names are the
	// model's, not the schema's): the declared resource whose outputs the
	// result must equal, field by field, and whose id it must carry. Raw is
	// then the independent half: it checks the result against the raw
	// object (nil: Wire).
	Same string
	Raw  func(l *Live, t testing.TB, result map[string]any, ids map[string]string)
}

// readSuite is the suite that runs fx's checks.
func readSuite(name string, fx ReadFixture) *Suite {
	var covers []string
	for _, c := range fx.Checks {
		if !contains(covers, c.Token) {
			covers = append(covers, c.Token)
		}
	}
	return &Suite{Name: name, Covers: covers, Run: func(r *Run) { runRead(r, name, fx) }}
}

// notFound is what a failed read of a missing object must say.
var notFound = regexp.MustCompile(`(?i)\b404\b|not found|does not exist`)

func runRead(r *Run, name string, fx ReadFixture) {
	var present, missing []ReadCheck
	for _, c := range fx.Checks {
		if c.Check == "not-found" {
			missing = append(missing, c)
		} else {
			present = append(present, c)
		}
	}
	l := r.Live
	raw := map[string]string{}
	if fx.Raw != nil {
		raw = fx.Raw(l, r.T)
	}
	invoke := func(i int, c ReadCheck) Invoke {
		inv := Invoke{Name: fmt.Sprintf("c%d", i), Token: c.Token, Refs: c.Refs, Args: map[string]any{}}
		if c.Args != nil {
			inv.Args = c.Args(l)
		}
		for arg, ref := range c.RawRefs {
			inv.Args[arg] = raw[ref]
		}
		return inv
	}
	if len(present) > 0 {
		s := r.Stack(name)
		var spec Spec
		if fx.Setup != nil {
			spec.Resources = fx.Setup(l)
		}
		for i, c := range present {
			spec.Invokes = append(spec.Invokes, invoke(i, c))
			for j := range spec.Resources {
				if c.Same != "" && spec.Resources[j].Name == c.Same {
					spec.Resources[j].Outputs = true
				}
			}
		}
		s.Declare(spec)
		s.Up()
		ids, results, outs := s.IDs(), s.Invokes(), s.ResourceOutputs()
		for k, v := range raw {
			ids[k] = v
		}
		for i, c := range present {
			res, _ := results[fmt.Sprintf("c%d", i)].(map[string]any)
			r.Soft(c.Token, c.Check, func(t *testing.T) {
				if res == nil {
					t.Fatalf("no result for %s", c.Token)
				}
				if c.Same != "" {
					expectSameAsOutputs(t, res, outs[c.Same], ids[c.Same])
				}
				if c.Raw != nil {
					c.Raw(l, t, res, ids)
					if c.Want != nil {
						c.Want(t, res, ids)
					}
					return
				}
				if c.Wire == nil {
					t.Fatalf("%s %s: no wire check", c.Token, c.Check)
				}
				path := c.Wire(l, ids)
				switch c.Check {
				case "get":
					raw, ok := rawGet(l, t, path)
					if !ok {
						t.Fatalf("raw GET %s: not found", path)
					}
					expectSameAsWire(t, res, raw)
				case "list", "empty":
					expectSameList(t, l, res, path, c.Check == "empty")
				}
				if c.Want != nil {
					c.Want(t, res, ids)
				}
			})
		}
	}
	if len(missing) > 0 {
		s := r.Stack(name + "-nf")
		for i, c := range missing {
			r.Soft(c.Token, c.Check, func(t *testing.T) {
				s.Declare(Spec{Invokes: []Invoke{invoke(i, c)}})
				out, err := s.Run("preview", "-s", s.Name)
				if err == nil {
					t.Fatalf("%s of a missing object succeeded; want an error", c.Token)
				}
				if !notFound.MatchString(out) {
					t.Fatalf("%s of a missing object failed without saying it is not found:\n%s", c.Token, harness.Tail(out, 15))
				}
				if w := leaks(out); w != "" {
					t.Fatalf("%s of a missing object: the error names wire detail (%q):\n%s", c.Token, w, harness.Tail(out, 15))
				}
			})
		}
	}
}

// Missing is an id no object has (a well-formed v4 UUID).
const Missing = "00000000-0000-4000-8000-000000000000"
