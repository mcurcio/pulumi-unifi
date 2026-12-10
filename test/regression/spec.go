package regression

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode"
)

// Spec is what the regression program declares (program/__main__.py): the
// resources and invokes, by public token, with schema property names; JSON
// converts them to the SDK's Python names.
type Spec struct {
	Resources []Resource
	Invokes   []Invoke
}

// Resource is one declared resource.
type Resource struct {
	Name   string
	Token  string
	Inputs map[string]any // schema (camelCase) property names, top level
	Import string         // adopt this existing id (ResourceOptions.import_)
	// Typed builds every nested object with the SDK's typed Args class
	// (nested keys in schema names) instead of a plain dict.
	Typed bool
	// Outputs exports the resource's outputs (SDK names), for a getter's
	// result to be compared with.
	Outputs bool
}

// Invoke is one declared function call.
type Invoke struct {
	Name  string
	Token string
	Args  map[string]any    // schema argument names
	Refs  map[string]string // argument -> declared resource name (its id)
}

// JSON is the spec as the program reads it.
func (s Spec) JSON() string {
	type res struct {
		Name   string         `json:"name"`
		Token  string         `json:"token"`
		Inputs map[string]any `json:"inputs,omitempty"`
		Import string         `json:"import,omitempty"`
		Typed  bool           `json:"typed,omitempty"`
		Outs   bool           `json:"outputs,omitempty"`
	}
	type inv struct {
		Name  string            `json:"name"`
		Token string            `json:"token"`
		Fn    string            `json:"fn"`
		Args  map[string]any    `json:"args,omitempty"`
		Refs  map[string]string `json:"refs,omitempty"`
	}
	doc := struct {
		Resources []res `json:"resources"`
		Invokes   []inv `json:"invokes"`
	}{Resources: []res{}, Invokes: []inv{}}
	for _, r := range s.Resources {
		doc.Resources = append(doc.Resources, res{Name: r.Name, Token: r.Token, Inputs: pyKeys(r.Inputs), Import: r.Import, Typed: r.Typed, Outs: r.Outputs})
	}
	for _, i := range s.Invokes {
		refs := map[string]string{}
		for k, v := range i.Refs {
			refs[PyName(k)] = v
		}
		doc.Invokes = append(doc.Invokes, inv{Name: i.Name, Token: i.Token, Fn: PyName(tokenName(i.Token)), Args: pyKeys(i.Args), Refs: refs})
	}
	b, err := json.Marshal(doc)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func tokenName(token string) string { return token[strings.LastIndex(token, ":")+1:] }

func pyKeys(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[PyName(k)] = v
	}
	return out
}

// PyName is the Python SDK's name for a schema name (getARecord ->
// get_a_record, ipv4Address -> ipv4_address): an underscore before an upper
// case letter that follows a lower case letter or a digit, or that starts a
// new word after an acronym.
func PyName(s string) string {
	rs := []rune(s)
	var b strings.Builder
	for i, r := range rs {
		if unicode.IsUpper(r) && i > 0 {
			prev := rs[i-1]
			next := rune(0)
			if i+1 < len(rs) {
				next = rs[i+1]
			}
			if unicode.IsLower(prev) || unicode.IsDigit(prev) || (unicode.IsUpper(prev) && unicode.IsLower(next)) {
				b.WriteByte('_')
			}
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

func decode(t testing.TB, b []byte, v any) {
	t.Helper()
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("decode: %v: %.300s", err, b)
	}
}
