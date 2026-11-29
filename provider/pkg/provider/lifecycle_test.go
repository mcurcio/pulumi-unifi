package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/common/resource/plugin"
	pulumirpc "github.com/pulumi/pulumi/sdk/v3/proto/go"
	"google.golang.org/protobuf/types/known/structpb"
)

// The lifecycle corrections of the framework-served (official) resources
// (read.go, update.go, diff.go), each a defect the live regression suite
// (test/regression) measured, driven through the real provider + framework
// over the generated artifacts against an in-process official API: one
// object store whose item GET, PUT (a replace, like the controller's),
// DELETE and 404 behave like the Integration API's.

// officialFake is an in-process official API: objects by item path, and
// every PUT body it received.
type officialFake struct {
	mu   sync.Mutex
	objs map[string]map[string]any // item path suffix (".../<id>") -> object
	coll string                    // the collection path suffix the list answers on
	puts []map[string]any
}

func (f *officialFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var key string
	for k := range f.objs {
		if strings.HasSuffix(r.URL.Path, k) {
			key = k
		}
	}
	w.Header().Set("Content-Type", "application/json")
	if key == "" && r.Method == http.MethodGet && f.coll != "" && strings.HasSuffix(r.URL.Path, f.coll) {
		var data []any
		for _, o := range f.objs {
			data = append(data, o)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"offset": 0, "limit": 200, "count": len(data), "totalCount": len(data), "data": data})
		return
	}
	obj, ok := f.objs[key]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"statusCode":404,"code":"api.resource-not-found","message":"Requested resource does not exist"}`)
		return
	}
	switch r.Method {
	case http.MethodGet:
		_ = json.NewEncoder(w).Encode(obj)
	case http.MethodPut:
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.puts = append(f.puts, body)
		// A replace: what the body leaves out is gone (measured).
		next := map[string]any{"id": obj["id"], "metadata": obj["metadata"]}
		for k, v := range body {
			next[k] = v
		}
		f.objs[key] = next
		_ = json.NewEncoder(w).Encode(next)
	case http.MethodDelete:
		delete(f.objs, key)
		w.WriteHeader(http.StatusOK)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// lifecycleSite is the site the lifecycle tests configure: an id, so the
// one site resolver makes no call.
const lifecycleSite = "5f8a0c3e-0000-4000-8000-00000000a001"

// The runtimes a lifecycle test runs on: the framework as it served the
// official resources (the reference, referenceMetadata), and the plugin's
// stack (dispatch → engine, which serves them since contract-first.md §8
// step 4). Each correction holds on both.
const (
	onFramework = "framework"
	onPlugin    = "plugin"
)

var runtimes = []string{onFramework, onPlugin}

// eachRuntime runs test on each runtime, each against its own fake (mk).
func eachRuntime(t *testing.T, mk func() *officialFake, test func(t *testing.T, rp pulumirpc.ResourceProviderServer, f *officialFake)) {
	t.Helper()
	for _, rt := range runtimes {
		t.Run(rt, func(t *testing.T) {
			f := mk()
			test(t, lifecycleProvider(t, f, rt), f)
		})
	}
}

// lifecycleProvider is the provider of the runtime rt configured against f
// the way the Pulumi engine configures it (old inputs sent).
func lifecycleProvider(t *testing.T, f *officialFake, rt string) pulumirpc.ResourceProviderServer {
	t.Helper()
	srv := httptest.NewTLSServer(f)
	t.Cleanup(srv.Close)
	meta := readArtifact(t, "metadata.json")
	if rt == onFramework {
		meta = referenceMetadata(t)
	}
	rp, err := makeProvider(nil, "unifi", "0.0.0-test",
		readArtifact(t, "schema.json"), readArtifact(t, "openapi_generated.yml"), meta)
	if err != nil {
		t.Fatal(err)
	}
	if rt == onPlugin {
		rp = wrapPlugin(t, rp)
	}
	if _, err := rp.Configure(context.Background(), &pulumirpc.ConfigureRequest{
		SendsOldInputs: true, SendsOldInputsToDelete: true,
		Variables: map[string]string{
			"unifi:config:apiKey":        "k",
			"unifi:config:apiHost":       strings.TrimPrefix(srv.URL, "https://"),
			"unifi:config:siteId":        lifecycleSite,
			"unifi:config:allowInsecure": "true",
		},
	}); err != nil {
		t.Fatal(err)
	}
	return rp
}

func props(t *testing.T, m map[string]any) *structpb.Struct {
	t.Helper()
	if m == nil {
		return nil
	}
	s, err := plugin.MarshalProperties(resource.NewPropertyMapFromMap(m), plugin.MarshalOptions{KeepSecrets: true})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func unprops(t *testing.T, s *structpb.Struct) map[string]any {
	t.Helper()
	pm, err := plugin.UnmarshalProperties(s, plugin.MarshalOptions{KeepSecrets: true})
	if err != nil {
		t.Fatal(err)
	}
	return pm.Mappable()
}

// copyObj copies a live object, so each runtime's fake starts from the same.
func copyObj(m map[string]any) map[string]any {
	b, _ := json.Marshal(m)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return out
}

func urn(token string) string { return "urn:pulumi:t::p::" + token + "::res" }

const recID = "11111111-1111-4111-8111-111111111111"

// aRecord is a live DNS A record as the controller returns it: with the
// response-only id and metadata.
func aRecord(ip string) map[string]any {
	return map[string]any{"type": "A_RECORD", "id": recID, "enabled": true, "domain": "a.test",
		"ipv4Address": ip, "ttlSeconds": 60.0, "metadata": map[string]any{"origin": "USER_DEFINED"}}
}

// TestReadRefreshesVariantFields: a refresh takes every managed input from the
// object, variant-only ones included. Before, the framework filtered the
// object against the discriminated body's base (enabled, type), so
// ipv4Address kept its old value and drift in it never showed (measured live:
// unifi:dns:ARecord, drift step).
func TestReadRefreshesVariantFields(t *testing.T) {
	eachRuntime(t, func() *officialFake {
		return &officialFake{objs: map[string]map[string]any{"/" + recID: aRecord("192.0.2.99")}}
	}, func(t *testing.T, rp pulumirpc.ResourceProviderServer, _ *officialFake) {
		old := map[string]any{"type": "A_RECORD", "enabled": true, "domain": "a.test", "ipv4Address": "192.0.2.11", "ttlSeconds": 60}
		state := aRecord("192.0.2.11")
		resp, err := rp.Read(context.Background(), &pulumirpc.ReadRequest{Id: recID, Urn: urn("unifi:dns:ARecord"),
			Inputs: props(t, old), Properties: props(t, state)})
		if err != nil {
			t.Fatal(err)
		}
		in := unprops(t, resp.GetInputs())
		if in["ipv4Address"] != "192.0.2.99" {
			t.Errorf("refreshed ipv4Address = %v, want the live 192.0.2.99 (inputs %v)", in["ipv4Address"], in)
		}
		if _, ok := in["metadata"]; ok {
			t.Errorf("refreshed inputs adopted the response-only metadata: %v", in)
		}
	})
}

// TestReadImportTakesRequiredInputs: an import reads back the variant's
// required inputs and its discriminator, never a response-only field. Before,
// it kept metadata (an object the framework never filters), which is not an
// input: the import planned a replace and failed (measured live:
// unifi:dns:ARecord, import step).
func TestReadImportTakesRequiredInputs(t *testing.T) {
	eachRuntime(t, func() *officialFake {
		return &officialFake{objs: map[string]map[string]any{"/" + recID: aRecord("192.0.2.11")}}
	}, func(t *testing.T, rp pulumirpc.ResourceProviderServer, _ *officialFake) {
		resp, err := rp.Read(context.Background(), &pulumirpc.ReadRequest{Id: recID, Urn: urn("unifi:dns:ARecord")})
		if err != nil {
			t.Fatal(err)
		}
		in := unprops(t, resp.GetInputs())
		want := map[string]any{"type": "A_RECORD", "enabled": true, "domain": "a.test", "ipv4Address": "192.0.2.11", "ttlSeconds": 60.0}
		if len(in) != len(want) {
			t.Errorf("imported inputs %v, want exactly %v", in, want)
		}
		for k, v := range want {
			if in[k] != v {
				t.Errorf("imported %s = %v, want %v", k, in[k], v)
			}
		}
	})
}

// TestReadGoneIsDeleted: a read of an object deleted out of band reports it
// gone (an empty id: Pulumi drops it from the state), not an error.
func TestReadGoneIsDeleted(t *testing.T) {
	eachRuntime(t, func() *officialFake { return &officialFake{objs: map[string]map[string]any{}} },
		func(t *testing.T, rp pulumirpc.ResourceProviderServer, _ *officialFake) {
			old := map[string]any{"type": "A_RECORD", "enabled": true, "domain": "a.test", "ipv4Address": "192.0.2.11", "ttlSeconds": 60}
			resp, err := rp.Read(context.Background(), &pulumirpc.ReadRequest{Id: recID, Urn: urn("unifi:dns:ARecord"),
				Inputs: props(t, old), Properties: props(t, aRecord("192.0.2.11"))})
			if err != nil {
				t.Fatalf("read of a gone object: %v; want it reported gone", err)
			}
			if resp.GetId() != "" {
				t.Errorf("read of a gone object: id %q, want empty", resp.GetId())
			}
		})
}

// TestDeleteGoneSucceeds: deleting an object that is already gone succeeds
// (measured live: the regression suite's destroy after an out-of-band delete
// failed on the 404).
func TestDeleteGoneSucceeds(t *testing.T) {
	eachRuntime(t, func() *officialFake { return &officialFake{objs: map[string]map[string]any{}} },
		func(t *testing.T, rp pulumirpc.ResourceProviderServer, _ *officialFake) {
			old := map[string]any{"type": "A_RECORD", "enabled": true, "domain": "a.test", "ipv4Address": "192.0.2.11", "ttlSeconds": 60}
			if _, err := rp.Delete(context.Background(), &pulumirpc.DeleteRequest{Id: recID, Urn: urn("unifi:dns:ARecord"),
				Properties: props(t, aRecord("192.0.2.11")), OldInputs: props(t, old)}); err != nil {
				t.Errorf("delete of a gone object: %v; want success", err)
			}
		})
}

// TestUpdateKeepsUnmanagedFields: an update PUT carries every live field the
// program does not manage, and leaves out a field the program dropped (so it
// goes back to its default). Before, the PUT was the new inputs alone, and the
// controller's PUT is a replace: a description set in the UI was wiped by a
// rename (measured live on an AclRuleIpv4).
func TestUpdateKeepsUnmanagedFields(t *testing.T) {
	live := map[string]any{"type": "IPV4", "id": recID, "name": "a", "enabled": true, "action": "BLOCK",
		"description": "set in the UI", "protocolFilter": []any{"TCP"}, "index": 0.0,
		"metadata": map[string]any{"origin": "USER_DEFINED"}}
	eachRuntime(t, func() *officialFake {
		return &officialFake{objs: map[string]map[string]any{"/" + recID: copyObj(live)}}
	}, func(t *testing.T, rp pulumirpc.ResourceProviderServer, f *officialFake) {
		old := map[string]any{"type": "IPV4", "name": "a", "enabled": true, "action": "BLOCK", "protocolFilter": []any{"TCP"}}
		news := map[string]any{"type": "IPV4", "name": "b", "enabled": true, "action": "BLOCK"}
		if _, err := rp.Update(context.Background(), &pulumirpc.UpdateRequest{Id: recID, Urn: urn("unifi:acl:Ipv4Rule"),
			Olds: props(t, live), News: props(t, news), OldInputs: props(t, old)}); err != nil {
			t.Fatal(err)
		}
		if len(f.puts) != 1 {
			t.Fatalf("%d PUTs, want 1", len(f.puts))
		}
		put := f.puts[0]
		if put["name"] != "b" {
			t.Errorf("PUT name = %v, want the new b", put["name"])
		}
		if put["description"] != "set in the UI" {
			t.Errorf("PUT description = %v, want the unmanaged live value kept (body %v)", put["description"], put)
		}
		if _, ok := put["protocolFilter"]; ok {
			t.Errorf("PUT carries protocolFilter, which the program dropped (body %v); want it reset", put)
		}
		for _, k := range []string{"id", "metadata", "index"} {
			if _, ok := put[k]; ok {
				t.Errorf("PUT carries the response-only %s (body %v)", k, put)
			}
		}
	})
}

// TestDiffAddAtLiveValueIsNoChange: an input the program adds at the value the
// object has is no change (so an import that reads back the required inputs
// accepts a program that also declares an optional field at its live value);
// at another value it is an in-place update, detailed by property (before,
// the diff named no property, so a preview of a refreshed drift showed an
// update of nothing: measured live, unifi:dns:ARecord drift step).
func TestDiffAddAtLiveValueIsNoChange(t *testing.T) {
	eachRuntime(t, func() *officialFake { return &officialFake{objs: map[string]map[string]any{}} },
		func(t *testing.T, rp pulumirpc.ResourceProviderServer, _ *officialFake) {
			live := map[string]any{"type": "IPV4", "id": recID, "name": "a", "enabled": true, "action": "BLOCK", "description": "d"}
			old := map[string]any{"type": "IPV4", "name": "a", "enabled": true, "action": "BLOCK"}
			for _, c := range []struct {
				desc string
				want pulumirpc.DiffResponse_DiffChanges
			}{{"d", pulumirpc.DiffResponse_DIFF_NONE}, {"e", pulumirpc.DiffResponse_DIFF_SOME}} {
				news := map[string]any{"type": "IPV4", "name": "a", "enabled": true, "action": "BLOCK", "description": c.desc}
				resp, err := rp.Diff(context.Background(), &pulumirpc.DiffRequest{Id: recID, Urn: urn("unifi:acl:Ipv4Rule"),
					Olds: props(t, live), OldInputs: props(t, old), News: props(t, news)})
				if err != nil {
					t.Fatal(err)
				}
				if resp.GetChanges() != c.want || len(resp.GetReplaces()) != 0 {
					t.Errorf("description added as %q (live d): changes %v replaces %v, want %v in place", c.desc, resp.GetChanges(), resp.GetReplaces(), c.want)
				}
				// A change names its property (a preview shows what drifted).
				if c.want == pulumirpc.DiffResponse_DIFF_SOME {
					if d := resp.GetDetailedDiff()["description"]; !resp.GetHasDetailedDiff() || d == nil || d.GetKind() != pulumirpc.PropertyDiff_ADD {
						t.Errorf("description added as %q: detailed diff %v, want description ADD", c.desc, resp.GetDetailedDiff())
					}
				}
			}
		})
}

// TestImportByName: a framework resource with a required name imports by its
// name (docs/design/public-surface.md §3.4), matched within the token's
// variant; an unknown name fails naming the candidates. Before, the name went
// to the item GET as an id and the import failed (measured live:
// unifi:acl:Ipv4Rule).
func TestImportByName(t *testing.T) {
	const macID = "22222222-2222-4222-8222-222222222222"
	eachRuntime(t, func() *officialFake {
		return &officialFake{coll: "/acl-rules", objs: map[string]map[string]any{
			"/" + recID: {"type": "IPV4", "id": recID, "name": "web", "enabled": true, "action": "BLOCK", "index": 0.0},
			"/" + macID: {"type": "MAC", "id": macID, "name": "web", "enabled": true, "action": "BLOCK", "networkIdFilter": "n", "index": 1.0},
		}}
	}, func(t *testing.T, rp pulumirpc.ResourceProviderServer, _ *officialFake) {
		resp, err := rp.Read(context.Background(), &pulumirpc.ReadRequest{Id: "web", Urn: urn("unifi:acl:Ipv4Rule")})
		if err != nil {
			t.Fatalf("import by name: %v", err)
		}
		if resp.GetId() != recID {
			t.Errorf("import by name: id %q, want the IPV4 rule %s", resp.GetId(), recID)
		}
		_, err = rp.Read(context.Background(), &pulumirpc.ReadRequest{Id: "nope", Urn: urn("unifi:acl:Ipv4Rule")})
		// The framework said "names: web", the engine says "candidates: web".
		if err == nil || !strings.Contains(err.Error(), `import id "nope" is not the id or name of a`) || !strings.Contains(err.Error(), ": web)") {
			t.Errorf("import of an unknown name: %v; want the names", err)
		}
	})
}
