package contract

import (
	"fmt"
	"regexp"
)

// The C2 separation lint (contract-first.md §3): a contract file names no
// wire fact (no path, wire field name, backend or envelope), and a binding
// names no public fact but the public name it binds (its format,
// bindings.schema.json, has no key for one; Check resolves every name).
var (
	// reWireText is a backend word or a wire detail in contract text.
	reWireText = regexp.MustCompile(`\b(private|official|classic|PRIVATE|binding|bindings|Dto|envelope|networkBaseUrl)\b` +
		`|Integration API|/proxy/|/v\d+/|/api/s/|/integration|rest/|\{[a-zA-Z]+\}|\b(GET|POST|PUT|PATCH|DELETE) /`)
	reFieldName = regexp.MustCompile(`^[a-z][A-Za-z0-9]*$`)
	reTypeName  = regexp.MustCompile(`^[A-Z][A-Za-z0-9]*$`)
	reFuncName  = regexp.MustCompile(`^(get|list)[A-Z][A-Za-z0-9]*$`)
)

// LintSeparation is C2 over the loaded contract and bindings.
func (p *Package) LintSeparation() []string {
	var errs []string
	bad := func(f string, a ...any) { errs = append(errs, fmt.Sprintf(f, a...)) }
	text := func(where, s string) {
		if m := reWireText.FindString(s); m != "" {
			bad("%s: names a wire fact (%q)", where, m)
		}
	}
	text("provider.yaml description", p.Provider.Description)
	text("provider.yaml providerDescription", p.Provider.ProviderDescription)
	text("provider.yaml siteInput", p.Provider.SiteInput.Resource+" "+p.Provider.SiteInput.Function)
	for _, k := range sortedKeys(p.Provider.Config) {
		if !reFieldName.MatchString(k) {
			bad("provider.yaml config %q: not a public name", k)
		}
		text("provider.yaml config "+k, p.Provider.Config[k].Description)
	}
	for _, mn := range sortedKeys(p.Modules) {
		m := p.Modules[mn]
		// The wire names this module's bindings know that are not public.
		wire := map[string]bool{}
		if b := p.Bindings[mn]; b != nil {
			var walk func(fs map[string]*BindField)
			walk = func(fs map[string]*BindField) {
				for k, f := range fs {
					if f.Wire != "" && f.Wire != k {
						wire[f.Wire] = true
					}
					walk(f.Fields)
					for _, it := range []*BindField{f.Items, f.Values} {
						if it != nil {
							walk(it.Fields)
						}
					}
				}
			}
			for _, kb := range b.Resources {
				walk(kb.Fields)
			}
		}
		var fields func(where string, fs Fields)
		var one func(where string, f *Field)
		one = func(where string, f *Field) {
			text(where, f.Description)
			if f.Items != nil {
				one(where+"[]", f.Items)
			}
			if f.Output != nil {
				one(where+".output", f.Output)
			}
		}
		fields = func(where string, fs Fields) {
			for _, n := range fs.Names() {
				w := where + "." + n
				if !reFieldName.MatchString(n) {
					bad("%s: field name is not a public name", w)
				}
				if wire[n] {
					bad("%s: field named as the wire names it", w)
				}
				one(w, fs.Get(n))
			}
		}
		for _, rn := range sortedKeys(m.Resources) {
			r := m.Resources[rn]
			if !reTypeName.MatchString(rn) {
				bad("%s.%s: resource name is not a public name", mn, rn)
			}
			text(mn+"."+rn, r.Description)
			fields(mn+"."+rn, r.Fields)
		}
		for _, fn := range sortedKeys(m.Functions) {
			f := m.Functions[fn]
			if !reFuncName.MatchString(fn) {
				bad("%s.%s: function name is neither get<X> nor list<X>", mn, fn)
			}
			text(mn+"."+fn, f.Description)
			fields(mn+"."+fn, f.Inputs)
		}
		for _, tn := range sortedKeys(m.Types) {
			t := m.Types[tn]
			if !reTypeName.MatchString(tn) {
				bad("%s.%s: type name is not a public name", mn, tn)
			}
			text(mn+"."+tn, t.Description)
			for _, v := range t.Values {
				text(fmt.Sprintf("%s.%s.%v", mn, tn, v.Value), v.Description)
			}
			fields(mn+"."+tn, t.Fields)
		}
	}
	return errs
}

// BorrowedDocs counts the descriptions still borrowed from the pinned spec
// (bindings docs:). The count only shrinks: each is replaced by our own
// words in the contract.
func (p *Package) BorrowedDocs() int {
	n := 0
	for _, b := range p.Bindings {
		n += len(b.Docs)
	}
	return n
}
