package contract

import (
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strings"
)

// The delta classes (docs/design/contract-first.md §7.2, §7.3): additive
// needs a minor version, compatible (and binding-only) a patch, breaking a
// major and an acknowledgement in CHANGELOG.md.
const (
	Additive   = "additive"
	Compatible = "compatible"
	Breaking   = "breaking"
)

// Change is one classified difference between two contracts.
type Change struct {
	Class string
	// Subject is what changed: a public token, or token.field.
	Subject string
	Detail  string
	// Unacknowledgeable: no CHANGELOG entry makes it pass (a rename without
	// an alias: existing state would be orphaned).
	Unacknowledgeable bool
}

func (c Change) String() string { return c.Class + ": " + c.Subject + ": " + c.Detail }

type delta struct {
	base, head *Package
	out        []Change
}

func (d *delta) add(class, subject, f string, a ...any) {
	d.out = append(d.out, Change{Class: class, Subject: subject, Detail: fmt.Sprintf(f, a...)})
}

// Bump is the version step a set of changes needs (§7.3): "major" for a
// breaking change, "minor" for an additive one, "patch" for a compatible
// (or binding-only) one, "none" for no change.
func Bump(changes []Change) string {
	bump := "none"
	for _, c := range changes {
		switch {
		case c.Class == Breaking:
			return "major"
		case c.Class == Additive:
			bump = "minor"
		case c.Class == Compatible && bump == "none":
			bump = "patch"
		}
	}
	return bump
}

// Delta classifies every change from base to head, sorted by class, then
// subject.
func Delta(base, head *Package) []Change {
	d := &delta{base: base, head: head}
	d.provider()
	d.resources()
	d.functions()
	d.types()
	d.bindings()
	sort.SliceStable(d.out, func(i, j int) bool {
		a, b := d.out[i], d.out[j]
		if a.Class != b.Class {
			return a.Class < b.Class
		}
		if a.Subject != b.Subject {
			return a.Subject < b.Subject
		}
		return a.Detail < b.Detail
	})
	return d.out
}

func (d *delta) provider() {
	b, h := d.base.Provider, d.head.Provider
	if b.Name != h.Name {
		d.add(Breaking, "provider", "the package name changed from %s to %s", b.Name, h.Name)
	}
	for _, k := range sortedKeys(b.Config) {
		hc := h.Config[k]
		switch {
		case hc == nil:
			d.add(Breaking, "config:"+k, "removed")
		case b.Config[k].Type != hc.Type:
			d.add(Breaking, "config:"+k, "type %s became %s", b.Config[k].Type, hc.Type)
		case b.Config[k].Secret && !hc.Secret:
			d.add(Breaking, "config:"+k, "no longer secret")
		case !reflect.DeepEqual(b.Config[k], hc):
			d.add(Compatible, "config:"+k, "description or environment changed")
		}
	}
	for _, k := range sortedKeys(h.Config) {
		if b.Config[k] == nil {
			d.add(Additive, "config:"+k, "new")
		}
	}
	if b.Versions != h.Versions {
		d.add(Compatible, "provider", "built for Network %s (UniFi OS %s), was %s (%s)", h.Versions.Network, h.Versions.UOS, b.Versions.Network, b.Versions.UOS)
	}
	if b.Description != h.Description || b.ProviderDescription != h.ProviderDescription || b.SiteInput != h.SiteInput {
		d.add(Compatible, "provider", "descriptions changed")
	}
}

// resourceTokens lists every resource token of a package.
func resourceTokens(p *Package) map[string]*Resource {
	out := map[string]*Resource{}
	for mn, m := range p.Modules {
		for rn, r := range m.Resources {
			out[p.Token(mn, rn)] = r
		}
	}
	return out
}

func splitToken(tok string) (mod, name string) {
	parts := strings.SplitN(tok, ":", 3)
	if len(parts) != 3 {
		return "", tok
	}
	return parts[1], parts[2]
}

