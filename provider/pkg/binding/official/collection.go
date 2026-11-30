package official

// The collections of the official API (contract-first.md §8 step 4): the
// framework-served resources that moved to the engine. A collection lives on
// the kind's collection path ({siteId} is the site's id); an object on the
// kind's item path, whose last parameter is the object's id. The list is read
// page by page (offset/limit, 200 a page, until totalCount), as the
// framework's import did; a 404 is gone.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/controller"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/engine"
)

// site is the site a call is scoped to (the resource's siteId, else the
// provider's), as the official API addresses it: its id.
func (b *Binding) site(ctx context.Context) (string, error) {
	return b.SiteID(ctx, engine.SiteFrom(ctx, "default"))
}

// collectionURL is the kind's collection with the call's site.
func (b *Binding) collectionURL(ctx context.Context, k *engine.Kind) (string, error) {
	site, err := b.site(ctx)
	if err != nil {
		return "", err
	}
	root, err := b.C.IntegrationRoot()
	if err != nil {
		return "", err
	}
	return root + strings.ReplaceAll(k.Collection, "{siteId}", url.PathEscape(site)), nil
}

// itemURL is the kind's item path with the call's site and the object's id.
func (b *Binding) itemURL(ctx context.Context, k *engine.Kind, id string) (string, error) {
	site, err := b.site(ctx)
	if err != nil {
		return "", err
	}
	root, err := b.C.IntegrationRoot()
	if err != nil {
		return "", err
	}
	p := strings.ReplaceAll(k.ItemPath, "{siteId}", url.PathEscape(site))
	return root + strings.ReplaceAll(p, k.IDParam(), url.PathEscape(id)), nil
}

// list reads a collection whole: offset/limit pages of 200 until the
// reported totalCount (or an empty page).
func (b *Binding) list(ctx context.Context, k *engine.Kind) ([]map[string]any, error) {
	u, err := b.collectionURL(ctx, k)
	if err != nil {
		return nil, err
	}
	fetch := func(offset, limit int) (map[string]any, error) {
		var page map[string]any
		q := url.Values{"offset": {strconv.Itoa(offset)}, "limit": {strconv.Itoa(limit)}}.Encode()
		err := b.C.Do(ctx, http.MethodGet, u+"?"+q, nil, &page)
		return page, err
	}
	first, err := fetch(0, PageLimit)
	if err != nil {
		return nil, err
	}
	all, err := Aggregate(ctx, first, fetch)
	if err != nil {
		return nil, err
	}
	rows, _ := all["data"].([]any)
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		if m, ok := r.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out, nil
}

// get reads one object; found is false on 404.
func (b *Binding) get(ctx context.Context, k *engine.Kind, id string) (map[string]any, bool, error) {
	u, err := b.itemURL(ctx, k, id)
	if err != nil {
		return nil, false, err
	}
	var obj map[string]any
	if err := b.C.Do(ctx, http.MethodGet, u, nil, &obj); err != nil {
		if isStatus(err, http.StatusNotFound) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return obj, true, nil
}

// create posts the new object and returns the console's answer.
func (b *Binding) create(ctx context.Context, k *engine.Kind, body any) (any, error) {
	u, err := b.collectionURL(ctx, k)
	if err != nil {
		return nil, err
	}
	var out any
	if err := b.C.Do(ctx, http.MethodPost, u, body, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// replace puts the object (the console replaces it whole).
func (b *Binding) replace(ctx context.Context, k *engine.Kind, id string, body map[string]any) (any, error) {
	u, err := b.itemURL(ctx, k, id)
	if err != nil {
		return nil, err
	}
	var out any
	if err := b.C.Do(ctx, http.MethodPut, u, body, &out); err != nil {
		return nil, outcome(err)
	}
	return out, nil
}

// remove deletes the object, with the kind's delete query; found is false
// on 404 (already gone).
func (b *Binding) remove(ctx context.Context, k *engine.Kind, id string) (bool, error) {
	u, err := b.itemURL(ctx, k, id)
	if err != nil {
		return false, err
	}
	if len(k.DeleteQuery) > 0 {
		q := url.Values{}
		for name, v := range k.DeleteQuery {
			q.Set(name, v)
		}
		u += "?" + q.Encode()
	}
	if err := b.C.Do(ctx, http.MethodDelete, u, nil, nil); err != nil {
		if isStatus(err, http.StatusNotFound) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func isStatus(err error, status int) bool {
	var ce *controller.Error
	return errors.As(err, &ce) && ce.Status == status
}
