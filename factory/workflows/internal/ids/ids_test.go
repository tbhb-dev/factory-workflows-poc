// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package ids

import "testing"

func TestBranchRoundTrip(t *testing.T) {
	i, k, p, ok := ParseBuildBranch(BuildBranch(7, 2, "a"))
	if !ok || i != 7 || k != 2 || p != "a" {
		t.Fatal(i, k, p, ok)
	}
}
