// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package ownership

import (
	"crypto/sha256"
	"encoding/binary"
)

type Owner string

const (
	Workflow Owner = "workflow"
	Loop     Owner = "loop"
)

type Record struct {
	Key     string
	Owner   Owner
	Version int
}

// Bucket reads the first 8 bytes of the SHA-256 digest as a uint64, modulo 100.
func Bucket(key string) int {
	d := sha256.Sum256([]byte(key))
	return int(binary.BigEndian.Uint64(d[:8]) % 100)
}
