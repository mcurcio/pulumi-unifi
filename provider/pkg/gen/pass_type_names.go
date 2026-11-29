package gen

import (
	"fmt"
	"strings"
	"unicode"

	pschema "github.com/pulumi/pulumi/pkg/v3/codegen/schema"
)

// The type naming rules (docs/design/public-surface.md §2.6, §14.1): after R7
// has stripped the codegen prefixes and placed a type in its module, every
// type is named by one rule, in this order:
//
//  1. typeNames (mappings.yaml publicSurface.typeNames), keyed by the R7
//     token: the names no rule derives (a domain word: Weekday, Region).
//  2. A getter's result is named for what it reads: get<X> returns <X>Result
//     when a resource <X> lives in the getter's module (the SDK already has an
//     <X> class and its <X>Args), else <X> (device:getDevice → device:Device).
//  3. A list's page is <Singular>Page (list<Plural>: firewall:listPolicies →
//     firewall:PolicyPage), until the page envelope is unwrapped.
//  4. Otherwise the codegen noise words go (Properties, Detail, Details); a
//     name that starts with the stem of a getter's result takes the getter's
//     public subject (IpAclRuleNetworkEndpointFilter →
//     Ipv4RuleNetworkEndpointFilter); R2 drops a leading module word; an
//     enum's trailing Item goes; a word repeated next to itself is said once.
//     A list item named ...Overview is the <Name>Summary of a fuller shape of
//     the same name (a getter's subject or another type), else plain <Name>.
//
// The rules are the lint's too (surface_lint.go naming rules), so a name they
// would not give cannot come back. A table entry that names no type is a dead
// entry; two types with one name, or a type named like a resource of its
// module, fail the build. Deterministic: every decision is a function of the
// names, over sorted keys.

// roleSuffixes are the endings a type named for its module's own entity may
// carry (client:ClientPage, device:DeviceSummary): R2 keeps the module word.
var roleSuffixes = map[string]bool{"Page": true, "Summary": true, "Result": true}

// singular is a list function's plural subject in the singular.
func singular(plural string) string {
	switch {
	case strings.HasSuffix(plural, "ies"):
		return strings.TrimSuffix(plural, "ies") + "y"
	case strings.HasSuffix(plural, "s"):
		return strings.TrimSuffix(plural, "s")
	}
	return plural
}

// dropWords removes every camel-case word of name that is in words.
func dropWords(name string, words map[string]bool) string {
	var b strings.Builder
	for _, w := range camelWords(name) {
		if !words[w] {
			b.WriteString(w)
		}
	}
	return b.String()
}

// sayOnce drops a camel-case word (or a run of words) that repeats the one
// before it ("GuestAuthorizationAuthorizationMethod" → "GuestAuthorizationMethod").
func sayOnce(name string) string {
	ws := camelWords(name)
	for n := len(ws) / 2; n >= 1; n-- {
		for i := 0; i+2*n <= len(ws); i++ {
			if strings.Join(ws[i:i+n], "") == strings.Join(ws[i+n:i+2*n], "") {
				ws = append(ws[:i+n], ws[i+2*n:]...)
				return sayOnce(strings.Join(ws, ""))
			}
		}
	}
	return name
}

// startsWithWord reports name = prefix + an upper-case-led rest.
func startsWithWord(name, prefix string) (string, bool) {
	rest, ok := strings.CutPrefix(name, prefix)
	return rest, ok && rest != "" && unicode.IsUpper(rune(rest[0]))
}

// typeNamer carries the facts the type naming rules read.
type typeNamer struct {
	noise     map[string]bool
	table     map[string]string
	used      map[string]bool
	resources map[string]bool   // public resource tokens
	getter    map[string]string // stage type token → the public getter token whose result it is
	list      map[string]string // stage type token → the public list token whose page it is
}

func newTypeNamer(s *GenState) (*typeNamer, error) {
	ps := publicSurface()
	tn := &typeNamer{noise: map[string]bool{}, table: ps.TypeNames, used: map[string]bool{},
		resources: map[string]bool{}, getter: map[string]string{}, list: map[string]string{}}
	for _, w := range ps.TypeNoiseWords {
		tn.noise[w] = true
	}
	for tok := range s.Pkg.Resources {
		tn.resources[tok] = true
	}
	for _, tok := range sortedKeys(s.Pkg.Functions) {
		rt := functionReturnTypeToken(s.Pkg.Functions[tok])
		if rt == "" {
			continue
		}
		_, short := splitToken(tok)
		m := funcVerbRE.FindStringSubmatch(short)
		if m == nil {
			continue
		}
		idx := tn.getter
		if m[1] == "list" {
			idx = tn.list
		}
		if prev, dup := idx[rt]; dup {
			return nil, fmt.Errorf("public-surface: %s and %s both return %s", prev, tok, rt)
		}
		idx[rt] = tok
	}
	return tn, nil
}

