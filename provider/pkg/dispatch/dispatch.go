// Package dispatch is the routing layer (docs/design/private-binding.md §S2.2,
// L5; docs/design/public-surface.md §1.1): the plugin's ResourceProviderServer.
// It sends every resource token the surface (surface.json) lists and every
// function to the one engine; there is no other runtime (contract-first.md §8
// step 5), so a token the surface does not list is unknown.
// It translates gRPC to the engine's lifecycle and back, builds the bindings
// from the one connection model (apiKey, apiHost, siteId, allowInsecure: one
// controller client with its TLS policy, X-API-Key and 429 retry), and puts
// the version guard in front of the kinds whose versionPolicy is exact. Which
// backend serves a kind is surface.json data it routes by, never a token
// prefix. It holds no lifecycle and no wire format.
package dispatch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	pbempty "github.com/golang/protobuf/ptypes/empty"
	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/common/resource/plugin"
	"github.com/pulumi/pulumi/sdk/v3/go/common/util/logging"
	pulumirpc "github.com/pulumi/pulumi/sdk/v3/proto/go"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/mcurcio/pulumi-unifi/provider/pkg/binding/classic"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/binding/official"
	v2 "github.com/mcurcio/pulumi-unifi/provider/pkg/binding/v2"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/controller"
	"github.com/mcurcio/pulumi-unifi/provider/pkg/engine"
)

// configEnv is the one connection model's keys and their environment
// fallbacks (docs/design/public-surface.md §4).
var configEnv = map[string]string{
	"apiKey":        "UNIFI_APIKEY",
	"apiHost":       "UNIFI_API_HOST",
	"siteId":        "UNIFI_SITEID",
	"allowInsecure": "UNIFI_ALLOW_INSECURE",
}

// Dispatcher is the plugin's server (design §2, §S2.2): every resource the
// surface lists and every function go to the engine. The calls it does not
// serve (Construct, Call) answer Unimplemented.
type Dispatcher struct {
	pulumirpc.UnimplementedResourceProviderServer

	name    string
	version string
	schema  []byte
	surface *engine.Surface
	engine  *engine.Engine
	// site is the configured siteId (a name or the official UUID).
	site string
	// v2 and classic are the Network-app bindings; kept for tests.
	v2      *v2.Binding
	classic *classic.Binding
	guard   *versionGuard

	// keyErr is set by a Configure without apiKey: every resource and
	// function needs it (one connection model), so every call returns it.
	keyErr error
	// siteErr is set by a Configure whose siteId the console does not have:
	// every resource returns it (functions take the site as an argument).
	siteErr error
	// hostErr is set by a Configure whose apiHost is not a bare host: every
	// resource and function returns it.
	hostErr error

	// Warning shows a diagnostic to the user (the engine host's log, set by
	// the plugin's main; nil in tests that do not look). urn is "" for a
	// function.
	Warning func(ctx context.Context, urn, msg string)
}

// errNoKey is the one missing-key error, for every kind.
var errNoKey = controller.ErrNoAPIKey

// NewDispatcher builds the plugin's server. schema is the one schema
// GetSchema returns; surface is surface.json; version is the plugin's.
func NewDispatcher(name, version string, schema, surface []byte) (*Dispatcher, error) {
	s, err := engine.ParseSurface(surface)
	if err != nil {
		return nil, err
	}
	d := &Dispatcher{name: name, version: version, schema: schema, surface: s}
	d.engine = &engine.Engine{Surface: s,
		Site: func() string { return d.site },
		// A singleton's release (§S2.5, §S2.8); to the plugin log
		// (private-binding.md §S2.14 row 7).
		Warn: func(msg string) { logging.Warningf("%s", msg) }}
	d.configureBindings(controller.Config{}, "default")
	return d, nil
}

// configureBindings builds the one controller client every engine-served kind
// shares (TLS policy, X-API-Key, 429 retry; docs/design/private-binding.md
// §S2.2 L1, §S2.6), the one site resolver (cached per Configure), and a
// binding per API over them, each behind the version
// guard (which checks only the kinds whose versionPolicy is exact). A new
// Configure re-arms the guard.
func (d *Dispatcher) configureBindings(cfg controller.Config, site string) {
	ctl := controller.New(cfg)
	root, err := ctl.NetworkRoot()
	if err != nil {
		root = "" // the binding reports what to set on the first call
	}
	sites := &controller.SiteResolver{C: ctl}
	d.site = site
	d.v2 = &v2.Binding{BaseURL: root, Site: site, Ctl: ctl, Sites: sites}
	d.classic = &classic.Binding{BaseURL: root, Site: site, Ctl: ctl, Sites: sites}
	d.engine.SiteUUID = sites.UUID
	d.guard = &versionGuard{want: d.surface.Source.NetworkVersion, read: d.classic.NetworkVersion, tokens: d.surface.VersionCoupled()}
	d.engine.Bindings = map[string]engine.Binding{
		engine.APIOfficial: d.guard.wrap(&official.Binding{C: ctl, Sites: sites}),
		engine.APIV2:       d.guard.wrap(d.v2),
		engine.APIClassic:  d.guard.wrap(d.classic),
	}
}

