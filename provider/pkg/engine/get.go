package engine

// A kind's getter (docs/design/public-surface.md §2.4, §6.3): get<Name>(id,
// siteId?), served by the same engine, bindings and version guard as the
// kind's resource. It is a pure read: it never adopts, writes or creates.
// The id is what import takes (§3.4): the canonical id, a legacy prefixed id,
// or the natural key; for a singleton keyed by its site, the site's name or
// id. The result is the resource's outputs and the canonical id.

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
)

// PropID is a getter result's id (the canonical id of the object it read).
const PropID = "id"

// Get reads one object of the kind for its getter. args are the getter's
// arguments (the siteId it scopes the read to; the id is passed apart).
//
// The result holds every returned modelled field the resource has as an
// output (hidden fields never; a notReturned field is absent, since the
// controller does not return it), each secret field as a secret value (the
// resource's outputs are marked so, and the schema marks the result's), and
// the id. An id that names no object is an error that Is ErrNotFound.
func (e *Engine) Get(ctx context.Context, k *Kind, id string, args resource.PropertyMap) (resource.PropertyMap, error) {
	if strings.TrimSpace(id) == "" {
		return nil, errors.New("id is required")
	}
	ctx = e.scoped(ctx, args)
	if k.IsSingleton() {
		return e.getSingleton(ctx, k, id, args)
	}
	raw, legacy := stripLegacy(id)
	var live map[string]any
	var err error
	if legacy {
		live, err = e.fetch(ctx, k, raw)
	} else {
		// The one import convention: the id, else the natural key.
		live, err = e.importLookup(ctx, k, raw)
	}
	if errors.Is(err, ErrNotFound) {
		return nil, getMissing(k, id)
	}
	if err != nil {
		return nil, err
	}
	if !inVariant(k, live) {
		// Another variant's object is another kind's (served by another token).
		return nil, getMissing(k, id)
	}
	return getResult(k, live, e.StoredID(k, idOf(k, live))), nil
}

// getSingleton reads a singleton. For one keyed by its site, the id names the
// site (its name or id); the legacy forms an import takes (a prefixed id, the
// document's own id, the singleton key) name the document of the site the
// call is scoped to (siteId, else the provider's). A siteId that names
// another site than the id is an error: the site is the object's identity.
func (e *Engine) getSingleton(ctx context.Context, k *Kind, id string, args resource.PropertyMap) (resource.PropertyMap, error) {
	raw, _ := stripLegacy(id)
	scoped, scopedErr := e.siteUUID(ctx, k, e.siteOf(args))
	named := false
	var site string
	if k.KeyedBySite {
		if u, err := e.siteUUID(ctx, k, raw); err == nil {
			site, named = u, true
		}
	}
	switch {
	case named && scopedErr == nil && strings.EqualFold(site, scoped):
		// The site the call is scoped to.
	case named:
		if in := siteInput(args); in != "" {
			return nil, fmt.Errorf("id %q and siteId %q name different sites: a %s is read by its site, so give the site once, as id",
				id, in, k.Token)
		}
		// The bindings address the site the id names (as given: the one
		// resolver turns a name or an id into what each API takes).
		ctx = WithSite(ctx, raw)
	case scopedErr != nil:
		return nil, scopedErr
	default:
		site = scoped
	}
	if k.IsOrdering() {
		if !named {
			return nil, getMissing(k, id)
		}
		order, err := e.liveOrder(ctx, k, site)
		if errors.Is(err, ErrNotFound) {
			return nil, getMissing(k, id)
		}
		if err != nil {
			return nil, err
		}
		// What an import adopts: the whole live order, unlisted LAST.
		out := siteOutputs(k, nil, order, order)
		out[PropID] = resource.NewStringProperty(e.StoredID(k, site))
		return out, nil
	}
	live, err := e.single(ctx, k)
	if err != nil {
		return nil, err
	}
	docID := idOf(k, live)
	if !named && raw != docID && !(k.SingletonKey != "" && raw == k.SingletonKey) {
		return nil, getMissing(k, id)
	}
	stored := e.StoredID(k, docID)
	if k.KeyedBySite {
		stored = site
	}
	return getResult(k, live, stored), nil
}

// getResult is a getter's result: the live object's modelled fields, as the
// resource's outputs name them, and the id.
func getResult(k *Kind, live map[string]any, id string) resource.PropertyMap {
	out := FromWire(k, live, nil)
	out[PropID] = resource.NewStringProperty(id)
	return out
}

// getMissing is a getter's not found: it names the id and what it may be.
func getMissing(k *Kind, id string) error {
	what := "id"
	switch {
	case k.KeyedBySite:
		what = "site name or id"
	case len(k.NaturalKey) == 1:
		what = "id or " + propPath(k, strings.Split(k.NaturalKey[0], "."))
	case len(k.NaturalKey) > 1:
		what = "id or natural key"
	}
	return missingf("%q not found: no object has that %s", id, what)
}