func (d *delta) resources() {
	base, head := resourceTokens(d.base), resourceTokens(d.head)
	aliasedBy := map[string]string{}
	for _, tok := range sortedKeys(head) {
		for _, a := range head[tok].Aliases {
			aliasedBy[a] = tok
		}
	}
	var removed []string
	for _, tok := range sortedKeys(base) {
		br := base[tok]
		hr, ok := head[tok]
		if !ok {
			nt, aliased := aliasedBy[tok]
			if !aliased {
				removed = append(removed, tok)
				continue
			}
			d.add(Compatible, tok, "renamed to %s, which keeps it as an alias", nt)
			tok, hr = nt, head[nt]
		}
		d.resource(tok, br, hr)
	}
	var added []string
	for _, tok := range sortedKeys(head) {
		if _, ok := base[tok]; ok {
			continue
		}
		renamed := false
		for _, a := range head[tok].Aliases {
			if _, was := base[a]; was {
				renamed = true
			}
		}
		if !renamed {
			added = append(added, tok)
		}
	}
	for _, tok := range removed {
		c := Change{Class: Breaking, Subject: tok, Detail: "removed (existing state of it is orphaned)"}
		for _, nt := range added {
			if sameFieldNames(base[tok], head[nt]) {
				c.Detail = fmt.Sprintf("renamed to %s without an alias (add %s to its aliases)", nt, tok)
				c.Unacknowledgeable = true
			}
		}
		d.out = append(d.out, c)
	}
	for _, tok := range added {
		d.add(Additive, tok, "new resource")
	}
}

// sameFieldNames: two resources with the same fields are one renamed.
func sameFieldNames(a, b *Resource) bool {
	x, y := append([]string(nil), a.Fields.Names()...), append([]string(nil), b.Fields.Names()...)
	sort.Strings(x)
	sort.Strings(y)
	return len(x) > 0 && strings.Join(x, ",") == strings.Join(y, ",")
}

func (d *delta) resource(tok string, b, h *Resource) {
	hal := map[string]bool{}
	for _, a := range h.Aliases {
		hal[a] = true
	}
	for _, a := range b.Aliases {
		if !hal[a] {
			d.add(Breaking, tok, "alias %s removed (state under it no longer migrates)", a)
		}
	}
	bal := map[string]bool{}
	for _, a := range b.Aliases {
		bal[a] = true
	}
	for _, a := range h.Aliases {
		if !bal[a] {
			d.add(Compatible, tok, "new alias %s", a)
		}
	}
	if b.SiteScoped != h.SiteScoped || b.Shape != h.Shape || b.KeyedBySite != h.KeyedBySite {
		d.add(Breaking, tok, "identity changed (site scope, shape or site keying)")
	}
	if strings.Join(b.NaturalKey, ",") != strings.Join(h.NaturalKey, ",") {
		d.add(Breaking, tok, "natural key %v became %v (import by name changes)", b.NaturalKey, h.NaturalKey)
	}
	if b.Getter != h.Getter {
		d.add(Breaking, tok, "getter %s became %s", b.Getter, h.Getter)
	}
	if b.Description != h.Description {
		d.add(Compatible, tok, "description changed")
	}
	mod, _ := splitToken(tok)
	d.fields(tok, mod, b.Fields, h.Fields, true)
}

// fields compares two field sets; resource is true for a resource's own
// fields (an input side and an output side), false for a type's or a
// function's inputs (input says which).
func (d *delta) fields(owner, mod string, b, h Fields, resource bool) {
	for _, fn := range b.Names() {
		bf, hf := b.Get(fn), h.Get(fn)
		where := owner + "." + fn
		if hf == nil {
			d.add(Breaking, where, "removed")
			continue
		}
		d.field(where, mod, bf, hf, resource)
	}
	for _, fn := range h.Names() {
		if b.Get(fn) != nil {
			continue
		}
		hf := h.Get(fn)
		where := owner + "." + fn
		switch {
		case resource && !hf.OutputOnly && hf.Required && hf.Default == nil && hf.Const == nil:
			d.add(Breaking, where, "new required input")
		case resource && hf.OutputOnly:
			d.add(Additive, where, "new output")
		default:
			d.add(Additive, where, "new optional field")
		}
	}
}

