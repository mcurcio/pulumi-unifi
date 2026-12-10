package dispatch

import (
	"context"
	"errors"

	"github.com/pulumi/pulumi/sdk/v3/go/common/util/logging"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/controller"
)

// The one site concept for every kind (docs/design/public-surface.md §4, I6):
// every resource and every site-scoped function takes the same optional
// siteId (a site name or id), defaulting to the provider's, and every value
// goes through the one site resolver. A resource's siteId is canonicalized to
// the site's id in Check (so state holds the id, and an id and the name of
// the same site never diff); a function's before it is invoked.

const siteKey = "siteId"

// canonicalSite returns s with its siteId resolved to the site's id. A site
// the console does not have is the returned error; a console that cannot be
// asked (preview offline) leaves the value as given.
func (d *Dispatcher) canonicalSite(ctx context.Context, s *structpb.Struct) (*structpb.Struct, error) {
	v := s.GetFields()[siteKey]
	name := v.GetStringValue()
	if name == "" || controller.IsUUID(name) {
		return s, nil
	}
	id, err := d.v2.Sites.UUID(ctx, name)
	if err != nil {
		var nf *controller.SiteNotFoundError
		if errors.As(err, &nf) {
			return s, nf
		}
		logging.V(3).Infof("unifi-native: siteId %q not resolved: %v", name, err)
		return s, nil
	}
	out := &structpb.Struct{Fields: make(map[string]*structpb.Value, len(s.GetFields()))}
	for k, f := range s.GetFields() {
		out.Fields[k] = f
	}
	out.Fields[siteKey] = structpb.NewStringValue(id)
	return out, nil
}

// effectiveSites makes the inputs of a diff name their effective sites: a
// resource without a siteId is on the site its state recorded (the engine
// writes the effective site into the outputs), so a siteId that the new
// inputs set to that site, and the old inputs left out, is no move. A state
// that recorded no site (written before the outputs carried it) is taken
// to be on the provider's site. A siteId the new inputs leave out is the
// provider's site now, so dropping one set to the provider's site is no
// move either. The side without it is given the other side's value; every
// other pair is returned as given (a real change of site stays a
// replacement). The provider's site is the one Configure resolved, through
// the one resolver.
func (d *Dispatcher) effectiveSites(ctx context.Context, olds, news, oldOuts *structpb.Struct) (*structpb.Struct, *structpb.Struct) {
	if olds == nil || news == nil {
		return olds, news // no old inputs to compare (a state that predates them)
	}
	o, n := siteValue(olds), siteValue(news)
	switch {
	case o == "" && n != "":
		if recorded := siteValue(oldOuts); recorded != "" {
			if d.sameSite(ctx, recorded, n) {
				return withSiteValue(olds, n), news
			}
			return withSiteValue(olds, recorded), news
		}
		if d.isProviderSite(ctx, n) {
			return withSiteValue(olds, n), news
		}
	case n == "" && o != "" && d.isProviderSite(ctx, o):
		return olds, withSiteValue(news, o)
	}
	return olds, news
}

// sameSite reports whether a and b (each a site name or id) are one site.
func (d *Dispatcher) sameSite(ctx context.Context, a, b string) bool {
	if a == b {
		return true
	}
	ia, err := d.v2.Sites.UUID(ctx, a)
	if err != nil {
		return false
	}
	ib, err := d.v2.Sites.UUID(ctx, b)
	return err == nil && ia == ib
}

// isProviderSite reports whether site (a name or an id) is the provider's
// site: the configured value as given, or the id the resolver gives it.
func (d *Dispatcher) isProviderSite(ctx context.Context, site string) bool {
	if site == d.site {
		return true
	}
	if controller.IsUUID(d.site) {
		return false
	}
	id, err := d.v2.Sites.UUID(ctx, d.site)
	return err == nil && id == site
}

// siteValue is a struct's siteId string, or "" when it sets none.
func siteValue(s *structpb.Struct) string {
	return s.GetFields()[siteKey].GetStringValue()
}

// withSiteValue is a copy of s with its siteId set to site.
func withSiteValue(s *structpb.Struct, site string) *structpb.Struct {
	out := &structpb.Struct{Fields: make(map[string]*structpb.Value, len(s.GetFields())+1)}
	for k, f := range s.GetFields() {
		out.Fields[k] = f
	}
	out.Fields[siteKey] = structpb.NewStringValue(site)
	return out
}
