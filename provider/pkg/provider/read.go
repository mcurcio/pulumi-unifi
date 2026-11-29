package provider

import (
	"context"
	"net/http"
	"sync/atomic"

	"github.com/getkin/kin-openapi/openapi3"
	pbempty "github.com/golang/protobuf/ptypes/empty"
	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/common/resource/plugin"
	pulumirpc "github.com/pulumi/pulumi/sdk/v3/proto/go"
	"google.golang.org/protobuf/proto"

	fwRest "github.com/cloudy-sky-software/pulumi-provider-framework/rest"
)

// framework is the framework's server with the lifecycle corrections every
// official (framework-served) resource needs; everything else is the
// framework's, unchanged. Measured on the live controller by the regression
// suite (test/regression):
//
//   - Read keeps, of the object read back, the inputs the request body accepts
//     for its variant (readInputs). The framework filters against the
//     discriminated body's base only, so a refresh never updated a
//     variant-only input (drift in DnsARecord.ipv4Address never showed), and
//     an import kept the response-only metadata object (a replace, so the
//     import failed).
//   - an import takes the object's name as well as its id, for a token with
//     a required name (docs/design/public-surface.md §3.4; importID).
//   - Read of an object that is gone (the item GET answers 404) reports it
//     gone (an empty response: Pulumi drops it from the state), not an error.
//   - Delete of an object that is gone succeeds: the object is what Delete
//     wants it to be.
//
// The update merge (unmanaged fields kept) is OnPreUpdate (update.go).
type framework struct {
	*fwRest.Provider
	p *unifiProvider
}

func (f *framework) Read(ctx context.Context, req *pulumirpc.ReadRequest) (*pulumirpc.ReadResponse, error) {
	if l := f.p.legacy; len(l) > 0 {
		req = proto.Clone(req).(*pulumirpc.ReadRequest)
		req.Properties, req.Inputs = renameLegacy(req.GetProperties(), l), renameLegacy(req.GetInputs(), l)
	}
	if len(req.GetInputs().GetFields()) == 0 && len(req.GetProperties().GetFields()) == 0 {
		// An import: the id may be the object's name (importID).
		id, err := f.p.importID(ctx, fwRest.GetResourceTypeToken(req.GetUrn()), req.GetId())
		if err != nil {
			return nil, publicError(err)
		}
		req = proto.Clone(req).(*pulumirpc.ReadRequest)
		req.Id = id
	}
	ctx, gone := watchNotFound(ctx)
	resp, err := f.Provider.Read(ctx, req)
	if err != nil {
		if gone.seen() {
			return &pulumirpc.ReadResponse{}, nil
		}
		return nil, publicError(err)
	}
	return f.p.readInputs(req, resp)
}

func (f *framework) Delete(ctx context.Context, req *pulumirpc.DeleteRequest) (*pbempty.Empty, error) {
	if l := f.p.legacy; len(l) > 0 {
		req = proto.Clone(req).(*pulumirpc.DeleteRequest)
		req.Properties, req.OldInputs = renameLegacy(req.GetProperties(), l), renameLegacy(req.GetOldInputs(), l)
	}
	ctx, gone := watchNotFound(ctx)
	resp, err := f.Provider.Delete(ctx, req)
	if err != nil && gone.seen() {
		return &pbempty.Empty{}, nil
	}
	return resp, publicError(err)
}

