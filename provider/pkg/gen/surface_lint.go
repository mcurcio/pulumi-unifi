package gen

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"

	pschema "github.com/pulumi/pulumi/pkg/v3/codegen/schema"
)

// Leak-lint rules (docs/design/public-surface.md §9.1). The first six are
// backend leaks and are never allowlisted; the last three are known shape
// defects that the ratchet allowlist (testdata/leak-allowlist.txt) may carry
// until each is fixed.
const (
	RuleGrammar        = "grammar"                   // token outside TokenGrammar or the closed module list
	RuleVersion        = "version"                   // a URL version in a token
	RuleBackendWord    = "backend-word"              // a backend or codegen word in a name
	RuleWireName       = "wire-name"                 // a property or config key spelled as the wire spells it
	RuleRemovedConfig  = "removed-config"            // a config key the one connection model removed
	RuleDescription    = "description"               // a backend word or wire detail in a description
	RuleDiscOnly       = "discriminator-only"        // an object type holding only its discriminator
	RulePageEnvelope   = "page-envelope"             // a list function returning a page envelope
	RuleConstDiscInput = "const-discriminator-input" // a const discriminator as a resource input
)

// AllowlistableRules are the shape-defect rules the ratchet allowlist may hold.
var AllowlistableRules = map[string]bool{RuleDiscOnly: true, RulePageEnvelope: true, RuleConstDiscInput: true}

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
	// RemovedConfigKeys are config keys the one connection model removed
	// (docs/design/public-surface.md §4); none may come back.
	RemovedConfigKeys = []string{"networkBaseUrl"}
)

// LintPublicSurface runs every leak rule over the schema: tokens, modules,
// type and property names, enum names, config keys and every description.
func LintPublicSurface(pkg pschema.PackageSpec) []Violation {
	modules := map[string]bool{}
	for _, m := range publicSurface().Modules {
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
		if f.Inputs != nil {
			props(tok, f.Inputs.Properties)
		}
		if f.Outputs != nil {
			props(tok, f.Outputs.Properties)
		}
		if _, short := splitToken(tok); strings.HasPrefix(short, "list") {
			if rt := functionReturnTypeToken(f); rt != "" {
				if t, ok := pkg.Types[rt]; ok {
					for _, p := range []string{"count", "totalCount", "offset", "limit"} {
						if _, has := t.Properties[p]; has {
							add(RulePageEnvelope, tok, "returns the page envelope %s", rt)
							break
						}
					}
				}
			}
		}
	}
	for _, tok := range sortedKeys(pkg.Types) {
		t := pkg.Types[tok]
		token(tok, false)
		_, short := splitToken(tok)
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