func (d *delta) field(where, mod string, b, h *Field, resource bool) {
	if !b.OutputOnly && h.OutputOnly {
		d.add(Breaking, where, "no longer an input (output only)")
	} else if b.OutputOnly && !h.OutputOnly {
		d.add(Additive, where, "now also an input")
	}
	if !h.OutputOnly {
		switch {
		case !b.Required && h.Required && h.Default == nil && h.Const == nil:
			d.add(Breaking, where, "now a required input")
		case b.Required && !h.Required:
			d.add(Compatible, where, "relaxed to optional")
		}
	}
	if b.Secret && !h.Secret {
		d.add(Breaking, where, "no longer secret (a secret value would be shown)")
	} else if !b.Secret && h.Secret {
		d.add(Compatible, where, "now secret")
	}
	if !b.ReplaceOnChange && h.ReplaceOnChange {
		d.add(Breaking, where, "a change now replaces the object")
	} else if b.ReplaceOnChange && !h.ReplaceOnChange {
		d.add(Compatible, where, "a change no longer replaces the object")
	}
	if !reflect.DeepEqual(b.Const, h.Const) {
		d.add(Breaking, where, "constant %v became %v", b.Const, h.Const)
	}
	switch {
	case b.Default == nil && h.Default != nil:
		d.add(Compatible, where, "default %v made explicit", h.Default)
	case b.Default != nil && !reflect.DeepEqual(b.Default, h.Default):
		d.add(Breaking, where, "default %v became %v", b.Default, h.Default)
	}
	if bt, ht := typeOf(b), typeOf(h); bt != ht {
		if d.widened(mod, b, h) {
			d.add(Compatible, where, "type %s widened to %s", bt, ht)
		} else {
			d.add(Breaking, where, "type %s became %s", bt, ht)
		}
	}
	if !b.Set && h.Set {
		d.add(Compatible, where, "now an order-free list")
	} else if b.Set && !h.Set {
		d.add(Breaking, where, "no longer an order-free list (its order now diffs)")
	}
	if b.Ordering != h.Ordering {
		d.add(Breaking, where, "ordering %q became %q", b.Ordering, h.Ordering)
	}
	if b.Description != h.Description {
		d.add(Compatible, where, "description changed")
	}
	if b.Output != nil && h.Output != nil && typeOf(b.Output) != typeOf(h.Output) {
		d.add(Breaking, where, "output type %s became %s", typeOf(b.Output), typeOf(h.Output))
	}
}

// widened: an enum became its underlying primitive, or a union gained
// members.
func (d *delta) widened(mod string, b, h *Field) bool {
	if len(b.OneOf) > 0 && len(h.OneOf) > len(b.OneOf) {
		have := map[string]bool{}
		for _, o := range h.OneOf {
			have[o] = true
		}
		for _, o := range b.OneOf {
			if !have[o] {
				return false
			}
		}
		return b.Discriminator == h.Discriminator
	}
	if _, t := d.base.TypeOf(mod, b.Type); t != nil && t.Enum != "" && h.Type == t.Enum {
		return true
	}
	return false
}

// typeOf is a field's type, spelled out: list(item), a union, or the name.
func typeOf(f *Field) string {
	switch {
	case f == nil:
		return ""
	case len(f.OneOf) > 0:
		return "oneOf(" + strings.Join(f.OneOf, "|") + ")/" + f.Discriminator
	case f.Type == "list":
		return "list(" + typeOf(f.Items) + ")"
	}
	return f.Type
}