// subject is a function's public subject: "getARecord" → "ARecord".
func subject(fn string) string {
	_, short := splitToken(fn)
	m := funcVerbRE.FindStringSubmatch(short)
	return m[2]
}

// getterResultName is rule 2: <X>Result when a resource <X> shares the
// getter's module, else <X>.
func (tn *typeNamer) getterResultName(fn string) string {
	x := subject(fn)
	if tn.resources["unifi:"+tokenModule(fn)+":"+x] {
		return x + "Result"
	}
	return x
}

// names applies the rules to every type: r7 is each stage type token's R7
// token (module + R7 name), enum reports an enum type.
//
// known is ApplyPublicSurface's: a table entry it reports known may be absent
// (a model kind's type, when only the spec stage is named).
func (tn *typeNamer) names(r7 map[string]string, enum func(string) bool, known func(string) bool) (map[string]string, error) {
	out := map[string]string{}
	byR7 := map[string]string{}
	for st, rt := range r7 {
		byR7[rt] = st
	}
	// The stems of the getters' results: the R7 name without its noise and
	// a trailing Global (the site-level view of a LAG), each with the
	// getter's public subject.
	type stem struct{ module, from, to string }
	var stems []stem
	for _, st := range sortedKeys(tn.getter) {
		rt, ok := r7[st]
		if !ok {
			continue
		}
		_, n := splitToken(rt)
		from := strings.TrimSuffix(dropWords(n, tn.noise), "Global")
		stems = append(stems, stem{tokenModule(rt), from, subject(tn.getter[st])})
	}
	subjects := map[string]bool{}
	for _, st := range sortedKeys(tn.getter) {
		fn := tn.getter[st]
		subjects["unifi:"+tokenModule(fn)+":"+subject(fn)] = true
	}
	overview := map[string]string{} // stage token → its name before the Overview rule
	for _, st := range sortedKeys(r7) {
		rt := r7[st]
		module := tokenModule(rt)
		_, n := splitToken(rt)
		switch {
		case tn.table[rt] != "":
			tn.used[rt] = true
			n = tn.table[rt]
		case tn.getter[st] != "":
			n = tn.getterResultName(tn.getter[st])
		case tn.list[st] != "":
			n = singular(subject(tn.list[st])) + "Page"
		default:
			n = dropWords(n, tn.noise)
			best := stem{}
			for _, sm := range stems {
				if sm.module != module || len(sm.from) <= len(best.from) {
					continue
				}
				if _, ok := startsWithWord(n, sm.from); ok {
					best = sm
				}
			}
			if best.from != "" {
				rest, _ := startsWithWord(n, best.from)
				n = best.to + rest
			}
			if rest, ok := startsWithWord(n, pascalWord(module)); ok && !roleSuffixes[rest] && rest != "Overview" {
				n = rest
			}
			if enum(st) {
				if rest, ok := strings.CutSuffix(n, "Item"); ok && rest != "" {
					n = rest
				}
			}
			n = sayOnce(n)
			if strings.Contains(n, "Overview") {
				overview[st] = n
			}
		}
		out[st] = "unifi:" + module + ":" + n
	}
	final := map[string]bool{}
	for st, nt := range out {
		if _, ov := overview[st]; !ov {
			final[nt] = true
		}
	}
	for _, st := range sortedKeys(overview) {
		module := tokenModule(out[st])
		plain := strings.ReplaceAll(overview[st], "Overview", "")
		n := plain
		if subjects["unifi:"+module+":"+plain] || final["unifi:"+module+":"+plain] {
			n = strings.ReplaceAll(overview[st], "Overview", "Summary")
		}
		out[st] = "unifi:" + module + ":" + sayOnce(n)
	}
	for _, rt := range sortedKeys(tn.table) {
		if !tn.used[rt] && (known == nil || !known(rt)) {
			return nil, fmt.Errorf("public-surface: typeNames: %q is not a type (dead entry)", rt)
		}
	}
	return out, nil
}

