package provider

import (
	"context"
	"sort"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/common/resource/plugin"
	pulumirpc "github.com/pulumi/pulumi/sdk/v3/proto/go"
)

// OnDiff classifies the changes of a discriminated variant against its own
// update schema (docs/design/private-binding.md §S2.14).
//
// The framework decides "update in place" vs "replace" by looking each changed
// property up in the update operation's request-body schema, and replaces when
// the property is not there. For a oneOf+discriminator body it looks only at the
// shared base's properties, so every variant-only field (AclRuleIpv4's
// protocolFilter, AclRuleMac's networkIdFilter, DnsARecord's ipv4Address, ...)
// counted as "not updatable": changing or dropping one replaced the object,
// although the PUT accepts it. Measured live on AclRuleIpv4 (slice 2 step 1).
//
// This hook resolves the variant the new inputs name (the discriminator value)
// and classifies against the base's properties plus the variant's own, allOf
// members included (bodyFields). A body without a discriminator, or a variant
// it cannot resolve, falls through to the framework (nil response).
//
// A property the new inputs add at the value the object already has (the old
// outputs) is no change: an import reads back the required inputs only
// (read.go), so a program that also declares an optional field at its live
// value imports cleanly, and declaring a field at the value it has never
// needs a PUT. A change of an input the old inputs hold always diffs.
//
// The response is detailed (each property with its kind of change), so a
// preview names the drifted property (measured: without it, a refreshed
// drift in DnsARecord.ipv4Address previewed as an update of nothing).
func (p *unifiProvider) OnDiff(_ context.Context, req *pulumirpc.DiffRequest, _ string, diff *resource.ObjectDiff, jsonReq *openapi3.MediaType) (*pulumirpc.DiffResponse, error) {
	if diff == nil || jsonReq == nil || jsonReq.Schema == nil || jsonReq.Schema.Value == nil {
		return nil, nil
	}
	opts := plugin.MarshalOptions{KeepUnknowns: true, KeepSecrets: true, SkipNulls: true}
	news, err := plugin.UnmarshalProperties(req.GetNews(), opts)
	if err != nil {
		return nil, err
	}
	disc := p.names().sdkDisc(news)
	props := variantProperties(p.doc, jsonReq.Schema.Value, disc)
	if props == nil {
		return nil, nil
	}
	fields := bodyFields(p.doc, jsonReq.Schema.Value, disc)
	olds, err := plugin.UnmarshalProperties(req.GetOlds(), opts)
	if err != nil {
		return nil, err
	}
	var replaces, diffs []string
	detailed := map[string]*pulumirpc.PropertyDiff{}
	// kind is the change; its _REPLACE form is the next enum value.
	classify := func(key resource.PropertyKey, kind pulumirpc.PropertyDiff_Kind) {
		k := string(key)
		if props[p.names().api(k)] {
			diffs = append(diffs, k)
		} else {
			replaces = append(replaces, k)
			kind++
		}
		detailed[k] = &pulumirpc.PropertyDiff{Kind: kind, InputDiff: true}
	}
	for k, v := range diff.Adds {
		if live, ok := olds[k]; !ok || !unwrap(live).DeepEquals(unwrap(v)) {
			classify(k, pulumirpc.PropertyDiff_ADD)
		}
	}
	for k := range diff.Updates {
		// A set (uniqueItems) the API answers in its own order is no change.
		if f := fields[p.names().api(string(k))]; f != nil && f.UniqueItems && sameSet(olds[k], news[k]) {
			continue
		}
		classify(k, pulumirpc.PropertyDiff_UPDATE)
	}
	for k := range diff.Deletes {
		classify(k, pulumirpc.PropertyDiff_DELETE)
	}
	if len(diffs)+len(replaces) == 0 {
		return &pulumirpc.DiffResponse{Changes: pulumirpc.DiffResponse_DIFF_NONE}, nil
	}
	sort.Strings(replaces)
	sort.Strings(diffs)
	return &pulumirpc.DiffResponse{Changes: pulumirpc.DiffResponse_DIFF_SOME, Replaces: replaces,
		Diffs: append(append([]string(nil), diffs...), replaces...), DetailedDiff: detailed, HasDetailedDiff: true}, nil
}

// sameSet reports whether two arrays hold the same members, in any order.
func sameSet(a, b resource.PropertyValue) bool {
	a, b = unwrap(a), unwrap(b)
	if !a.IsArray() || !b.IsArray() || len(a.ArrayValue()) != len(b.ArrayValue()) {
		return false
	}
	used := make([]bool, len(b.ArrayValue()))
	for _, x := range a.ArrayValue() {
		found := false
		for i, y := range b.ArrayValue() {
			if !used[i] && unwrap(x).DeepEquals(unwrap(y)) {
				used[i], found = true, true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// unwrap is v without its secret wrapper (a secret compares by its value).
func unwrap(v resource.PropertyValue) resource.PropertyValue {
	for v.IsSecret() {
		v = v.SecretValue().Element
	}
	return v
}

// variantProperties returns the API property names a discriminated update body
// accepts for the variant disc names: the base's properties, the variant
// schema's, and those of its allOf members. nil when the body has no
// discriminator or the variant does not resolve.
func variantProperties(doc *openapi3.T, body *openapi3.Schema, disc func(string) (string, bool)) map[string]bool {
	if variantSchema(doc, body, disc) == nil {
		return nil
	}
	out := map[string]bool{}
	for name := range bodyFields(doc, body, disc) {
		out[name] = true
	}
	return out
}
