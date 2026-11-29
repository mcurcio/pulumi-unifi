package gen

import (
	"fmt"
	"sort"
	"strings"
	"unicode"

	pschema "github.com/pulumi/pulumi/pkg/v3/codegen/schema"
)

// PublicRenames is what ApplyPublicSurface did: stage token → public token, for
// resources, functions and types. The engine's surface.json is renamed with
// Resources by the caller (the engine kinds are not in the framework metadata).
type PublicRenames struct {
	Resources map[string]string
	Functions map[string]string
	Types     map[string]string
}

// ApplyPublicSurface names the ONE public surface (docs/design/public-surface.md
// §2): every resource, function and type of the schema in s becomes
// `unifi:<module>:<Name>`, whichever backend serves it. It runs last, over the
// unified schema (the spec stage plus the model kinds), and is the only place
// public naming lives:
//
//   - R1 module from the path (mappings.yaml publicSurface siteModules /
//     globalModules), or an explicit `names:` entry (the engine-served kinds,
//     which have no spec path);
//   - R2 no repeated module word; R3 variants are <Variant><Concept>; R5
//     functions keep their verb; R6 acronyms; R7 type noise words stripped and
//     each type placed in the module its referrers share (else index);
//   - every renamed resource keeps its stage token (the legacy token) and the
//     stage's own aliases as Pulumi aliases, so state moves in place;
//   - autonaming is removed: `name` is a required input wherever it exists (§6.4);
//   - no property name is left without a letter (the property-names stage
//     pass names them: pass_property_names.go).
//
// known reports stage tokens that may legitimately be absent from s (a model
// kind built but not served, or every model kind when s is the spec stage
// alone); a `names:` key that is neither live nor known is a dead entry.
// Deterministic: every decision is a pure function of the token, over sorted keys.
func ApplyPublicSurface(s *GenState, known func(string) bool) (*PublicRenames, error) {
	ps := publicSurface()
	closed := map[string]bool{}
	for _, m := range ps.Modules {
		closed[m] = true
		if _, ok := ps.ModuleWords[m]; !ok {
			return nil, fmt.Errorf("public-surface: moduleWords has no entry for the module %q", m)
		}
	}
	for m := range ps.ModuleWords {
		if !closed[m] {
			return nil, fmt.Errorf("public-surface: moduleWords: %q is not a module", m)
		}
	}
	for old := range ps.Names {
		_, r := s.Pkg.Resources[old]
		_, f := s.Pkg.Functions[old]
		if !r && !f && (known == nil || !known(old)) {
			return nil, fmt.Errorf("public-surface: names: %q is not a stage token (dead entry)", old)
		}
	}
	out := &PublicRenames{Resources: map[string]string{}, Functions: map[string]string{}, Types: map[string]string{}}

	for _, tok := range sortedKeys(s.Pkg.Resources) {
		nt, err := publicResourceToken(s, tok)
		if err != nil {
			return nil, err
		}
		out.Resources[tok] = nt
	}
	for _, tok := range sortedKeys(s.Pkg.Functions) {
		nt, err := publicFunctionToken(s, tok)
		if err != nil {
			return nil, err
		}
		out.Functions[tok] = nt
	}
	for _, m := range []map[string]string{out.Resources, out.Functions} {
		for old, nt := range m {
			if !closed[tokenModule(nt)] {
				return nil, fmt.Errorf("public-surface: %s → %s: module %q is not in the closed module list", old, nt, tokenModule(nt))
			}
		}
	}
	if err := checkInjective(out.Resources, "resource"); err != nil {
		return nil, err
	}
	if err := checkInjective(out.Functions, "function"); err != nil {
		return nil, err
	}

	// Rename resources in lockstep with their metadata; the stage token and the
	// stage's aliases become the public token's aliases.
	res := map[string]pschema.ResourceSpec{}
	for old, nt := range out.Resources {
		r := s.Pkg.Resources[old]
		aliases := map[string]bool{}
		for _, a := range r.Aliases {
			aliases[a.Type] = true
		}
		if nt != old {
			aliases[old] = true
		}
		r.Aliases = nil
		for _, a := range sortedKeys(aliases) {
			r.Aliases = append(r.Aliases, pschema.AliasSpec{Type: a})
		}
		res[nt] = r
	}
	s.Pkg.Resources = res
	fns := map[string]pschema.FunctionSpec{}
	for old, nt := range out.Functions {
		f := s.Pkg.Functions[old]
		f.Description = functionDescription(nt, f.Inputs != nil && len(f.Inputs.Properties) > 1)
		fns[nt] = f
	}
	s.Pkg.Functions = fns
	for _, m := range []map[string]string{out.Resources, out.Functions} {
		for _, old := range sortedKeys(m) {
			if c, ok := s.Meta.ResourceCRUDMap[old]; ok {
				delete(s.Meta.ResourceCRUDMap, old)
				s.Meta.ResourceCRUDMap[m[old]] = c
			}
		}
	}
	if err := checkAliasesNeverShadow(s); err != nil {
		return nil, err
	}

	// §6.4: one naming rule for `name` — no autonaming; it is required.
	for _, old := range sortedKeys(s.Meta.AutoNameMap) {
		prop := s.Meta.AutoNameMap[old]
		nt := out.Resources[old]
		r, ok := s.Pkg.Resources[nt]
		if !ok {
			return nil, fmt.Errorf("public-surface: autoNameMap names %q, which is not a resource", old)
		}
		if _, in := r.InputProperties[prop]; in && !contains(r.RequiredInputs, prop) {
			r.RequiredInputs = append(r.RequiredInputs, prop)
			sort.Strings(r.RequiredInputs)
		}
		s.Pkg.Resources[nt] = r
	}
	s.Meta.AutoNameMap = map[string]string{}

	pruneUnreachableTypes(s)
	types, err := publicTypeTokens(s, out.Resources, known)
	if err != nil {
		return nil, err
	}
	out.Types = types
	nt := map[string]pschema.ComplexTypeSpec{}
	for old, to := range types {
		nt[to] = s.Pkg.Types[old]
	}
	s.Pkg.Types = nt
	rewriteTypeRefs(s, types)
	// Two stage modules can meet in one public module (pending-devices and
	// sites in device): their identical enums merge now, as within a module.
	if err := dedupEnums(s); err != nil {
		return nil, err
	}
	if err := applyEnumValueNames(s); err != nil {
		return nil, err
	}
	if err := getterIDInputs(s); err != nil {
		return nil, err
	}
	if err := checkPropertyNames(s.Pkg); err != nil {
		return nil, err
	}
	return out, nil
}

