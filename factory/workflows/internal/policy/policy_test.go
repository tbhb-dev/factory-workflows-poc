// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package policy

import (
	"encoding/json"
	"reflect"
	"testing"
)

// TestRequestJSONRoundTrip is what Temporal does to every Decide call: encode, decode, hand to the engine.
// Attrs is keyed by a struct, so it must survive, or the engine would judge entities with no attributes.
func TestRequestJSONRoundTrip(t *testing.T) {
	res := Ref{Type: "Issue", ID: "o/r#1"}
	in := Request{
		Principal: Ref{Type: "Person", ID: "ann"}, Action: "SetReady", Resource: res,
		Attrs:     map[Ref]map[string]any{res: {"type": "Feature"}, {Type: "Person", ID: "ann"}: {"kind": "human"}},
		Approvers: []string{"bob"}, Changed: []string{"a.go"}, Context: map[string]any{"ready_gate_ok": true},
	}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var out Request
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !reflect.DeepEqual(in, out) {
		t.Errorf("round trip changed the request:\n in  %+v\n out %+v", in, out)
	}
}
