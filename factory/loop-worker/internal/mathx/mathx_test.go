// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package mathx

import "testing"

func TestClamp(t *testing.T) {
	tests := []struct {
		name         string
		v, lo, hi, w int
	}{
		{"below", -5, 0, 10, 0},
		{"inside", 5, 0, 10, 5},
		{"above", 15, 0, 10, 10},
		{"swapped bounds below", -5, 10, 0, 0},
		{"swapped bounds inside", 5, 10, 0, 5},
		{"swapped bounds above", 15, 10, 0, 10},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Clamp(tt.v, tt.lo, tt.hi); got != tt.w {
				t.Errorf("Clamp(%d, %d, %d) = %d, want %d", tt.v, tt.lo, tt.hi, got, tt.w)
			}
		})
	}
}