func contains(ss []string, s string) bool {
	for _, e := range ss {
		if e == s {
			return true
		}
	}
	return false
}

// checkInjective fails when two stage tokens get one public token.
func checkInjective(m map[string]string, what string) error {
	seen := map[string]string{}
	for _, old := range sortedKeys(m) {
		if prev, dup := seen[m[old]]; dup {
			return fmt.Errorf("public-surface: %s %q and %q both map to %q", what, prev, old, m[old])
		}
		seen[m[old]] = old
	}
	return nil
}

// checkAliasesNeverShadow: no live resource or function token is an alias, and
// no alias belongs to two resources (TestAliasesNeverShadow keeps it).
func checkAliasesNeverShadow(s *GenState) error {
	owner := map[string]string{}
	for _, tok := range sortedKeys(s.Pkg.Resources) {
		for _, a := range s.Pkg.Resources[tok].Aliases {
			if _, live := s.Pkg.Resources[a.Type]; live {
				return fmt.Errorf("public-surface: alias %q of %q is a live resource token", a.Type, tok)
			}
			if _, live := s.Pkg.Functions[a.Type]; live {
				return fmt.Errorf("public-surface: alias %q of %q is a live function token", a.Type, tok)
			}
			if prev, dup := owner[a.Type]; dup {
				return fmt.Errorf("public-surface: %q is an alias of both %q and %q", a.Type, prev, tok)
			}
			owner[a.Type] = tok
		}
	}
	return nil
}

