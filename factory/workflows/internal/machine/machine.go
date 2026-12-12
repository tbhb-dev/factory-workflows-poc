// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package machine

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

type Row[S ~string, K ~string, E any] struct {
	ID      string
	From    []S // empty means any open stage
	Event   K
	Guard   string
	To      S // empty means stay
	Effects []E
	Reqs    []string
}

type Table[S ~string, K ~string, E any] struct {
	Rows   []Row[S, K, E]
	Ignore map[K][]S
}

var ErrNoRow = errors.New("machine: no row accepts the event")

func (t Table[S, K, E]) Candidates(stage S, kind K) []Row[S, K, E] {
	var out []Row[S, K, E]
	for _, r := range t.Rows {
		if r.Event == kind && (len(r.From) == 0 || slices.Contains(r.From, stage)) {
			out = append(out, r)
		}
	}
	return out
}

func (t Table[S, K, E]) Ignored(stage S, kind K) bool {
	return slices.Contains(t.Ignore[kind], stage)
}

// CheckTotal fails when a (stage, kind) pair has neither a row nor an ignore entry.
func CheckTotal[S ~string, K ~string, E any](t Table[S, K, E], stages []S, kinds []K) error {
	for _, s := range stages {
		for _, k := range kinds {
			if len(t.Candidates(s, k)) == 0 && !t.Ignored(s, k) {
				return fmt.Errorf("machine: no row or ignore for stage %q, event %q", s, k)
			}
		}
	}
	return nil
}

func Mermaid[S ~string, K ~string, E any](t Table[S, K, E]) string {
	var b strings.Builder
	b.WriteString("stateDiagram-v2\n")
	for _, r := range t.Rows {
		to := string(r.To)
		for _, f := range r.From {
			if to == "" {
				to = string(f)
			}
			fmt.Fprintf(&b, "    %s --> %s: %s\n", f, to, r.Event)
		}
	}
	return b.String()
}
