// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package ids

import (
	"encoding/json"
	"os"
	"testing"
)

type branchCase struct {
	Ref   string `json:"ref"`
	Issue int    `json:"issue"`
	K     int    `json:"k"`
	Part  string `json:"part"`
	OK    bool   `json:"ok"`
}

// The dispatcher's build_key test reads the same table.
func TestParseBuildBranchTable(t *testing.T) {
	b, err := os.ReadFile("testdata/build_branches.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []branchCase
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		i, k, p, ok := ParseBuildBranch(c.Ref)
		if ok != c.OK || i != c.Issue || k != c.K || p != c.Part {
			t.Errorf("%q: got %d %d %q %v", c.Ref, i, k, p, ok)
		}
		if ok && BuildBranch(i, k, p) != c.Ref {
			t.Errorf("%q: round trip gave %q", c.Ref, BuildBranch(i, k, p))
		}
	}
}
