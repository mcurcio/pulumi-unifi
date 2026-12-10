package contract

import "fmt"

// resolveFieldsOf copies each fieldsOf type's fields from its source, an
// object type of the same module that is no fieldsOf type itself (one
// step, so a reader of a module sees every shape it names in one place).
// A fieldsOf type declares no fields or enum of its own: it says only that
// it has its source's shape, under its own name.
func (p *Package) resolveFieldsOf() []string {
	var errs []string
	bad := func(f string, a ...any) { errs = append(errs, fmt.Sprintf(f, a...)) }
	for _, mn := range sortedKeys(p.Modules) {
		m := p.Modules[mn]
		for _, tn := range sortedKeys(m.Types) {
			t := m.Types[tn]
			if t.FieldsOf == "" {
				continue
			}
			src := m.Types[t.FieldsOf]
			switch {
			case t.Enum != "" || t.Fields.Len() > 0:
				bad("%s.%s: a fieldsOf type declares no fields or enum of its own", mn, tn)
			case t.FieldsOf == tn:
				bad("%s.%s: fieldsOf names the type itself", mn, tn)
			case src == nil:
				bad("%s.%s: fieldsOf %q is not a type of the module", mn, tn, t.FieldsOf)
			case src.FieldsOf != "":
				bad("%s.%s: fieldsOf %q is itself a fieldsOf type: name its source, %s", mn, tn, t.FieldsOf, src.FieldsOf)
			case src.Enum != "" || src.Fields.Len() == 0:
				bad("%s.%s: fieldsOf %q is not an object type", mn, tn, t.FieldsOf)
			default:
				for _, fn := range src.Fields.Names() {
					_ = t.Fields.Add(fn, src.Fields.Get(fn).clone())
				}
			}
		}
	}
	return errs
}

// clone is a deep copy of a field, so a type that shares a shape shares no
// field a later edit (or a test's mutation) of one would move in the other.
func (f *Field) clone() *Field {
	if f == nil {
		return nil
	}
	c := *f
	c.OneOf = append([]string(nil), f.OneOf...)
	c.Items, c.Output = f.Items.clone(), f.Output.clone()
	if f.OutputRequired != nil {
		v := *f.OutputRequired
		c.OutputRequired = &v
	}
	return &c
}
