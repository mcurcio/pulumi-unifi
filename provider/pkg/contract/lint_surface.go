package contract

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"

	pschema "github.com/pulumi/pulumi/pkg/v3/codegen/schema"
)

// Leak-lint rules (docs/design/public-surface.md §9.1). The first six are
// backend leaks and are never allowlisted; the next three are shape defects,
// of which only const-discriminator-input is still known and may sit in the
// ratchet allowlist (testdata/leak-allowlist.txt) until it is fixed (the
// other two are fixed, so never allowlisted again); the naming rules after
// them are never allowlisted.
const (
	RuleGrammar        = "grammar"                   // token outside TokenGrammar or the closed module list
	RuleVersion        = "version"                   // a URL version in a token
	RuleBackendWord    = "backend-word"              // a backend or codegen word in a name
	RuleWireName       = "wire-name"                 // a property or config key spelled as the wire spells it
	RuleRemovedConfig  = "removed-config"            // a config key the one connection model removed
	RuleDescription    = "description"               // a backend word or wire detail in a description
	RuleDiscOnly       = "discriminator-only"        // an object type holding only its discriminator
	RulePageEnvelope   = "page-envelope"             // a list function returning more (or other) than its items
	RuleConstDiscInput = "const-discriminator-input" // a const discriminator as a resource input
	// The naming rules (docs/design/public-surface.md §2.2, §2.6, §14.1):
	// never allowlisted, so a name the gen rules would not give cannot ship.
	RuleModuleWord    = "module-word"     // a name that repeats its module word (R2)
	RuleNoiseWord     = "noise-word"      // a codegen or request/response word in a name
	RuleRepeatedWord  = "repeated-word"   // a word said twice in a row
	RuleAcronymCase   = "acronym-case"    // an acronym or unit not in Pascal case (R6)
	RuleGetterResult  = "getter-result"   // a getter's result not named <X>Result / <X>
	RuleGetterID      = "getter-id"       // a getter keyed by an input other than id
	RuleListResult    = "list-result"     // a list not named list<Plural> / its page not <Singular>Page
	RuleListItem      = "list-item"       // a list item named <X>Result (a getter's answer) or <X> for a resource <X>, not <X>Summary
	RuleFunctionVerb  = "function-verb"   // a function that is neither get<X> nor list<Plural>
	RuleEnumValueName = "enum-value-name" // an enum value name no SDK can spell
	RuleDomain        = "domain"          // a function description that does not name its module's domain
)

// AllowlistableRules are the shape-defect rules the ratchet allowlist may
// hold: the one known defect left. A fixed class leaves this set, so it
// cannot come back (page-envelope: every list returns its items alone,
// owner decision P1, 2026-12-01).
var AllowlistableRules = map[string]bool{RuleConstDiscInput: true}

// Violation is one leak-lint finding: Rule and Subject form the allowlist line.
type Violation struct {
	Rule    string
	Subject string // a token, or token.property
	Detail  string
}

// Line is the allowlist form, "<rule> <subject>".
func (v Violation) Line() string { return v.Rule + " " + v.Subject }

func (v Violation) String() string { return v.Line() + ": " + v.Detail }

var (
	reVersion  = regexp.MustCompile(`/v\d|v\d+:`)
	reWirePath = regexp.MustCompile("`[a-z-]+/[a-z]")
	// reHTTPPath is an unquoted request line or API path ("POST /v2/...",
	// "/api/s/default/...").
	reHTTPPath  = regexp.MustCompile(`\b(GET|POST|PUT|PATCH|DELETE) /|(^|[\s(])/api/`)
	reVerbStart = regexp.MustCompile(`^(Create|Get|List|Update|Delete) `)
	// descWords are matched as whole words (case-sensitive, so "Private" in
	// a vendor sentence about private networks is not "private" the API).
	descWords   = []string{"private", "official", "PRIVATE", "binding", "Dto", "classic", "v2", "V2"}
	descStrings = []string{"Integration API", "/proxy/", "/v1/", "/v2/", "/api/s/", "/integration", "rest/",
		"requestPath", "private:", "official:"}
	nameWords = map[string]bool{"private": true, "official": true, "classic": true, "integration": true,
		"dto": true, "rest": true, "uos": true, "v2": true}
	// wirePrefixes are camel-case first words that mark a controller-internal
	// field carried over from the wire (attr_hidden_id -> attrHiddenId).
	wirePrefixes = map[string]bool{"attr": true}
	// noiseWords are camel-case words no public name carries: codegen and
	// request/response noise, and the list-item/detail split of the spec
	// (a list item is a <Name>Summary, a full shape a plain <Name>).
	noiseWords = map[string]bool{"Properties": true, "Detail": true, "Details": true, "Overview": true,
		"Object": true, "Dto": true, "Integration": true, "Response": true, "Request": true, "Item": true,
		"Family": true}
	// reNoiseSuffix is a numeric or hash suffix, or an underscore ("_family").
	reNoiseSuffix = regexp.MustCompile(`(_|[0-9]{2,}$|[0-9a-f]{6,}$)`)
	// unitSpellings are unit symbols spelled with an inner capital (R6 for
	// units: Ghz, Mhz, Megabytes).
	unitSpellings = []string{"GHz", "MHz", "MBytes", "KBps", "KHz"}
	// RemovedConfigKeys are config keys the one connection model removed
	// (docs/design/public-surface.md §4); none may come back.
	RemovedConfigKeys = []string{"networkBaseUrl"}
)

