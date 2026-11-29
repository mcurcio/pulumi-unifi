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
		logging.V(3).Infof("unifi: siteId %q not resolved: %v", name, err)
		return s, nil
	}
	out := &structpb.Struct{Fields: make(map[string]*structpb.Value, len(s.GetFields()))}
	for k, f := range s.GetFields() {
		out.Fields[k] = f
	}
	out.Fields[siteKey] = structpb.NewStringValue(id)
	return out, nil
}