// pruneUnreachableTypes drops every type no resource, function or provider
// input reaches: an SDK class no program can meet (the page of a list the
// spec has no function for).
func pruneUnreachableTypes(s *GenState) {
	reach := map[string]bool{}
	var visit func(ts *pschema.TypeSpec)
	visit = func(ts *pschema.TypeSpec) {
		walkTypeSpec(ts, func(t *pschema.TypeSpec) {
			tok := refTypeToken(t.Ref)
			if tok == "" || reach[tok] {
				return
			}
			reach[tok] = true
			ct, ok := s.Pkg.Types[tok]
			if !ok {
				return
			}
			for _, k := range sortedKeys(ct.Properties) {
				p := ct.Properties[k]
				visit(&p.TypeSpec)
			}
		})
	}
	props := func(ps map[string]pschema.PropertySpec) {
		for _, k := range sortedKeys(ps) {
			p := ps[k]
			visit(&p.TypeSpec)
		}
	}
	for _, tok := range sortedKeys(s.Pkg.Resources) {
		props(s.Pkg.Resources[tok].Properties)
		props(s.Pkg.Resources[tok].InputProperties)
	}
	for _, tok := range sortedKeys(s.Pkg.Functions) {
		f := s.Pkg.Functions[tok]
		for _, o := range []*pschema.ObjectTypeSpec{f.Inputs, f.Outputs} {
			if o != nil {
				props(o.Properties)
			}
		}
		if f.ReturnType != nil {
			visit(f.ReturnType.TypeSpec)
			if f.ReturnType.ObjectTypeSpec != nil {
				props(f.ReturnType.ObjectTypeSpec.Properties)
			}
		}
	}
	if s.Pkg.Provider != nil {
		props(s.Pkg.Provider.InputProperties)
	}
	props(s.Pkg.Config.Variables)
	for tok := range s.Pkg.Types {
		if !reach[tok] {
			delete(s.Pkg.Types, tok)
		}
	}
}

// applyEnumValueNames names the enum values whose wire value starts with a
// digit (mappings.yaml publicSurface.enumValueNames); a value left so
// named fails the build. A dead entry is an error.
func applyEnumValueNames(s *GenState) error {
	names := publicSurface().EnumValueNames
	used := map[string]bool{}
	var bad []string
	for _, tok := range sortedKeys(s.Pkg.Types) {
		ct := s.Pkg.Types[tok]
		for i, e := range ct.Enum {
			v, _ := e.Value.(string)
			if n, ok := names[v]; ok {
				ct.Enum[i].Name = n
				used[v] = true
			}
			if name := enumValueName(ct.Enum[i]); name != "" && !unicode.IsLetter(rune(name[0])) {
				bad = append(bad, fmt.Sprintf("%s %q", tok, name))
			}
		}
		s.Pkg.Types[tok] = ct
	}
	for _, v := range sortedKeys(names) {
		if !used[v] {
			return fmt.Errorf("public-surface: enumValueNames: no enum has the value %q (dead entry)", v)
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("public-surface: enum value names must start with a letter (name them in publicSurface.enumValueNames): %s", strings.Join(bad, ", "))
	}
	return nil
}

// enumValueName is the name an SDK gives an enum value: its Name, else its
// string value.
func enumValueName(e pschema.EnumValueSpec) string {
	if e.Name != "" {
		return e.Name
	}
	v, _ := e.Value.(string)
	return v
}

// getterIDInputs is §2.4: a getter's id input is `id`, whatever the path
// parameter is called. The framework reads a read path's last parameter from
// the `id` input when no input carries its name and the name ends in Id (its
// id-like parameter rule), so the wire path is unchanged; anything else is a
// build error rather than a getter the framework cannot fill.
func getterIDInputs(s *GenState) error {
	for _, tok := range sortedKeys(s.Pkg.Functions) {
		_, short := splitToken(tok)
		if !strings.HasPrefix(short, "get") {
			continue
		}
		f := s.Pkg.Functions[tok]
		m := s.Meta.ResourceCRUDMap[tok]
		if f.Inputs == nil || m == nil || m.R == nil {
			continue
		}
		path := *m.R
		if !strings.HasSuffix(path, "}") {
			continue // no item parameter (a singleton read)
		}
		param := path[strings.LastIndex(path, "{")+1 : len(path)-1]
		p, ok := f.Inputs.Properties[param]
		if !ok {
			return fmt.Errorf("public-surface: %s: no input names its read path's parameter %q", tok, param)
		}
		if !strings.HasSuffix(param, "Id") {
			return fmt.Errorf("public-surface: %s: the read path's parameter %q is not id-like, so the framework cannot read it from `id`", tok, param)
		}
		if _, clash := f.Inputs.Properties["id"]; clash {
			return fmt.Errorf("public-surface: %s already has an `id` input", tok)
		}
		delete(f.Inputs.Properties, param)
		if p.Description == "" {
			p.Description = "The id of the " + humanize(subject(tok)) + " to read."
		}
		f.Inputs.Properties["id"] = p
		for i, r := range f.Inputs.Required {
			if r == param {
				f.Inputs.Required[i] = "id"
			}
		}
		s.Pkg.Functions[tok] = f
	}
	return nil
}