// LintPublicSurface runs every leak rule over the schema: tokens, modules,
// type and property names, enum names, config keys and every description.
func LintPublicSurface(pkg pschema.PackageSpec) []Violation {
	modules := map[string]bool{}
	for m := range ModuleWords {
		modules[m] = true
	}
	var out []Violation
	var descWire func(subject, d string)
	add := func(rule, subject, f string, a ...any) {
		out = append(out, Violation{Rule: rule, Subject: subject, Detail: fmt.Sprintf(f, a...)})
	}
	token := func(tok string, fn bool) {
		parts := strings.Split(tok, ":")
		if len(parts) != 3 || parts[0] != packageName || !modules[parts[1]] {
			add(RuleGrammar, tok, "module %q is not in the closed module list", tokenModule(tok))
		} else if fn && !regexp.MustCompile(`^[a-z][A-Za-z0-9]*$`).MatchString(parts[2]) ||
			!fn && !regexp.MustCompile(`^[A-Z][A-Za-z0-9]*$`).MatchString(parts[2]) {
			add(RuleGrammar, tok, "name %q breaks TokenGrammar", parts[2])
		}
		if reVersion.MatchString(tok) {
			add(RuleVersion, tok, "a URL version in the token")
		}
		for _, w := range nameWordsOf(tok) {
			add(RuleBackendWord, tok, "the token names %q", w)
		}
	}
	desc := func(subject, d string) {
		descWire(subject, d)
	}
	top := func(subject, d string) {
		desc(subject, d)
		if reVerbStart.MatchString(d) {
			add(RuleDescription, subject, "the description is an HTTP-verb summary")
		}
	}
	descWire = func(subject, d string) {
		for _, w := range descWords {
			if hasWord(d, w) {
				add(RuleDescription, subject, "the description says %q", w)
			}
		}
		for _, w := range descStrings {
			if strings.Contains(d, w) {
				add(RuleDescription, subject, "the description says %q", w)
			}
		}
		if reWirePath.MatchString(d) {
			add(RuleDescription, subject, "the description quotes a wire path")
		}
		if reHTTPPath.MatchString(d) {
			add(RuleDescription, subject, "the description names a request path")
		}
	}
	wireName := func(subject, name string) {
		switch {
		case strings.ContainsAny(name, "_-"):
			add(RuleWireName, subject, "%q is a wire name (snake case), not a Pulumi property name", name)
		case wirePrefixes[strings.ToLower(camelWords(name)[0])]:
			add(RuleWireName, subject, "%q is a controller-internal wire field", name)
		}
	}
	props := func(owner string, ps map[string]pschema.PropertySpec) {
		for _, p := range sortedKeys(ps) {
			for _, w := range nameWordsOf(p) {
				add(RuleBackendWord, owner+"."+p, "the property names %q", w)
			}
			wireName(owner+"."+p, p)
			desc(owner+"."+p, ps[p].Description)
		}
	}
	removed := func(subject, key string) {
		for _, r := range RemovedConfigKeys {
			if key == r {
				add(RuleRemovedConfig, subject, "%q was removed (one connection model)", key)
			}
		}
	}

	// name runs the naming rules over a token's name (or a property name):
	// noise words and suffixes, a word said twice, acronym and unit case.
	name := func(subject, n string, typeLike bool) {
		ws := camelWords(n)
		for i, w := range ws {
			if typeLike && noiseWords[w] {
				add(RuleNoiseWord, subject, "%q carries the noise word %q", n, w)
			}
			if i > 0 && w == ws[i-1] && len(w) > 1 {
				add(RuleRepeatedWord, subject, "%q says %q twice", n, w)
			}
			letters, upper := 0, 0
			for _, r := range w {
				if unicode.IsLetter(r) {
					letters++
					if unicode.IsUpper(r) {
						upper++
					}
				}
			}
			if upper >= 2 && upper == letters {
				add(RuleAcronymCase, subject, "%q spells %q in capitals (acronyms are Pascal case)", n, w)
			}
		}
		for _, u := range unitSpellings {
			if strings.Contains(n, u) {
				add(RuleAcronymCase, subject, "%q spells the unit %q (units are Pascal words)", n, u)
			}
		}
		if typeLike && reNoiseSuffix.MatchString(n) {
			add(RuleNoiseWord, subject, "%q has a numeric, hash or underscore suffix", n)
		}
	}
	// moduleWord is R2 over a token: its name (a function's subject) does
	// not start with its module word, except the module's own entity in a
	// role (client:ClientPage, device:DeviceSummary).
	moduleWord := func(tok, n string) {
		if rest, ok := startsWithWord(n, pascalWord(tokenModule(tok))); ok && !roleSuffixes[rest] {
			add(RuleModuleWord, tok, "%q repeats its module word", n)
		}
	}
	propNames := func(owner string, ps map[string]pschema.PropertySpec) {
		for _, p := range sortedKeys(ps) {
			name(owner+"."+p, p, false)
		}
	}

	desc("package", pkg.Description)
	for _, k := range sortedKeys(pkg.Config.Variables) {
		for _, w := range nameWordsOf(k) {
			add(RuleBackendWord, "config."+k, "the config key names %q", w)
		}
		wireName("config."+k, k)
		removed("config."+k, k)
		desc("config."+k, pkg.Config.Variables[k].Description)
	}
	if pkg.Provider != nil {
		for _, k := range sortedKeys(pkg.Provider.InputProperties) {
			removed("provider."+k, k)
		}
		props("provider", pkg.Provider.InputProperties)
	}
	for _, tok := range sortedKeys(pkg.Resources) {
		r := pkg.Resources[tok]
		token(tok, false)
		_, short := splitToken(tok)
		name(tok, short, true)
		moduleWord(tok, short)
		propNames(tok, r.InputProperties)
		propNames(tok, r.Properties)
		top(tok, r.Description)
		props(tok, r.Properties)
		props(tok, r.InputProperties)
		for _, p := range sortedKeys(r.InputProperties) {
			if r.InputProperties[p].Const != nil {
				add(RuleConstDiscInput, tok+"."+p, "a const discriminator is a resource input")
			}
		}
	}
	for _, tok := range sortedKeys(pkg.Functions) {
		f := pkg.Functions[tok]
		token(tok, true)
		top(tok, f.Description)
		if !namesDomain(tok, f.Description) {
			add(RuleDomain, tok, "the description %q does not say %q", f.Description, moduleWordOf(tok))
		}
		functionNaming(pkg, tok, f, add)
		if f.Inputs != nil {
			propNames(tok, f.Inputs.Properties)
		}
		if f.Inputs != nil {
			props(tok, f.Inputs.Properties)
		}
		if f.Outputs != nil {
			props(tok, f.Outputs.Properties)
		}
		if _, short := splitToken(tok); strings.HasPrefix(short, "list") {
			if rt := functionReturnTypeToken(f); rt != "" {
				if t, ok := pkg.Types[rt]; ok && !itemsOnly(t) {
					add(RulePageEnvelope, tok, "returns %s, not its items alone (one required list field %q)", rt, ItemsField)
				}
			}
		}
	}
	for _, tok := range sortedKeys(pkg.Types) {
		t := pkg.Types[tok]
		token(tok, false)
		_, short := splitToken(tok)
		name(tok, short, true)
		moduleWord(tok, short)
		propNames(tok, t.Properties)
		for _, e := range t.Enum {
			if n := enumValueName(e); n != "" && !unicode.IsLetter(rune(n[0])) {
				add(RuleEnumValueName, tok, "the enum value name %q does not start with a letter", n)
			}
		}
		for _, p := range []string{"Get", "List"} {
			if rest, ok := strings.CutPrefix(short, p); ok && rest != "" && unicode.IsUpper(rune(rest[0])) {
				add(RuleBackendWord, tok, "the type name starts with %q", p)
			}
		}
		desc(tok, t.Description)
		props(tok, t.Properties)
		for _, e := range t.Enum {
			desc(tok+"."+e.Name, e.Description)
		}
		// A family base collapsed to its discriminator (a free string) is the
		// defect; a variant whose fixed discriminator is all it says (a
		// policy's ALLOW action, a const) or an object of one closed value (an
		// enum) is complete.
		if len(t.Properties) == 1 && len(t.Enum) == 0 {
			if p, only := t.Properties["type"]; only && p.Const == nil && p.Ref == "" {
				add(RuleDiscOnly, tok, "the type holds only its discriminator")
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].String() < out[j].String() })
	return out
}

