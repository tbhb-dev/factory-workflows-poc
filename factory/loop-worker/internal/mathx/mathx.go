// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

// Package mathx holds small integer helpers.
package mathx

// Clamp returns v limited to the range [lo, hi]. If lo > hi the bounds are swapped.
func Clamp(v, lo, hi int) int {
	if lo > hi {
		lo, hi = hi, lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