// Surface returns the engine-served kinds.
func (d *Dispatcher) Surface() *engine.Surface { return d.surface }

// served returns the surface kind the URN's type names, or nil.
func (d *Dispatcher) served(urn string) *engine.Kind {
	return d.surface.Find(string(resource.URN(urn).Type()))
}

// route returns the engine kind the URN's type names. Without apiKey, or
// with a configuration the console refuses, nothing is served; a token the
// surface does not list is unknown.
func (d *Dispatcher) route(urn string) (*engine.Kind, error) {
	if err := d.configErr(); err != nil {
		return nil, err
	}
	if d.siteErr != nil {
		return nil, d.siteErr
	}
	if k := d.served(urn); k != nil {
		return k, nil
	}
	return nil, fmt.Errorf("unknown resource type %s", publicName(string(resource.URN(urn).Type())))
}

// configErr is the error every call returns while the configuration is
// unusable (no apiKey, an apiHost that is not a bare host).
func (d *Dispatcher) configErr() error {
	if d.keyErr != nil {
		return d.keyErr
	}
	return d.hostErr
}

// GetSchema returns the one schema.
func (d *Dispatcher) GetSchema(context.Context, *pulumirpc.GetSchemaRequest) (*pulumirpc.GetSchemaResponse, error) {
	return &pulumirpc.GetSchemaResponse{Schema: string(d.schema)}, nil
}

// GetPluginInfo returns the plugin's version.
func (d *Dispatcher) GetPluginInfo(context.Context, *pbempty.Empty) (*pulumirpc.PluginInfo, error) {
	return &pulumirpc.PluginInfo{Version: d.version}, nil
}

// CheckConfig accepts the provider's configuration as given: Configure
// validates it, where the environment fallbacks are known.
func (d *Dispatcher) CheckConfig(_ context.Context, req *pulumirpc.CheckRequest) (*pulumirpc.CheckResponse, error) {
	return &pulumirpc.CheckResponse{Inputs: req.GetNews()}, nil
}

// DiffConfig reports no change: a new configuration never replaces the
// resources (each resource's own siteId is its own input).
func (d *Dispatcher) DiffConfig(context.Context, *pulumirpc.DiffRequest) (*pulumirpc.DiffResponse, error) {
	return &pulumirpc.DiffResponse{}, nil
}

// Attach accepts the engine's address (a debugger-started plugin); the
// diagnostics go through the host the plugin was started with.
func (d *Dispatcher) Attach(context.Context, *pulumirpc.PluginAttach) (*pbempty.Empty, error) {
	return &pbempty.Empty{}, nil
}

// GetMapping has no mappings: the provider converts no other provider's
// programs.
func (d *Dispatcher) GetMapping(context.Context, *pulumirpc.GetMappingRequest) (*pulumirpc.GetMappingResponse, error) {
	return &pulumirpc.GetMappingResponse{}, nil
}

// Cancel has nothing to stop: every call is bounded by its own timeouts.
func (d *Dispatcher) Cancel(context.Context, *pbempty.Empty) (*pbempty.Empty, error) {
	return &pbempty.Empty{}, nil
}

// ---------------------------------------------------------------- config

// Configure configures the bindings from the one connection model. apiKey
// is required for every resource and function; apiHost is a bare host.
func (d *Dispatcher) Configure(ctx context.Context, req *pulumirpc.ConfigureRequest) (*pulumirpc.ConfigureResponse, error) {
	vars := req.GetVariables()
	get := func(key string) string {
		if v := vars[d.name+":config:"+key]; v != "" {
			return v
		}
		if v := req.GetArgs().GetFields()[key]; v != nil && v.GetStringValue() != "" {
			return v.GetStringValue()
		}
		return os.Getenv(configEnv[key])
	}
	apiKey := get("apiKey")
	site := get("siteId")
	if site == "" {
		site = "default"
	}
	insecure, _ := strconv.ParseBool(get("allowInsecure"))
	d.configureBindings(controller.Config{APIHost: get("apiHost"), APIKey: apiKey, AllowInsecure: insecure}, site)
	logging.V(3).Infof("unifi: %d engine kinds, built for Network %s; site %q, api key set: %v",
		len(d.surface.Kinds), d.surface.Source.NetworkVersion, site, apiKey != "")
	d.hostErr = controller.ValidateHost(get("apiHost"))
	d.siteErr = nil
	if apiKey == "" {
		d.keyErr = errNoKey
		return &pulumirpc.ConfigureResponse{AcceptSecrets: true}, nil
	}
	d.keyErr = nil
	if d.hostErr == nil {
		d.siteErr = d.resolveSite(ctx, site)
	}
	return &pulumirpc.ConfigureResponse{AcceptSecrets: true}, nil
}

