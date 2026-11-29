package official

// The reads of the engine-served functions (engine.Reader): one object by its
// path, or a collection whole. The official API pages a collection: its
// answer is an envelope ({offset, limit, count, totalCount, data}) whose
// limit the console caps at 200, so a collection is read page by page,
// offset/limit, until totalCount rows are in (or a page comes back empty),
// and answered as its first envelope holding every row.
//
// The first page asks for the console's default window (offset 0, limit 25:
// the default of every paged read the pinned spec declares), as the
// framework did, so the wire is unchanged by the move to the engine
// (contract-first.md §8 step 3); the follow-up pages ask for 200.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/controller"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/engine"
)

// PageLimit is the page size of the follow-up reads: the console's cap.
const PageLimit = 200

// FirstPageLimit is the window of a collection's first read: the console's
// default.
const FirstPageLimit = 25

// maxPagesFallback bounds the follow-up reads when the console reports no
// usable totalCount, so one that ignores offset cannot loop forever.
const maxPagesFallback = 10000

var reParam = regexp.MustCompile(`\{[^}]+\}`)

// pathURL is the absolute URL of a function's path: {siteId} is the site's
// id, any other parameter the id.
func (b *Binding) pathURL(path, siteID, id string) (string, error) {
	root, err := b.C.IntegrationRoot()
	if err != nil {
		return "", err
	}
	p := strings.ReplaceAll(path, "{siteId}", url.PathEscape(siteID))
	p = reParam.ReplaceAllLiteralString(p, url.PathEscape(id))
	return root + p, nil
}

// Read implements engine.Reader. A 404 is no such object. A 400 on a read
// by id may be the console refusing the id's form (a name where an id goes):
// it is an error that Is engine.ErrRefusedID, with the console's message.
func (b *Binding) Read(ctx context.Context, fn *engine.Function, path, siteID, id string) (map[string]any, bool, error) {
	u, err := b.pathURL(path, siteID, id)
	if err != nil {
		return nil, false, err
	}
	var body map[string]any
	if err := b.C.Do(ctx, http.MethodGet, u, nil, &body); err != nil {
		var ce *controller.Error
		switch {
		case errors.As(err, &ce) && ce.Status == http.StatusNotFound:
			return nil, false, nil
		case errors.As(err, &ce) && ce.Status == http.StatusBadRequest && id != "":
			return nil, false, refusedID{err}
		}
		return nil, false, err
	}
	return body, true, nil
}

// ReadAll implements engine.Reader: the first page (the default window), then
// offset/limit pages until the collection is in.
// An answer that is not a page envelope is returned as it is.
func (b *Binding) ReadAll(ctx context.Context, fn *engine.Function, path, siteID string) (map[string]any, error) {
	u, err := b.pathURL(path, siteID, "")
	if err != nil {
		return nil, err
	}
	window := func(offset, limit int) string {
		return u + "?" + url.Values{"offset": {strconv.Itoa(offset)}, "limit": {strconv.Itoa(limit)}}.Encode()
	}
	var first map[string]any
	if err := b.C.Do(ctx, http.MethodGet, window(0, FirstPageLimit), nil, &first); err != nil {
		return nil, err
	}
	_, hasData := first["data"]
	_, hasTotal := first["totalCount"]
	if !hasData || !hasTotal {
		return first, nil
	}
	return Aggregate(ctx, first, func(offset, limit int) (map[string]any, error) {
		var page map[string]any
		err := b.C.Do(ctx, http.MethodGet, window(offset, limit), nil, &page)
		return page, err
	})
}

// Aggregate assembles a whole collection from its first page by following
// offset/limit until the reported totalCount is reached or a page returns no
// rows; fetch(offset, limit) reads one window. The answer is the first page
// with data holding every row and count, offset and limit reconciled to the
// whole set. The loop yields to ctx and is bounded: by the pages totalCount
// needs (plus slack for a partial tail) when the console reports it, else by
// maxPagesFallback.
func Aggregate(ctx context.Context, first map[string]any, fetch func(offset, limit int) (map[string]any, error)) (map[string]any, error) {
	all, _ := first["data"].([]any)
	total, hasTotal := toInt(first["totalCount"])
	maxPages := maxPagesFallback
	if hasTotal {
		maxPages = total/PageLimit + 2
	}
	for page := 0; page < maxPages; page++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if hasTotal && len(all) >= total {
			break
		}
		decoded, err := fetch(len(all), PageLimit)
		if err != nil {
			return nil, err
		}
		rows, _ := decoded["data"].([]any)
		if len(rows) == 0 {
			break
		}
		all = append(all, rows...)
	}
	first["data"] = all
	first["count"] = len(all)
	first["offset"] = 0
	first["limit"] = len(all)
	if !hasTotal {
		first["totalCount"] = len(all)
	}
	return first, nil
}

func toInt(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		return int(n), true
	case int:
		return n, true
	}
	return 0, false
}

// refusedID is a 400 on a read by id: it Is engine.ErrRefusedID and reads
// as the console's answer.
type refusedID struct{ err error }

func (e refusedID) Error() string        { return e.err.Error() }
func (e refusedID) Unwrap() error        { return e.err }
func (e refusedID) Is(target error) bool { return target == engine.ErrRefusedID }
