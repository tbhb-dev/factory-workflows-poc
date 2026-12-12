// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package machine

import "testing"

func TestTable(t *testing.T) {
	tb := Table[string, string, string]{
		Rows:   []Row[string, string, string]{{ID: "T0", From: []string{"a"}, Event: "go", To: "b"}},
		Ignore: map[string][]string{"stop": {"a", "b"}},
	}
	if len(tb.Candidates("a", "go")) != 1 || !tb.Ignored("b", "stop") {
		t.Fatal("lookup failed")
	}
	if err := CheckTotal(tb, []string{"a", "b"}, []string{"go", "stop"}); err == nil {
		t.Fatal("want gap for (b, go)")
	}
}