// resolveSite is the one site resolver's first use (docs/design/public-
// surface.md §4): a site name is resolved to its id once, here (the
// resolver caches it for every kind). A site name the console does not have
// is the returned error, which every resource then reports (route) before
// any request uses it. A failed lookup (the console not reachable yet) is
// not: the next call asks again and reports the console's own answer. A site
// id is used as it is (no lookup): the console answers an unknown one itself.
func (d *Dispatcher) resolveSite(ctx context.Context, site string) error {
	if controller.IsUUID(site) {
		return nil
	}
	if _, err := d.v2.Sites.UUID(ctx, site); err != nil {
		logging.V(3).Infof("unifi: site %q not resolved at configure: %v", site, err)
		return siteNotFound(err)
	}
	return nil
}

// warnVersion gives the version warning (docs/design/public-surface.md §5.2)
// for a kind the version guard does not check: a function that is no kind's
// getter (k nil) or an engine kind whose versionPolicy is not exact. The
// exact kinds get the guard's error instead.
func (d *Dispatcher) warnVersion(ctx context.Context, urn string, k *engine.Kind) {
	if d.Warning == nil || (k != nil && k.VersionPolicy == engine.VersionExact) {
		return
	}
	if msg := d.guard.warning(ctx); msg != "" {
		d.Warning(ctx, urn, msg)
	}
}

// siteNotFound is err when it says the console has no such site, else nil.
func siteNotFound(err error) error {
	var nf *controller.SiteNotFoundError
	if errors.As(err, &nf) {
		return nf
	}
	return nil
}

// ---------------------------------------------------------------- resources

var marshalOpts = plugin.MarshalOptions{KeepUnknowns: true, KeepSecrets: true, KeepOutputValues: true}

func unmarshal(s *structpb.Struct) (resource.PropertyMap, error) {
	if s == nil {
		return nil, nil
	}
	return plugin.UnmarshalProperties(s, marshalOpts)
}

func marshal(pm resource.PropertyMap) (*structpb.Struct, error) {
	return plugin.MarshalProperties(pm, marshalOpts)
}

// Check validates an engine-served resource's inputs and fills the defaults
// the engine owns.
func (d *Dispatcher) Check(ctx context.Context, req *pulumirpc.CheckRequest) (*pulumirpc.CheckResponse, error) {
	k, err := d.route(req.GetUrn())
	if err != nil {
		return nil, err
	}
	d.warnVersion(ctx, req.GetUrn(), k)
	newsS, siteErr := d.canonicalSite(ctx, req.GetNews())
	if siteErr != nil {
		return &pulumirpc.CheckResponse{Inputs: req.GetNews(),
			Failures: []*pulumirpc.CheckFailure{{Property: siteKey, Reason: siteErr.Error()}}}, nil
	}
	if newsS != req.GetNews() {
		req = proto.Clone(req).(*pulumirpc.CheckRequest)
		req.News = newsS
	}
	olds, err := unmarshal(req.GetOlds())
	if err != nil {
		return nil, err
	}
	news, err := unmarshal(req.GetNews())
	if err != nil {
		return nil, err
	}
	resp := &pulumirpc.CheckResponse{Inputs: req.GetNews()}
	if filled, changed := d.engine.Defaults(k, news); changed {
		if news = filled; news == nil {
			news = resource.PropertyMap{}
		}
		if resp.Inputs, err = marshal(news); err != nil {
			return nil, err
		}
	}
	for _, f := range d.engine.Check(k, olds, news) {
		resp.Failures = append(resp.Failures, &pulumirpc.CheckFailure{Property: f.Property, Reason: f.Reason})
	}
	return resp, nil
}

