// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package ownership

import "testing"

func TestBucketRange(t *testing.T) {
	if b := Bucket("o/r#1"); b < 0 || b > 99 || b != Bucket("o/r#1") {
		t.Fatal(b)
	}
}