// moduleOfPath is R1: the module of a spec path, by its first segment under
// the site or under /v1.
func moduleOfPath(path string) (string, error) {
	ps := publicSurface()
	if rest, ok := strings.CutPrefix(path, "/v1/sites/{siteId}/"); ok {
		seg, _, _ := strings.Cut(rest, "/")
		if m, ok := ps.SiteModules[seg]; ok {
			return m, nil
		}
		return "", fmt.Errorf("public-surface: no module for site path %s (add %q to publicSurface.siteModules)", path, seg)
	}
	if rest, ok := strings.CutPrefix(path, "/v1/"); ok {
		seg, _, _ := strings.Cut(rest, "/")
		if m, ok := ps.GlobalModules[seg]; ok {
			return m, nil
		}
		return "", fmt.Errorf("public-surface: no module for path %s (add %q to publicSurface.globalModules)", path, seg)
	}
	return "", fmt.Errorf("public-surface: path %s is not under /v1/", path)
}

// stripModuleWord is R2: "FirewallPolicy" in module firewall → "Policy".
func stripModuleWord(module, name string) string {
	w := pascalWord(module)
	if rest, ok := strings.CutPrefix(name, w); ok && rest != "" && unicode.IsUpper(rune(rest[0])) {
		return rest
	}
	return name
}

func pascalWord(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func publicResourceToken(s *GenState, tok string) (string, error) {
	if nt, ok := publicSurface().Names[tok]; ok {
		return nt, nil
	}
	m := s.Meta.ResourceCRUDMap[tok]
	if m == nil || m.C == nil {
		return "", fmt.Errorf("public-surface: unmapped resource %q: no create path to derive its module from and no publicSurface.names entry", tok)
	}
	coll := *m.C
	module, err := moduleOfPath(coll)
	if err != nil {
		return "", err
	}
	_, short := splitToken(tok)
	name := stripModuleWord(module, short)
	if concept, ok := publicSurface().EntityConcepts[coll]; ok {
		prefix, ok := entityPrefix(coll)
		if !ok {
			return "", fmt.Errorf("public-surface: entityConcepts %s has no entityPrefix", coll)
		}
		variant, ok := strings.CutPrefix(short, prefix)
		if !ok || variant == "" {
			return "", fmt.Errorf("public-surface: %s does not start with its entity prefix %s", tok, prefix)
		}
		if v, ok := publicSurface().VariantNames[variant]; ok {
			variant = v
		}
		name = variant
		if !strings.HasSuffix(variant, concept) {
			name += concept
		}
	}
	return "unifi:" + module + ":" + pascalAcronyms(name), nil
}

func publicFunctionToken(s *GenState, tok string) (string, error) {
	if nt, ok := publicSurface().Names[tok]; ok {
		return nt, nil
	}
	m := s.Meta.ResourceCRUDMap[tok]
	if m == nil || m.R == nil {
		return "", fmt.Errorf("public-surface: unmapped function %q: no read path and no publicSurface.names entry", tok)
	}
	module, err := moduleOfPath(*m.R)
	if err != nil {
		return "", err
	}
	_, short := splitToken(tok)
	verb := funcVerbRE.FindStringSubmatch(short)
	if verb == nil {
		return "", fmt.Errorf("public-surface: function %q is not get*/list*", tok)
	}
	return "unifi:" + module + ":" + verb[1] + stripModuleWord(module, pascalAcronyms(verb[2])), nil
}

// pascalAcronyms is R6: every listed acronym at a word start becomes Pascal
// case ("IPACLRuleEndpoint" → "IpAclRuleEndpoint"), longest match first.
func pascalAcronyms(name string) string {
	acr := publicSurface().Acronyms
	keys := sortedKeys(acr)
	sort.SliceStable(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })
	var b strings.Builder
	boundary := true
	for i := 0; i < len(name); {
		matched := false
		if boundary || (i > 0 && !unicode.IsUpper(rune(name[i-1]))) {
			for _, k := range keys {
				if !strings.HasPrefix(name[i:], k) {
					continue
				}
				next := i + len(k)
				if next < len(name) && unicode.IsLower(rune(name[next])) {
					continue // the start of a longer word ("IPsec" is not IP+sec)
				}
				b.WriteString(acr[k])
				i, matched, boundary = next, true, true
				break
			}
		}
		if matched {
			continue
		}
		b.WriteByte(name[i])
		boundary = false
		i++
	}
	return b.String()
}