func functionTokens(p *Package) map[string]*Function {
	out := map[string]*Function{}
	for mn, m := range p.Modules {
		for fn, f := range m.Functions {
			out[p.Token(mn, fn)] = f
		}
	}
	return out
}

func (d *delta) functions() {
	base, head := functionTokens(d.base), functionTokens(d.head)
	for _, tok := range sortedKeys(base) {
		bf, hf := base[tok], head[tok]
		if hf == nil {
			d.add(Breaking, tok, "removed (functions have no aliases: programs must change)")
			continue
		}
		mod, _ := splitToken(tok)
		if bf.Returns != hf.Returns {
			d.add(Breaking, tok, "result %s became %s", bf.Returns, hf.Returns)
		}
		if bf.SiteScoped != hf.SiteScoped {
			d.add(Breaking, tok, "site scope changed")
		}
		if bf.Description != hf.Description {
			d.add(Compatible, tok, "description changed")
		}
		for _, in := range bf.Inputs.Names() {
			b, h := bf.Inputs.Get(in), hf.Inputs.Get(in)
			if h == nil {
				d.add(Breaking, tok+"."+in, "input removed")
				continue
			}
			d.field(tok+"."+in, mod, b, h, false)
		}
		for _, in := range hf.Inputs.Names() {
			if bf.Inputs.Get(in) != nil {
				continue
			}
			if h := hf.Inputs.Get(in); h.Required && h.Default == nil {
				d.add(Breaking, tok+"."+in, "new required input")
			} else {
				d.add(Additive, tok+"."+in, "new optional input")
			}
		}
	}
	for _, tok := range sortedKeys(head) {
		if base[tok] == nil {
			d.add(Additive, tok, "new function")
		}
	}
}

func typeTokens(p *Package) map[string]*Type {
	out := map[string]*Type{}
	for mn, m := range p.Modules {
		for tn, t := range m.Types {
			out[p.Token(mn, tn)] = t
		}
	}
	return out
}

func (d *delta) types() {
	base, head := typeTokens(d.base), typeTokens(d.head)
	for _, tok := range sortedKeys(base) {
		bt, ht := base[tok], head[tok]
		if ht == nil {
			d.add(Breaking, tok, "type removed (programs naming it must change)")
			continue
		}
		if (bt.Enum == "") != (ht.Enum == "") || bt.Enum != ht.Enum {
			d.add(Breaking, tok, "kind of type changed (object/enum %q -> %q)", bt.Enum, ht.Enum)
			continue
		}
		if bt.Description != ht.Description {
			d.add(Compatible, tok, "description changed")
		}
		if bt.Enum != "" {
			d.enum(tok, bt, ht)
			continue
		}
		mod, _ := splitToken(tok)
		for _, fn := range bt.Fields.Names() {
			bf, hf := bt.Fields.Get(fn), ht.Fields.Get(fn)
			if hf == nil {
				d.add(Breaking, tok+"."+fn, "removed")
				continue
			}
			d.field(tok+"."+fn, mod, bf, hf, false)
		}
		for _, fn := range ht.Fields.Names() {
			if bt.Fields.Get(fn) != nil {
				continue
			}
			if hf := ht.Fields.Get(fn); hf.Required && hf.Default == nil && hf.Const == nil {
				d.add(Breaking, tok+"."+fn, "new required field (an input of this type must now set it)")
			} else {
				d.add(Additive, tok+"."+fn, "new optional field")
			}
		}
	}
	for _, tok := range sortedKeys(head) {
		if base[tok] == nil {
			d.add(Additive, tok, "new type")
		}
	}
}