// functionNaming is R5 and §2.4/§2.6 over one function: get<X> returns
// <X>Result (a resource <X> in its module) or <X>, and is keyed by `id`
// alone (plus the optional siteId); list<Plural> returns <Singular>Page,
// whose items are never <X>Result (a getter's answer alone; the item that
// summarizes it is <X>Summary) nor named as a resource; nothing else is a
// function name.
func functionNaming(pkg pschema.PackageSpec, tok string, f pschema.FunctionSpec, add func(rule, subject, f string, a ...any)) {
	_, short := splitToken(tok)
	m := funcVerbRE.FindStringSubmatch(short)
	if m == nil || m[2] == "" || !unicode.IsUpper(rune(m[2][0])) {
		add(RuleFunctionVerb, tok, "%q is neither get<X> nor list<Plural>", short)
		return
	}
	mod, x := tokenModule(tok), m[2]
	if rest, ok := startsWithWord(x, pascalWord(mod)); ok && !roleSuffixes[rest] {
		add(RuleModuleWord, tok, "%q repeats its module word", short)
	}
	rt := functionReturnTypeToken(f)
	switch m[1] {
	case "get":
		want := "unifi:" + mod + ":" + x
		if _, res := pkg.Resources[want]; res {
			want += "Result"
		}
		if rt != want {
			add(RuleGetterResult, tok, "returns %s, not %s", rt, want)
		}
		if f.Inputs != nil {
			for _, p := range sortedKeys(f.Inputs.Properties) {
				if p != "id" && p != "siteId" {
					add(RuleGetterID, tok, "is keyed by %q, not id", p)
				}
			}
		}
	case "list":
		if !strings.HasSuffix(x, "s") {
			add(RuleListResult, tok, "%q does not name a plural", short)
		}
		if want := "unifi:" + mod + ":" + singular(x) + "Page"; rt != want {
			add(RuleListResult, tok, "returns %s, not %s", rt, want)
		}
		for _, it := range listItemTypes(pkg, rt) {
			_, n := splitToken(it)
			_, isResource := pkg.Resources[it]
			if x, ok := strings.CutSuffix(n, "Result"); ok || isResource {
				if !ok {
					x = n
				}
				add(RuleListItem, tok, "lists %s, not %sSummary (<X>Result is a getter's answer)", it, x)
			}
		}
	}
}