// Diff compares managed paths.
func (d *Dispatcher) Diff(ctx context.Context, req *pulumirpc.DiffRequest) (*pulumirpc.DiffResponse, error) {
	k, err := d.route(req.GetUrn())
	if err != nil {
		return nil, err
	}
	// A state written before siteId was canonicalized may hold the site's
	// name: compare ids, so the name and the id of one site are no change;
	// and a siteId set to the provider's site on one side only is no move.
	oldIn, _ := d.canonicalSite(ctx, req.GetOldInputs())
	newsS, _ := d.canonicalSite(ctx, req.GetNews())
	oldIn, newsS = d.effectiveSites(ctx, oldIn, newsS)
	if oldIn != req.GetOldInputs() || newsS != req.GetNews() {
		req = proto.Clone(req).(*pulumirpc.DiffRequest)
		req.OldInputs, req.News = oldIn, newsS
	}
	oldS := req.GetOldInputs()
	var outs resource.PropertyMap
	if oldS == nil {
		oldS = req.GetOlds()
	} else if req.GetOlds() != nil {
		o, err := unmarshal(req.GetOlds())
		if err != nil {
			return nil, err
		}
		outs = o
	}
	olds, err := unmarshal(oldS)
	if err != nil {
		return nil, err
	}
	news, err := unmarshal(req.GetNews())
	if err != nil {
		return nil, err
	}
	r, err := d.engine.DiffLive(k, olds, news, outs)
	if err != nil {
		return nil, failed("diff", k.Token, err)
	}
	resp := &pulumirpc.DiffResponse{Changes: pulumirpc.DiffResponse_DIFF_NONE, HasDetailedDiff: true,
		DetailedDiff: map[string]*pulumirpc.PropertyDiff{}, Replaces: r.Replaces, Diffs: r.Changed}
	if len(r.Changed) > 0 {
		resp.Changes = pulumirpc.DiffResponse_DIFF_SOME
	}
	for path, k := range r.Detailed {
		kind := map[string]pulumirpc.PropertyDiff_Kind{"add": pulumirpc.PropertyDiff_ADD, "update": pulumirpc.PropertyDiff_UPDATE,
			"delete": pulumirpc.PropertyDiff_DELETE}[k]
		top, _, _ := strings.Cut(path, ".")
		for _, rp := range r.Replaces {
			if rp == top {
				kind += pulumirpc.PropertyDiff_ADD_REPLACE - pulumirpc.PropertyDiff_ADD
			}
		}
		resp.DetailedDiff[path] = &pulumirpc.PropertyDiff{Kind: kind, InputDiff: true}
	}
	return resp, nil
}

// Create creates (a singleton: adopts) an engine-served object.
func (d *Dispatcher) Create(ctx context.Context, req *pulumirpc.CreateRequest) (*pulumirpc.CreateResponse, error) {
	k, err := d.route(req.GetUrn())
	if err != nil {
		return nil, err
	}
	if req.GetPreview() {
		return &pulumirpc.CreateResponse{Properties: req.GetProperties()}, nil
	}
	in, err := unmarshal(req.GetProperties())
	if err != nil {
		return nil, err
	}
	id, out, err := d.engine.Create(ctx, k, in)
	if err != nil {
		return nil, failed("create", k.Token, err)
	}
	props, err := marshal(out)
	if err != nil {
		return nil, err
	}
	return &pulumirpc.CreateResponse{Id: id, Properties: props}, nil
}

// Read refreshes or imports an engine-served object.
func (d *Dispatcher) Read(ctx context.Context, req *pulumirpc.ReadRequest) (*pulumirpc.ReadResponse, error) {
	k, err := d.route(req.GetUrn())
	if err != nil {
		return nil, err
	}
	d.warnVersion(ctx, req.GetUrn(), k)
	in, err := unmarshal(req.GetInputs())
	if err != nil {
		return nil, err
	}
	importing := len(req.GetInputs().GetFields()) == 0 && len(req.GetProperties().GetFields()) == 0
	r, err := d.engine.Read(ctx, k, req.GetId(), in, importing)
	if err != nil {
		verb := "read"
		if importing {
			verb = "import"
		}
		return nil, failed(verb, k.Token, err)
	}
	if r == nil {
		return &pulumirpc.ReadResponse{}, nil // gone
	}
	props, err := marshal(r.Outputs)
	if err != nil {
		return nil, err
	}
	inputs, err := marshal(r.Inputs)
	if err != nil {
		return nil, err
	}
	return &pulumirpc.ReadResponse{Id: r.ID, Properties: props, Inputs: inputs}, nil
}