// publicTypeName is R7's name part: the noise words gone, acronyms Pascal.
func publicTypeName(short string) string {
	n := short
	for _, w := range publicSurface().TypeNoise {
		if rest, ok := strings.CutPrefix(n, w); ok && rest != "" && unicode.IsUpper(rune(rest[0])) {
			n = rest
			break
		}
	}
	// "Dto" at a word end anywhere ("McLagDomainDtoPageDto" → "McLagDomainPage").
	var b strings.Builder
	for i := 0; i < len(n); {
		if strings.HasPrefix(n[i:], "Dto") && (i+3 == len(n) || unicode.IsUpper(rune(n[i+3]))) && i > 0 {
			i += 3
			continue
		}
		b.WriteByte(n[i])
		i++
	}
	return pascalAcronyms(b.String())
}

// publicTypeTokens is R7: each type is named by publicTypeName and placed in
// the module every resource and function that reaches it shares, else index.
// A collision, or a type named like a resource of its module (one SDK class
// name for two things), is a build error.
func publicTypeTokens(s *GenState, resources map[string]string, known func(string) bool) (map[string]string, error) {
	edges := map[string][]string{}
	refsOf := func(collect func(func(*pschema.TypeSpec))) []string {
		set := map[string]bool{}
		collect(func(ts *pschema.TypeSpec) {
			walkTypeSpec(ts, func(t *pschema.TypeSpec) {
				if tok := refTypeToken(t.Ref); tok != "" {
					set[tok] = true
				}
			})
		})
		return sortedKeys(set)
	}
	props := func(ps map[string]pschema.PropertySpec) func(func(*pschema.TypeSpec)) {
		return func(fn func(*pschema.TypeSpec)) {
			for _, k := range sortedKeys(ps) {
				p := ps[k]
				fn(&p.TypeSpec)
			}
		}
	}
	for _, tok := range sortedKeys(s.Pkg.Types) {
		edges[tok] = refsOf(props(s.Pkg.Types[tok].Properties))
	}
	modules := map[string]map[string]bool{}
	var reach func(tok, module string)
	reach = func(tok, module string) {
		if modules[tok] == nil {
			modules[tok] = map[string]bool{}
		}
		if modules[tok][module] {
			return
		}
		modules[tok][module] = true
		for _, e := range edges[tok] {
			reach(e, module)
		}
	}
	// users[type] are the resources that reach it (by public token).
	users := map[string]map[string]bool{}
	var use func(tok, res string)
	use = func(tok, res string) {
		if users[tok] == nil {
			users[tok] = map[string]bool{}
		}
		if users[tok][res] {
			return
		}
		users[tok][res] = true
		for _, e := range edges[tok] {
			use(e, res)
		}
	}
	for _, tok := range sortedKeys(s.Pkg.Resources) {
		r := s.Pkg.Resources[tok]
		for _, e := range append(refsOf(props(r.Properties)), refsOf(props(r.InputProperties))...) {
			reach(e, tokenModule(tok))
			use(e, tok)
		}
	}
	// stageName[public resource token] is its stage short name.
	stageName := map[string]string{}
	for old, nt := range resources {
		_, stageName[nt] = splitToken(old)
	}
	for _, tok := range sortedKeys(s.Pkg.Functions) {
		f := s.Pkg.Functions[tok]
		roots := []string{}
		if f.Inputs != nil {
			roots = append(roots, refsOf(props(f.Inputs.Properties))...)
		}
		if f.Outputs != nil {
			roots = append(roots, refsOf(props(f.Outputs.Properties))...)
		}
		if f.ReturnType != nil {
			if f.ReturnType.TypeSpec != nil {
				ts := f.ReturnType.TypeSpec
				roots = append(roots, refsOf(func(fn func(*pschema.TypeSpec)) { fn(ts) })...)
			}
			if f.ReturnType.ObjectTypeSpec != nil {
				roots = append(roots, refsOf(props(f.ReturnType.ObjectTypeSpec.Properties))...)
			}
		}
		for _, e := range roots {
			reach(e, tokenModule(tok))
		}
	}
	r7 := map[string]string{}
	for _, tok := range sortedKeys(s.Pkg.Types) {
		module := "index"
		if ms := modules[tok]; len(ms) == 1 {
			module = sortedKeys(ms)[0]
		}
		_, short := splitToken(tok)
		name := publicTypeName(short)
		// A type named after the stage name of the one resource that uses it
		// takes that resource's public name ("QosRuleSource" of qos:Rule →
		// "RuleSource"), as R2/R3 renamed the resource.
		if us := users[tok]; len(us) == 1 {
			res := sortedKeys(us)[0]
			if rest, ok := strings.CutPrefix(short, stageName[res]); ok && rest != "" && unicode.IsUpper(rune(rest[0])) {
				_, pub := splitToken(res)
				name = pascalAcronyms(pub + rest)
			}
		}
		r7[tok] = "unifi:" + module + ":" + name
	}
	tn, err := newTypeNamer(s)
	if err != nil {
		return nil, err
	}
	out, err := tn.names(r7, func(tok string) bool { return len(s.Pkg.Types[tok].Enum) > 0 }, known)
	if err != nil {
		return nil, err
	}
	owner := map[string]string{}
	for _, tok := range sortedKeys(out) {
		nt := out[tok]
		if prev, dup := owner[nt]; dup {
			return nil, fmt.Errorf("public-surface: types %q and %q both map to %q", prev, tok, nt)
		}
		if _, clash := s.Pkg.Resources[nt]; clash {
			return nil, fmt.Errorf("public-surface: type %q maps to %q, the token of a resource", tok, nt)
		}
		owner[nt] = tok
	}
	return out, nil
}