// itemsOnly says whether a list's result type holds its items alone: one
// property, ItemsField, a required array (no count, total, offset or
// limit: the list is every row, so they would only repeat its length).
func itemsOnly(t pschema.ComplexTypeSpec) bool {
	items, ok := t.Properties[ItemsField]
	if !ok || len(t.Properties) != 1 || items.Type != "array" {
		return false
	}
	for _, r := range t.Required {
		if r == ItemsField {
			return true
		}
	}
	return false
}

// listItemTypes are the type tokens a list's page holds: its items, a named
// type or each member of a union.
func listItemTypes(pkg pschema.PackageSpec, page string) []string {
	data, ok := pkg.Types[page].Properties[ItemsField]
	if !ok || data.Items == nil {
		return nil
	}
	var out []string
	for _, ts := range append([]pschema.TypeSpec{*data.Items}, data.Items.OneOf...) {
		if ref, ok := strings.CutPrefix(ts.Ref, "#/types/"); ok {
			out = append(out, ref)
		}
	}
	return out
}

// nameWordsOf returns the backend words among a name's camel-case words.
func nameWordsOf(name string) []string {
	var out []string
	seen := map[string]bool{}
	for _, part := range strings.FieldsFunc(name, func(r rune) bool { return r == ':' || r == '/' || r == '.' || r == '-' || r == '_' }) {
		for _, w := range camelWords(part) {
			lw := strings.ToLower(w)
			if nameWords[lw] && !seen[lw] {
				seen[lw] = true
				out = append(out, lw)
			}
		}
	}
	return out
}

// camelWords splits "IntegrationDnsPolicyV2Dto" into Integration, Dns,
// Policy, V2, Dto: a word is an upper-case run (with its digits) or an upper
// letter followed by lower case.
func camelWords(s string) []string {
	var out []string
	r := []rune(s)
	start := 0
	for i := 1; i < len(r); i++ {
		prev, cur := r[i-1], r[i]
		split := unicode.IsLower(prev) && unicode.IsUpper(cur) ||
			unicode.IsDigit(prev) && unicode.IsUpper(cur) ||
			unicode.IsUpper(prev) && unicode.IsUpper(cur) && i+1 < len(r) && unicode.IsLower(r[i+1])
		if split {
			out = append(out, string(r[start:i]))
			start = i
		}
	}
	return append(out, string(r[start:]))
}

