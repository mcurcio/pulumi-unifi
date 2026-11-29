package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/common/resource/plugin"
	pulumirpc "github.com/pulumi/pulumi/sdk/v3/proto/go"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/controller"

	fwRest "github.com/cloudy-sky-software/pulumi-provider-framework/rest"
)

// OnPreUpdate keeps the fields the program does not manage (rule 2,
// docs/design/private-binding.md §S2.3, the engine's Update for its kinds).
//
// The framework's update is a PUT of the new inputs, and an official PUT
// replaces the object: a field the body leaves out goes back to its default
// (measured: an AclRuleIpv4 PUT without description clears it). So an update
// of one managed field also wiped every field set elsewhere (in the UniFi
// UI, say). This hook reads the object fresh and adds to the PUT body every
// input the update body accepts for the object's variant that the program
// does not manage: neither in the new inputs nor in the old ones. A field the
// program dropped (in the old inputs, not in the new) stays out, so it goes
// back to its default, as dropping it means.
func (p *unifiProvider) OnPreUpdate(ctx context.Context, req *pulumirpc.UpdateRequest, httpReq *http.Request) error {
	if httpReq.Method != http.MethodPut || httpReq.Body == nil {
		return nil
	}
	token := fwRest.GetResourceTypeToken(req.GetUrn())
	crud, ok := p.metadata.ResourceCRUDMap[token]
	if !ok || crud.P == nil || p.doc == nil {
		return nil
	}
	item := p.doc.Paths.Find(*crud.P)
	if item == nil {
		return nil
	}
	schema := requestBody(item.Put)
	if schema == nil {
		return nil
	}
	raw, err := io.ReadAll(httpReq.Body)
	_ = httpReq.Body.Close()
	if err != nil {
		return err
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		return fmt.Errorf("update of %s: the request body is not an object: %w", token, err)
	}
	live, err := p.getLive(ctx, httpReq)
	if err != nil {
		return fmt.Errorf("update of %s: reading the object to keep its unmanaged fields: %w", token, err)
	}
	old, err := plugin.UnmarshalProperties(req.GetOldInputs(), plugin.MarshalOptions{KeepUnknowns: true, SkipNulls: true})
	if err != nil {
		return err
	}
	managed := map[string]bool{}
	for k := range old {
		managed[p.names().api(string(k))] = true
	}
	// Only a field the program could manage: an input of the token (an
	// output-only field the body still lists, like an ACL rule's index, is
	// never sent).
	inputs := p.handler.GetSchemaSpec().Resources[token].InputProperties
	livePM := resource.NewPropertyMapFromMap(live)
	for api, fs := range bodyFields(p.doc, schema, wire.sdkDisc(resource.NewPropertyMapFromMap(body))) {
		v, ok := live[api]
		_, input := inputs[p.names().sdk(api)]
		if _, set := body[api]; set || managed[api] || !input || !ok || v == nil {
			continue
		}
		// Projected onto the body schema, like every read-back value: a
		// response-only subfield is never sent.
		body[api] = wire.project(p.doc, fs, livePM[resource.PropertyKey(api)]).Mappable()
	}
	merged, err := json.Marshal(body)
	if err != nil {
		return err
	}
	httpReq.Body = io.NopCloser(bytes.NewReader(merged))
	httpReq.ContentLength = int64(len(merged))
	httpReq.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(merged)), nil }
	return nil
}

// getLive reads the object an update request names: a GET of the same item
// path with the same headers (the official item GET and PUT share a path).
func (p *unifiProvider) getLive(ctx context.Context, put *http.Request) (map[string]any, error) {
	get, err := http.NewRequestWithContext(ctx, http.MethodGet, put.URL.String(), nil)
	if err != nil {
		return nil, err
	}
	get.Header = put.Header.Clone()
	resp, err := p.handler.GetHTTPClient().Do(get)
	if err != nil {
		return nil, controller.NewTransportError(http.MethodGet, get.URL.String(), err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, controller.NewTransportError(http.MethodGet, get.URL.String(), err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("reading the object before the update: %w", controller.NewError(http.MethodGet, get.URL.String(), resp.StatusCode, b))
	}
	var obj map[string]any
	if err := json.Unmarshal(b, &obj); err != nil {
		return nil, fmt.Errorf("reading the object before the update: decoding the console's answer: %w", err)
	}
	return obj, nil
}