// Update writes an engine-served object (the managed paths merged onto a fresh read).
func (d *Dispatcher) Update(ctx context.Context, req *pulumirpc.UpdateRequest) (*pulumirpc.UpdateResponse, error) {
	k, err := d.route(req.GetUrn())
	if err != nil {
		return nil, err
	}
	if req.GetPreview() {
		return &pulumirpc.UpdateResponse{Properties: req.GetNews()}, nil
	}
	oldS := req.GetOldInputs()
	if oldS == nil {
		oldS = req.GetOlds()
	}
	olds, err := unmarshal(oldS)
	if err != nil {
		return nil, err
	}
	news, err := unmarshal(req.GetNews())
	if err != nil {
		return nil, err
	}
	out, err := d.engine.Update(ctx, k, req.GetId(), olds, news)
	if err != nil {
		return nil, failed("update", k.Token, err)
	}
	props, err := marshal(out)
	if err != nil {
		return nil, err
	}
	return &pulumirpc.UpdateResponse{Properties: props}, nil
}

// Delete deletes (a singleton: releases) an engine-served object.
func (d *Dispatcher) Delete(ctx context.Context, req *pulumirpc.DeleteRequest) (*pbempty.Empty, error) {
	k, err := d.route(req.GetUrn())
	if err != nil {
		return nil, err
	}
	inS := req.GetOldInputs()
	if inS == nil {
		inS = req.GetProperties()
	}
	in, err := unmarshal(inS)
	if err != nil {
		return nil, err
	}
	if err := d.engine.Delete(ctx, k, req.GetId(), in); err != nil {
		return nil, failed("delete", k.Token, err)
	}
	return &pbempty.Empty{}, nil
}

// Invoke serves the functions, every one through the engine (docs/design/
// contract-first.md §8 step 3): an engine-served kind's getter (get<Name>,
// docs/design/public-surface.md §6.3) is read exactly as its resource is
// (Engine.Get); every other function is a surface Function (Engine.Invoke).
// A function's siteId is optional (the
// provider's site) and goes through the one resolver.
func (d *Dispatcher) Invoke(ctx context.Context, req *pulumirpc.InvokeRequest) (*pulumirpc.InvokeResponse, error) {
	if err := d.configErr(); err != nil {
		return nil, err
	}
	k := d.surface.FindGetter(req.GetTok())
	d.warnVersion(ctx, "", k)
	verb, token := "invoke", req.GetTok()
	if k != nil {
		verb, token = "get", k.Token
	}
	args, err := d.canonicalSite(ctx, req.GetArgs())
	if err != nil {
		return nil, failed(verb, token, err)
	}
	if args != req.GetArgs() {
		req = proto.Clone(req).(*pulumirpc.InvokeRequest)
		req.Args = args
	}
	if k != nil {
		resp, err := d.get(ctx, k, req.GetArgs())
		return resp, failed(verb, token, err)
	}
	fn := d.surface.FindFunction(req.GetTok())
	if fn == nil {
		// Every function is the engine's (contract-first.md §8 step 3).
		return nil, failed(verb, token, fmt.Errorf("unknown function"))
	}
	resp, err := d.invoke(ctx, fn, req.GetArgs())
	return resp, failed(verb, token, err)
}

// invoke serves an engine-served function (Engine.Invoke): a pure read by
// the same bindings and site resolver as every kind.
func (d *Dispatcher) invoke(ctx context.Context, fn *engine.Function, argsS *structpb.Struct) (*pulumirpc.InvokeResponse, error) {
	args, err := unmarshal(argsS)
	if err != nil {
		return nil, err
	}
	out, err := d.engine.Invoke(ctx, fn, args)
	if err != nil {
		return nil, err
	}
	props, err := marshal(out)
	if err != nil {
		return nil, err
	}
	return &pulumirpc.InvokeResponse{Return: props}, nil
}

// get serves an engine-served kind's getter: a pure read (Engine.Get), by
// the same bindings, site resolver and version guard as the resource.
func (d *Dispatcher) get(ctx context.Context, k *engine.Kind, argsS *structpb.Struct) (*pulumirpc.InvokeResponse, error) {
	args, err := unmarshal(argsS)
	if err != nil {
		return nil, err
	}
	id := ""
	v := args[engine.PropID]
	for v.IsSecret() {
		v = v.SecretValue().Element
	}
	if v.IsString() {
		id = v.StringValue()
	}
	out, err := d.engine.Get(ctx, k, id, args)
	if err != nil {
		return nil, err
	}
	props, err := marshal(out)
	if err != nil {
		return nil, err
	}
	return &pulumirpc.InvokeResponse{Return: props}, nil
}
