package engine

import (
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
)

// A hidden field is never an output or an import input, and a PUT body keeps
// it as the controller holds it (read-only stripped). A renamed field's
// former property name still reads from state, so a stack written before the
// rename diffs as no change.
func TestHiddenAndLegacyFields(t *testing.T) {
	k := &Kind{Token: "unifi-native:qos:BandwidthProfile", API: APIClassic, IDField: "_id", NaturalKey: []string{"name"},
		Fields: map[string]*Field{
			"name":              {Wire: "name", Property: "name", Type: "string", Required: true},
			"qos_rate_max_down": {Wire: "qos_rate_max_down", Property: "downloadLimitKbps", Type: "int", Legacy: []string{"qosRateMaxDown"}},
			"attr_no_delete":    {Wire: "attr_no_delete", Property: "attrNoDelete", Type: "bool", ReadOnly: true, Hidden: true},
			"for_wlanconf":      {Wire: "for_wlanconf", Property: "forWlanconf", Type: "bool", Hidden: true},
		}}
	live := map[string]any{"_id": "x", "name": "p", "qos_rate_max_down": 500, "attr_no_delete": true, "for_wlanconf": true}
	out := FromWire(k, live, nil)
	for _, p := range []resource.PropertyKey{"attrNoDelete", "forWlanconf"} {
		if _, ok := out[p]; ok {
			t.Errorf("hidden %s is an output: %v", p, out)
		}
	}
	body, err := MergeBody(k, live, map[string]any{}, map[string]any{"name": "p"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := body["attr_no_delete"]; ok {
		t.Error("a hidden read-only field is sent")
	}
	if body["for_wlanconf"] != true {
		t.Error("a hidden writable field is not kept at its live value")
	}
	e := &Engine{}
	olds := resource.PropertyMap{"name": resource.NewStringProperty("p"), "qosRateMaxDown": resource.NewNumberProperty(500)}
	news := resource.PropertyMap{"name": resource.NewStringProperty("p"), "downloadLimitKbps": resource.NewNumberProperty(500)}
	d, err := e.DiffLive(k, olds, news, olds)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Changed) != 0 {
		t.Errorf("a renamed property diffs: %+v", d)
	}
	if fails := e.Check(k, olds, news); len(fails) != 0 {
		t.Errorf("check: %+v", fails)
	}
}

// A closed set the controller answers in another case (a schedule's
// repeat_on_days: MON in, mon back; measured on Network 10.4.57) reads as
// the declared value, so the SDK accepts the output and a refresh finds no
// change; a value no declared one matches is kept as is.
func TestEnumReadsAsDeclared(t *testing.T) {
	days := []string{"SUN", "MON", "TUE", "WED", "THU", "FRI", "SAT"}
	k := &Kind{Token: "unifi-native:qos:Rule", API: APIV2, IDField: "_id", NaturalKey: []string{"name"},
		Fields: map[string]*Field{
			"name": {Wire: "name", Property: "name", Type: "string", Required: true},
			"schedule": {Wire: "schedule", Property: "schedule", Type: "object", Fields: map[string]*Field{
				"mode":           {Wire: "mode", Property: "mode", Type: "enum", Enum: []string{"ALWAYS", "EVERY_WEEK"}},
				"repeat_on_days": {Wire: "repeat_on_days", Property: "repeatOnDays", Type: "array", Items: &Field{Type: "enum", Enum: days}},
			}},
		}}
	live := map[string]any{"_id": "x", "name": "r", "schedule": map[string]any{"mode": "EVERY_WEEK", "repeat_on_days": []any{"mon", "Wed", "funday"}}}
	out := FromWire(k, live, nil)
	got := out["schedule"].ObjectValue()["repeatOnDays"].ArrayValue()
	want := []string{"MON", "WED", "funday"}
	for i, w := range want {
		if got[i].StringValue() != w {
			t.Errorf("repeatOnDays[%d] = %q, want %q", i, got[i].StringValue(), w)
		}
	}
	news := resource.PropertyMap{"name": resource.NewStringProperty("r"), "schedule": resource.NewObjectProperty(resource.PropertyMap{
		"mode":         resource.NewStringProperty("EVERY_WEEK"),
		"repeatOnDays": resource.NewArrayProperty([]resource.PropertyValue{resource.NewStringProperty("MON"), resource.NewStringProperty("WED"), resource.NewStringProperty("funday")}),
	})}
	d, err := (&Engine{}).DiffLive(k, news, news, out)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Changed) != 0 {
		t.Errorf("declared days against the controller's lower-case answer: changes %v, want none", d.Changed)
	}
}
