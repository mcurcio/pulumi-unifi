package provider

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
)

// naturalKey is the input an import id may name instead of the id
// (docs/design/public-surface.md §3.4: a required name input by default),
// the same rule the engine applies to its kinds.
const naturalKey = "name"

// importID resolves the id an import names for a framework resource: the
// object's id as it is, or, for a token with a required name, the name of
// exactly one object of the token's variant. A token without a name is
// imported by id only (the framework's read then answers a wrong one as not
// found).
func (p *unifiProvider) importID(ctx context.Context, token, x string) (string, error) {
	r, ok := p.handler.GetSchemaSpec().Resources[token]
	crud := p.metadata.ResourceCRUDMap[token]
	if !ok || crud == nil || crud.C == nil || !contains(r.RequiredInputs, naturalKey) {
		return x, nil
	}
	rows, err := p.listAll(ctx, *crud.C, resource.PropertyMap{})
	if err != nil {
		return "", fmt.Errorf("import of %s %q: listing to resolve the name: %w", token, x, err)
	}
	// The variant: a discriminated token's pinned discriminator value.
	disc, val := "", ""
	if body := p.createBody(token); body != nil && body.Discriminator != nil {
		disc = body.Discriminator.PropertyName
		if prop, ok := r.InputProperties[p.names().sdk(disc)]; ok {
			val, _ = prop.Const.(string)
		}
	}
	var hits, names []string
	for _, row := range rows {
		o, ok := row.(map[string]any)
		if !ok || (disc != "" && val != "" && fmt.Sprint(o[disc]) != val) {
			continue
		}
		id := fmt.Sprint(o["id"])
		if id == x {
			return x, nil
		}
		n := fmt.Sprint(o[naturalKey])
		names = append(names, n)
		if n == x {
			hits = append(hits, id)
		}
	}
	short := token[strings.LastIndex(token, ":")+1:]
	switch len(hits) {
	case 1:
		return hits[0], nil
	case 0:
		sort.Strings(names)
		cands := "none"
		if len(names) > 0 {
			cands = strings.Join(names, ", ")
		}
		return "", fmt.Errorf("import id %q is not the id or name of a %s (names: %s)", x, short, cands)
	default:
		sort.Strings(hits)
		return "", fmt.Errorf("import id %q names %d %s objects: %s; import one by its id", x, len(hits), short, strings.Join(hits, ", "))
	}
}

func contains(xs []string, x string) bool {
	for _, s := range xs {
		if s == x {
			return true
		}
	}
	return false
}
