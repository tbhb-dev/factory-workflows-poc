// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package machine

import (
	"slices"
	"testing"
)

// TestPlanR16SharedDescendantSupply: one slot per issue across queued builds and members.
func TestPlanR16SharedDescendantSupply(t *testing.T) {
	r := pool(Issue{ID: "F", Type: "Feature"}, Issue{ID: "S", Type: "Task"}, Issue{ID: "K", Type: "Task"})
	r.Plans[0].Links, r.Plans[1].Links = []string{"F", "S", "K"}, []string{"F"}
	m := expandAll(r)
	c := Capacity{Queued: []string{"F", "Q"}, Running: []string{"S"}}
	if n := Supply(r, m, []string{"K"}, c); n != 2 { // F once across queue and members, Q; S running, K blocked
		t.Errorf("supply = %d, want 2", n)
	}
}

func TestPlanR16GoalReassigned(t *testing.T) {
	cur := func(v float64) *float64 { return &v }
	r := pool(Issue{ID: "a1", Type: "Task"}, Issue{ID: "b1", Type: "Task"})
	r.Plans[0].Links, r.Plans[1].Links = []string{"a1"}, []string{"b1"}
	r.Goals = []Goal{
		{ID: "G1", Rank: 1, Plans: []string{"A"}, Results: []Result{{Baseline: 0, Target: 10, Current: cur(9)}}},
		{ID: "G2", Rank: 2, Plans: []string{"B"}, Results: []Result{{Baseline: 0, Target: 10, Current: nil}}},
	}
	m := expandAll(r)
	h1 := Hash(r, m)
	order, faults := Rank(r, m, []string{"a1", "b1"})
	if len(faults) > 0 || !slices.Equal(order, []string{"b1", "a1"}) { // unknown current scores one
		t.Fatalf("order %v faults %v", order, faults)
	}
	// A moves to G2 with unchanged membership: new hash, new order (equal gaps, then goal rank 2 for both, then
	// priority, then slug "a" for B).
	r.Goals[0].Plans, r.Goals[1].Plans = nil, []string{"B", "A"}
	if h2 := Hash(r, m); h2 == h1 {
		t.Errorf("hash unchanged after reassignment")
	}
	if order, _ = Rank(r, m, []string{"a1", "b1"}); !slices.Equal(order, []string{"b1", "a1"}) {
		t.Errorf("order after move = %v", order)
	}
	r.Goals[1].Results[0].Current = cur(10)
	r.Goals[0].Results = []Result{{Baseline: 0, Target: 10, Current: cur(0)}}
	r.Goals[0].Plans, r.Goals[1].Plans = []string{"A"}, []string{"B"}
	if order, _ = Rank(r, m, []string{"b1", "a1"}); !slices.Equal(order, []string{"a1", "b1"}) {
		t.Errorf("order by gap = %v", order)
	}
	// A missing, duplicate or unknown mapping stops ranking.
	for name, plans := range map[string][2][]string{
		"missing:A":   {nil, {"B"}},
		"duplicate:A": {{"A"}, {"A", "B"}},
		"unknown:Q":   {{"A", "Q"}, {"B"}},
	} {
		r.Goals[0].Plans, r.Goals[1].Plans = plans[0], plans[1]
		if order, faults := Rank(r, m, []string{"a1"}); order != nil || !slices.Contains(faults, name) {
			t.Errorf("%s: order %v faults %v", name, order, faults)
		}
	}
}

func TestPlanR16Score(t *testing.T) {
	v := func(f float64) *float64 { return &f }
	for _, c := range []struct {
		kr   Result
		want float64
	}{
		{Result{0, 10, v(5)}, 0.5}, {Result{0, 10, v(12)}, 0}, {Result{0, 10, v(-3)}, 1},
		{Result{5, 5, v(5)}, 0}, {Result{5, 5, v(4)}, 1}, {Result{0, 10, nil}, 1},
	} {
		if g := gap(c.kr); g != c.want {
			t.Errorf("gap(%+v) = %v, want %v", c.kr, g, c.want)
		}
	}
	if Score(Goal{}) != 0 {
		t.Errorf("a goal without results scores zero")
	}
}
