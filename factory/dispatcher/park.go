// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// ParkRecord is part C's park record. The subject would be parked.<consumer>.<delivery>.<rule>;
// without NATS the delivery ID stands in for the stream sequence.
type ParkRecord struct {
	Delivery string `json:"delivery"`
	Rule     string `json:"rule"`
	Kind     string `json:"kind"`
	Error    string `json:"error"`
}

// ParkStore is what a NATS-backed store would implement later.
type ParkStore interface {
	Has(delivery, rule string) bool
	Put(ParkRecord) error
}

type FileParks struct{ Dir string }

func (f FileParks) path(delivery, rule string) string {
	return filepath.Join(f.Dir, "parked."+filepath.Base(delivery)+"."+rule+".json")
}

func (f FileParks) Has(delivery, rule string) bool {
	_, err := os.Stat(f.path(delivery, rule))
	return err == nil
}

func (f FileParks) Put(r ParkRecord) error {
	if err := os.MkdirAll(f.Dir, 0o755); err != nil {
		return err
	}
	b, _ := json.Marshal(r)
	return os.WriteFile(f.path(r.Delivery, r.Rule), b, 0o644)
}
