// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package mode

type Mode string

const (
	Skeleton Mode = "skeleton"
	Live     Mode = "live"
)

// FromNamespace: assumption, a namespace ending in "-live" is Live, anything else Skeleton.
func FromNamespace(ns string) Mode {
	if len(ns) >= 5 && ns[len(ns)-5:] == "-live" {
		return Live
	}
	return Skeleton
}