// functionDescription describes a function in domain terms, from its public
// name (the spec's "Get DNS Policy" summaries name an HTTP verb and, for the
// split variants, the wrong thing): "Reads one A record." / "Lists the sites."
func functionDescription(tok string, byID bool) string {
	_, short := splitToken(tok)
	m := funcVerbRE.FindStringSubmatch(short)
	if m == nil {
		return ""
	}
	words := inDomain(tok, humanize(m[2]))
	switch {
	case m[1] == "list":
		return "Lists the " + words + "."
	case byID:
		return "Reads one " + words + "."
	}
	return "Reads the " + words + "."
}

// inDomain puts the module's word (publicSurface.moduleWords) before the
// words of a name, unless one of them already is it (singular or plural):
// "rule" in qos is "QoS rule", "VPN client" in client stays as it is.
func inDomain(tok, words string) string {
	if namesDomain(tok, words) {
		return words
	}
	return moduleWordOf(tok) + " " + words
}

// moduleWordOf is the moduleWords entry of a token's module.
func moduleWordOf(tok string) string {
	mod, _ := splitToken(tok)
	parts := strings.Split(strings.TrimSuffix(mod, ":"), ":")
	return publicSurface().ModuleWords[parts[len(parts)-1]]
}

// namesDomain reports whether text names the domain of tok's module: the
// module has no word, or a word of text (punctuation aside) is it, singular
// or plural, in any case.
func namesDomain(tok, text string) bool {
	mw := strings.ToLower(moduleWordOf(tok))
	if mw == "" {
		return true
	}
	for _, w := range strings.Fields(text) {
		l := strings.ToLower(strings.TrimRight(w, ".,;:'"))
		if l == mw || l == mw+"s" || l == mw+"'s" {
			return true
		}
	}
	return false
}

// humanize turns a Pascal name into words: "SiteToSiteTunnels" → "site to
// site tunnels", acronyms in their usual case ("Ipv4Rule" → "IPv4 rule").
func humanize(name string) string {
	// Two spellings can share a Pascal form (IPv4, IpV4 → Ipv4): the first
	// in sorted order is the usual one, so the choice is deterministic.
	upper := map[string]string{}
	acr := publicSurface().Acronyms
	for _, k := range sortedKeys(acr) {
		if _, ok := upper[acr[k]]; !ok {
			upper[acr[k]] = k
		}
	}
	ws := camelWords(name)
	for i, w := range ws {
		if u, ok := upper[w]; ok {
			ws[i] = u
			continue
		}
		if u, ok := upper[strings.TrimSuffix(w, "s")]; ok && strings.HasSuffix(w, "s") {
			ws[i] = u + "s" // a plural acronym ("Lags" → "LAGs")
			continue
		}
		if len(w) == 1 {
			continue // a one-letter word is a name (an A record)
		}
		ws[i] = strings.ToLower(w)
	}
	return strings.Join(ws, " ")
}
