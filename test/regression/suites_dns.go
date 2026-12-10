package regression

import "strings"

// The dns group: the record kinds (official, engine-served since contract-first.md §8 step 4) and their
// functions. Every input of a record kind is required, so none has an
// unmanaged field; a record has no name, so it imports by its id.

// dnsRecord is one record kind: its discriminator, the variant's fields on
// create and on update, and the field drift changes.
type dnsRecord struct {
	short, token, typ     string
	create, update, drift map[string]any
}

var dnsRecords = []dnsRecord{
	{"a-record", "ARecord", "A_RECORD",
		map[string]any{"ipv4Address": "192.0.2.10", "ttlSeconds": 300},
		map[string]any{"ipv4Address": "192.0.2.11", "ttlSeconds": 600},
		map[string]any{"ipv4Address": "192.0.2.99"}},
	{"aaaa-record", "AaaaRecord", "AAAA_RECORD",
		map[string]any{"ipv6Address": "2001:db8::10", "ttlSeconds": 300},
		map[string]any{"ipv6Address": "2001:db8::11", "ttlSeconds": 600},
		map[string]any{"ipv6Address": "2001:db8::99"}},
	{"cname-record", "CnameRecord", "CNAME_RECORD",
		map[string]any{"targetDomain": "target-1.regression.test", "ttlSeconds": 300},
		map[string]any{"targetDomain": "target-2.regression.test", "ttlSeconds": 600},
		map[string]any{"targetDomain": "target-drift.regression.test"}},
	{"forward-domain", "ForwardDomain", "FORWARD_DOMAIN",
		map[string]any{"ipAddress": "192.0.2.53"},
		map[string]any{"ipAddress": "192.0.2.54"},
		map[string]any{"ipAddress": "192.0.2.99"}},
	{"mx-record", "MxRecord", "MX_RECORD",
		map[string]any{"mailServerDomain": "mx-1.regression.test", "priority": 10},
		map[string]any{"mailServerDomain": "mx-2.regression.test", "priority": 20},
		map[string]any{"priority": 99}},
	{"srv-record", "SrvRecord", "SRV_RECORD",
		map[string]any{"service": "_sip", "protocol": "_tcp", "serverDomain": "sip-1.regression.test", "port": 5060, "priority": 10, "weight": 5},
		map[string]any{"service": "_sip", "protocol": "_tcp", "serverDomain": "sip-2.regression.test", "port": 5061, "priority": 20, "weight": 10},
		map[string]any{"weight": 99}},
	{"txt-record", "TxtRecord", "TXT_RECORD",
		map[string]any{"text": "v=regression1"},
		map[string]any{"text": "v=regression2"},
		map[string]any{"text": "v=drift"}},
}

// inputs are the record's inputs: a domain unique to the run and use, and f.
func (d dnsRecord) inputs(use string, f map[string]any) Values {
	return func(l *Live) map[string]any {
		m := map[string]any{"domain": l.Prefix + "-" + use + ".regression.test", "enabled": true}
		for k, v := range f {
			m[k] = v
		}
		return m
	}
}

func init() {
	for _, d := range dnsRecords {
		suite := "dns-" + d.short
		register(officialSuite(suite, OfficialKind{
			Token: "unifi-native:dns:" + d.token, Coll: "/dns/policies", Variant: map[string]any{"type": d.typ},
			Create: d.inputs(suite, d.create), Update: d.inputs(suite, d.update), Drift: d.drift,
			NoUnmanaged: "every input of a DNS record is required (the schema's requiredInputs)",
			Owned:       domained,
		}))
	}

	// One record of every kind, read through its get function, and the
	// list that holds them all.
	var checks []ReadCheck
	var refs []string
	for _, d := range dnsRecords {
		ref := strings.ReplaceAll(d.short, "-", "")
		fn := "unifi-native:dns:get" + d.token
		refs = append(refs, ref)
		checks = append(checks,
			getOf(fn, "id", ref, "/dns/policies/%s"),
			missingOf(fn, "id"))
	}
	checks = append(checks, listOf("unifi-native:dns:listRecords", "/dns/policies", refs...))
	register(readSuite("dns-read", ReadFixture{
		Setup: func(l *Live) []Resource {
			var rs []Resource
			for _, d := range dnsRecords {
				rs = append(rs, Resource{Name: strings.ReplaceAll(d.short, "-", ""), Token: "unifi-native:dns:" + d.token,
					Inputs: d.inputs("read-"+d.short, d.create)(l)})
			}
			return rs
		},
		Checks: checks,
	}))
}