// readInputs recomputes the inputs of a framework read from the object read
// back (the response's properties, SDK names), against the create body for
// the object's variant:
//
//   - a refresh (old inputs present) takes every old input the body accepts
//     from the object, so drift in any managed field shows; an old input the
//     object does not return (a secret, say) keeps its old value, and a field
//     the program never set is never adopted (it would diff as a delete);
//   - an import (no old inputs) takes the required inputs and the
//     discriminator from the object, so a program that declares just those
//     imports cleanly (an optional field it declares at its live value is no
//     change: OnDiff).
//
// Every value is projected onto the body schema (project), so response-only
// fields (metadata, id, nested ones) never become inputs.
func (p *unifiProvider) readInputs(req *pulumirpc.ReadRequest, resp *pulumirpc.ReadResponse) (*pulumirpc.ReadResponse, error) {
	token := fwRest.GetResourceTypeToken(req.GetUrn())
	body := p.createBody(token)
	if body == nil || resp.GetProperties() == nil {
		return resp, nil
	}
	opts := plugin.MarshalOptions{KeepUnknowns: true, KeepSecrets: true, SkipNulls: true}
	obj, err := plugin.UnmarshalProperties(resp.GetProperties(), opts)
	if err != nil {
		return nil, err
	}
	old, err := plugin.UnmarshalProperties(req.GetInputs(), opts)
	if err != nil {
		return nil, err
	}
	n := p.names()
	fields := n.fields(p.doc, body, obj)
	inputs := resource.PropertyMap{}
	if len(old) > 0 {
		for k, ov := range old {
			fs, accepted := fields[k]
			v, returned := obj[k]
			if !accepted || !returned {
				inputs[k] = ov
				continue
			}
			v = n.project(p.doc, fs, v)
			if ov.IsSecret() && !v.IsSecret() {
				v = resource.MakeSecret(v)
			}
			inputs[k] = v
		}
	} else {
		keep := map[resource.PropertyKey]bool{}
		if d := body.Discriminator; d != nil {
			keep[resource.PropertyKey(n.sdk(d.PropertyName))] = true
		}
		if r, ok := p.handler.GetSchemaSpec().Resources[token]; ok {
			for _, k := range r.RequiredInputs {
				keep[resource.PropertyKey(k)] = true
			}
		}
		for k, v := range obj {
			if fs, ok := fields[k]; ok && keep[k] {
				inputs[k] = n.project(p.doc, fs, v)
			}
		}
	}
	rec, err := plugin.MarshalProperties(inputs, opts)
	if err != nil {
		return nil, err
	}
	resp.Inputs = rec
	return resp, nil
}

// createBody is the create request body schema of a framework resource (the
// POST, or the PUT of a create-by-PUT kind), or nil.
func (p *unifiProvider) createBody(token string) *openapi3.Schema {
	crud, ok := p.metadata.ResourceCRUDMap[token]
	if !ok || crud.C == nil || p.doc == nil {
		return nil
	}
	item := p.doc.Paths.Find(*crud.C)
	if item == nil {
		return nil
	}
	op := item.Post
	if op == nil {
		op = item.Put
	}
	return requestBody(op)
}

// requestBody is an operation's JSON request body schema, or nil.
func requestBody(op *openapi3.Operation) *openapi3.Schema {
	if op == nil || op.RequestBody == nil || op.RequestBody.Value == nil {
		return nil
	}
	mt := op.RequestBody.Value.Content.Get("application/json")
	if mt == nil || mt.Schema == nil {
		return nil
	}
	return mt.Schema.Value
}

// notFound records whether a request made under its context was answered
// 404 (the framework returns the status only inside an error message).
type notFound struct{ hit atomic.Bool }

func (n *notFound) seen() bool { return n.hit.Load() }

type notFoundKey struct{}

// watchNotFound returns ctx carrying a fresh notFound for observeNotFound.
func watchNotFound(ctx context.Context) (context.Context, *notFound) {
	n := &notFound{}
	return context.WithValue(ctx, notFoundKey{}, n), n
}

// observeNotFound is the framework client's outermost transport: it marks a
// 404 on the request's notFound, if the request carries one, and changes
// nothing on the wire.
type observeNotFound struct{ next http.RoundTripper }

func (o observeNotFound) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := o.next.RoundTrip(r)
	if err == nil && resp.StatusCode == http.StatusNotFound {
		if n, ok := r.Context().Value(notFoundKey{}).(*notFound); ok {
			n.hit.Store(true)
		}
	}
	return resp, err
}

// Unwrap is the transport under the observer.
func (o observeNotFound) Unwrap() http.RoundTripper { return o.next }