// hasWord reports w in d as a whole word.
func hasWord(d, w string) bool {
	for i := 0; ; {
		j := strings.Index(d[i:], w)
		if j < 0 {
			return false
		}
		j += i
		before := j == 0 || !isWordRune(rune(d[j-1]))
		end := j + len(w)
		after := end == len(d) || !isWordRune(rune(d[end]))
		if before && after {
			return true
		}
		i = j + 1
	}
}

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' }

// LeakAllowlistErrors checks the lint against the ratchet allowlist (one
// "<rule> <subject>" per line, sorted; # comments): a violation not listed
// fails, a listed line of a rule that may not be allowlisted fails, and a
// listed line that no longer violates fails, so the list can only shrink.
// With full false (the spec stage alone) a line whose subject is not in the
// schema (a model kind's) is not judged stale.
func LeakAllowlistErrors(pkg pschema.PackageSpec, allowlist []byte, full bool) []string {
	var errs []string
	allowed := map[string]bool{}
	var lines []string
	for _, l := range strings.Split(string(allowlist), "\n") {
		if l = strings.TrimSpace(l); l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		rule, _, _ := strings.Cut(l, " ")
		if !AllowlistableRules[rule] {
			errs = append(errs, fmt.Sprintf("allowlist: %q: rule %s may not be allowlisted", l, rule))
		}
		allowed[l] = true
		lines = append(lines, l)
	}
	if !sort.StringsAreSorted(lines) {
		errs = append(errs, "allowlist: lines are not sorted")
	}
	seen := map[string]bool{}
	for _, v := range LintPublicSurface(pkg) {
		seen[v.Line()] = true
		if !allowed[v.Line()] {
			errs = append(errs, "leak: "+v.String())
		}
	}
	for _, l := range lines {
		if seen[l] {
			continue
		}
		_, subj, _ := strings.Cut(l, " ")
		tok, _, _ := strings.Cut(subj, ".")
		_, r := pkg.Resources[tok]
		_, f := pkg.Functions[tok]
		_, ty := pkg.Types[tok]
		if full || r || f || ty {
			errs = append(errs, fmt.Sprintf("allowlist: %q no longer violates: delete the line (the list only shrinks)", l))
		}
	}
	return errs
}

// startsWithWord says whether name starts with the camel-case word prefix,
// and returns the rest.
func startsWithWord(name, prefix string) (string, bool) {
	rest, ok := strings.CutPrefix(name, prefix)
	return rest, ok && rest != "" && unicode.IsUpper(rune(rest[0]))
}

// ModuleWords is the closed module list (docs/api-standards.yaml modules:
// must equal it), with each module's word in a function description, so a
// getter or a list names its domain ("Reads one QoS rule.", "Lists the DNS
// records."). "" for the modules whose names are unambiguous alone.
var ModuleWords = map[string]string{
	"index":    "",
	"network":  "network",
	"wifi":     "Wi-Fi",
	"firewall": "firewall",
	"acl":      "ACL",
	"dns":      "DNS",
	"qos":      "QoS",
	"dpi":      "DPI",
	"vpn":      "VPN",
	"client":   "client",
	"device":   "device",
	"system":   "",
}

// moduleWordOf is the word of a token's module.
func moduleWordOf(tok string) string {
	mod, _ := splitToken(tok)
	return ModuleWords[mod]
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

func pascalWord(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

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

// enumValueName is the name an SDK gives an enum value: its Name, else its
// string value.
func enumValueName(e pschema.EnumValueSpec) string {
	if e.Name != "" {
		return e.Name
	}
	v, _ := e.Value.(string)
	return v
}

// The lint's token helpers.
var funcVerbRE = regexp.MustCompile(`^(get|list)(.*)$`)

// tokenModule is a token's module ("dns" of unifi:dns:ARecord).
func tokenModule(tok string) string {
	mod, _ := splitToken(tok)
	return mod
}

// functionReturnTypeToken is the type token a function returns, or "".
func functionReturnTypeToken(f pschema.FunctionSpec) string {
	if f.ReturnType == nil || f.ReturnType.TypeSpec == nil {
		return ""
	}
	ref, ok := strings.CutPrefix(f.ReturnType.TypeSpec.Ref, "#/types/")
	if !ok {
		return ""
	}
	return ref
}

// packageName is the package every public token belongs to.
const packageName = "unifi"