func (d *delta) enum(tok string, b, h *Type) {
	hv, bv := map[string]EnumValue{}, map[string]bool{}
	for _, v := range h.Values {
		hv[fmt.Sprint(v.Value)] = v
	}
	for _, v := range b.Values {
		s := fmt.Sprint(v.Value)
		bv[s] = true
		nv, ok := hv[s]
		switch {
		case !ok:
			d.add(Breaking, tok, "value %s removed", s)
		case nv.Name != v.Name:
			d.add(Breaking, tok, "value %s renamed %q -> %q in the SDKs", s, v.Name, nv.Name)
		case nv.Description != v.Description:
			d.add(Compatible, tok, "value %s description changed", s)
		}
	}
	for _, v := range h.Values {
		if s := fmt.Sprint(v.Value); !bv[s] {
			d.add(Additive, tok, "new value %s", s)
		}
	}
}

// bindings: a binding-only change never moves the public API (I3); it is
// compatible (a patch).
func (d *delta) bindings() {
	for _, mn := range sortedKeys(d.head.Bindings) {
		if !reflect.DeepEqual(d.base.Bindings[mn], d.head.Bindings[mn]) {
			d.add(Compatible, "bindings/"+mn+".yaml", "wire facts changed (no public change)")
		}
	}
	for _, mn := range sortedKeys(d.base.Bindings) {
		if d.head.Bindings[mn] == nil {
			d.add(Compatible, "bindings/"+mn+".yaml", "removed")
		}
	}
}

// Unacknowledged lists the breaking changes the acknowledgement does not
// cover: one whose subject's token no `### Breaking` bullet names, and
// every unacknowledgeable one. ack is the text of the bullets.
func Unacknowledged(changes []Change, ack []string) []Change {
	var out []Change
	for _, c := range changes {
		if c.Class != Breaking {
			continue
		}
		if c.Unacknowledgeable || !named(c.Subject, ack) {
			out = append(out, c)
		}
	}
	return out
}

// named: some bullet names the subject's token, as unifi:<module>:<Name>,
// <module>:<Name>, or the bare subject (config:<key>, a binding file).
func named(subject string, ack []string) bool {
	tok := subject
	if i := strings.Index(subject, "."); i >= 0 && strings.Count(subject[:i], ":") == 2 {
		tok = subject[:i]
	}
	short := tok
	if mod, name := splitToken(tok); mod != "" {
		short = mod + ":" + name
	}
	re := regexp.MustCompile(`(^|[^A-Za-z0-9])(` + regexp.QuoteMeta(tok) + `|` + regexp.QuoteMeta(short) + `)($|[^A-Za-z0-9])`)
	for _, b := range ack {
		if re.MatchString(b) {
			return true
		}
	}
	return false
}

// BreakingBullets is the text of each bullet of CHANGELOG.md's
// `## [Unreleased]` / `### Breaking` section, continuation lines included
// (an HTML comment is not a bullet).
func BreakingBullets(changelog []byte) []string {
	var out []string
	inUnreleased, inBreaking, inComment := false, false, false
	cur := -1
	for _, raw := range strings.Split(string(changelog), "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case inComment:
			inComment = !strings.Contains(line, "-->")
			continue
		case strings.HasPrefix(line, "<!--"):
			inComment = !strings.Contains(line, "-->")
			continue
		case strings.HasPrefix(line, "## "):
			inUnreleased, inBreaking, cur = strings.Contains(strings.ToLower(line), "unreleased"), false, -1
			continue
		case strings.HasPrefix(line, "### "):
			inBreaking, cur = inUnreleased && strings.EqualFold(line, "### Breaking"), -1
			continue
		}
		if !inBreaking {
			continue
		}
		if b, ok := bullet(line); ok {
			out = append(out, b)
			cur = len(out) - 1
		} else if line != "" && cur >= 0 {
			out[cur] += " " + line
		} else if line == "" {
			cur = -1
		}
	}
	return out
}

func bullet(line string) (string, bool) {
	for _, m := range []string{"- ", "* ", "+ "} {
		if rest, ok := strings.CutPrefix(line, m); ok && strings.TrimSpace(rest) != "" {
			return rest, true
		}
	}
	return "", false
}
