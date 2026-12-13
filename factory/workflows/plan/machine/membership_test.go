// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package machine

import (
	"slices"
	"strings"
	"testing"
)

// pool builds a read: Plans A (priority 1, slug "b") and B (priority 1, slug "a") under goals G1 and G2.
func pool(issues ...Issue) Read {
	r := Read{Issues: map[string]Issue{}, Milestones: map[string][]string{}}
	for _, is := range issues {
		r.Issues[is.ID] = is
	}
	r.Plans = []Plan{
		{ID: "A", Slug: "b", Priority: 1, Lifecycle: "active"},
		{ID: "B", Slug: "a", Priority: 1, Lifecycle: "active"},
	}
	r.Goals = []Goal{{ID: "G1", Rank: 1, Plans: []string{"A"}}, {ID: "G2", Rank: 2, Plans: []string{"B"}}}
	return r
}

func expandAll(r Read) map[string]Members {
	m := map[string]Members{}
	for _, p := range r.Plans {
		m[p.ID] = Expand(r, p)
	}
	return m
}

func TestPlanR16SharedDescendant(t *testing.T) {
	r := pool(
		Issue{ID: "E", Type: "Epic", Closed: true, Children: []string{"F", "X"}}, // a closed branch still yields open work
		Issue{ID: "F", Type: "Feature", Children: []string{"S"}},
		Issue{ID: "S", Type: "Task"},
		Issue{ID: "X", Type: "Task", Closed: true},
		Issue{ID: "P", Type: "Plan"}, // a Plan record in the tree is skipped
		Issue{ID: "K", Type: "Feature", Children: []string{"Z"}},
		Issue{ID: "Z", Type: "Task"},
	)
	r.Issues["E"] = Issue{ID: "E", Type: "Epic", Closed: true, Children: []string{"F", "X", "P"}}
	r.Plans[0].Links = []string{"E", "F", "K"} // F is direct and inherited: counted once
	r.Plans[1].Links = []string{"F"}
	m := expandAll(r)
	if got := m["A"]; !slices.Equal(got.Open, []string{"F", "K", "S"}) || !slices.Equal(got.Closure, []string{"E", "X"}) {
		t.Fatalf("A = %+v", got) // a non-container link (K) doesn't take its sub-issue Z; F's S comes via E
	}
	if len(m["A"].Open)+len(m["A"].Closure) <= len(r.Plans[0].Links) {
		t.Errorf("expected more members than direct links")
	}
	if w := Winner(r.Plans, m, "F"); w != "B" { // equal priority: lexical slug "a" wins
		t.Errorf("winner of F = %s, want B", w)
	}
	r.Plans[0].Priority = 0
	if w := Winner(r.Plans, m, "F"); w != "A" {
		t.Errorf("winner of F = %s, want A by priority", w)
	}
	// An addition under the linked Epic shows on the next read with no link write.
	r.Issues["E"] = Issue{ID: "E", Type: "Epic", Closed: true, Children: []string{"F", "X", "N"}}
	r.Issues["N"] = Issue{ID: "N", Type: "Task"}
	if got := Expand(r, r.Plans[0]); !slices.Contains(got.Open, "N") {
		t.Errorf("added descendant missing: %+v", got)
	}
}

// closure runs one read through both Plans' Decision steps and returns the withdrawals and creations.
type closure struct {
	r     Read
	saved map[string]Saved
}

func (c *closure) step(t *testing.T) (withdrawn, created []string) {
	t.Helper()
	for _, p := range c.r.Plans {
		m := Expand(c.r, p)
		u, open := Union(c.r, p, m)
		next, w, cr := DecisionStep(c.saved[p.ID], p.ID, "s1", m, u, open)
		c.saved[p.ID] = next
		if w != "" {
			withdrawn = append(withdrawn, p.ID)
		}
		if cr != "" {
			created = append(created, cr)
		}
	}
	return withdrawn, created
}

func (c *closure) confirm() {
	for id, s := range c.saved {
		c.saved[id] = ConfirmWithdrawal(s)
	}
}

// sharedChild: child c inherited by A (through Epic EA) and B (through Epic EB, closed first). B's milestone is empty.
func sharedChild() *closure {
	r := pool(
		Issue{ID: "EA", Type: "Epic", Closed: true, Children: []string{"c"}},
		Issue{ID: "EB", Type: "Epic", Closed: true, Children: []string{"c"}},
		Issue{ID: "c", Type: "Task", Closed: true},
	)
	r.Plans[0].Links, r.Plans[1].Links = []string{"EA"}, []string{"EB"}
	r.Milestones["b"] = []string{"c"} // A's milestone holds c
	return &closure{r: r, saved: map[string]Saved{}}
}

func TestPlanR5SharedChildClosure(t *testing.T) {
	t.Run("both_keys_hold_the_child", func(t *testing.T) {
		c := sharedChild()
		_, created := c.step(t)
		if len(created) != 2 || !strings.Contains(created[0], "c") || !strings.Contains(created[1], "c") {
			t.Fatalf("created = %v", created)
		}
	})
	t.Run("reopen_withdraws_both", func(t *testing.T) {
		c := sharedChild()
		c.step(t)
		c.r.Issues["c"] = Issue{ID: "c", Type: "Task"}
		if w, _ := c.step(t); len(w) != 2 {
			t.Fatalf("withdrawn = %v", w)
		}
	})
	t.Run("open_move_withdraws_both", func(t *testing.T) {
		c := sharedChild()
		c.step(t)
		c.r.Issues["c"] = Issue{ID: "c", Type: "Task"}
		c.r.Issues["EA"] = Issue{ID: "EA", Type: "Epic", Closed: true}
		c.r.Issues["EB"] = Issue{ID: "EB", Type: "Epic", Closed: true}
		if w, _ := c.step(t); len(w) != 2 {
			t.Fatalf("withdrawn = %v", w)
		}
	})
	t.Run("closed_move_keeping_A_milestone_then_next_read", func(t *testing.T) {
		c := sharedChild()
		c.step(t)
		c.r.Issues["EA"] = Issue{ID: "EA", Type: "Epic", Closed: true}
		c.r.Issues["EB"] = Issue{ID: "EB", Type: "Epic", Closed: true}
		if w, cr := c.step(t); len(w) != 2 || len(cr) != 0 {
			t.Fatalf("withdrawn %v created %v: both withdraw and nothing replaces before confirmation", w, cr)
		}
		c.confirm()
		w, created := c.step(t)
		if len(w) != 0 || len(created) != 2 {
			t.Fatalf("next read: withdrawn %v created %v", w, created)
		}
		for _, k := range created {
			if strings.Contains(k, "c") {
				t.Errorf("replacement %q still holds the moved child", k)
			}
		}
		if w, cr := c.step(t); len(w) != 0 || len(cr) != 0 {
			t.Errorf("third read: withdrawn %v created %v", w, cr)
		}
		// A post-loss rebuild from the full tree gives the same union.
		u, _ := Union(c.r, c.r.Plans[0], Expand(c.r, c.r.Plans[0]))
		if !strings.HasSuffix(c.saved["A"].Pending, strings.Join(u, ",")) {
			t.Errorf("rebuilt union %v differs from %q", u, c.saved["A"].Pending)
		}
	})
}

func TestPlanR5CloseReopenClose(t *testing.T) {
	r := pool(Issue{ID: "x", Type: "Task", Closed: true})
	r.Plans = r.Plans[:1]
	r.Plans[0].Links = []string{"x"}
	c := &closure{r: r, saved: map[string]Saved{}}
	if _, cr := c.step(t); len(cr) != 1 || !strings.HasPrefix(cr[0], "A/0/") {
		t.Fatalf("first close: %v", cr)
	}
	if w, cr := c.step(t); len(w)+len(cr) != 0 {
		t.Fatalf("clean read changed: %v %v", w, cr)
	}
	c.r.Issues["x"] = Issue{ID: "x", Type: "Task"}
	if w, _ := c.step(t); len(w) != 1 {
		t.Fatalf("reopen did not withdraw")
	}
	c.confirm()
	c.r.Issues["x"] = Issue{ID: "x", Type: "Task", Closed: true}
	if _, cr := c.step(t); len(cr) != 1 || !strings.HasPrefix(cr[0], "A/1/") {
		t.Fatalf("second close keys a new closure number: %v", cr)
	}
	// A scope change with the same union also withdraws.
	p := r.Plans[0]
	m := Expand(c.r, p)
	u, open := Union(c.r, p, m)
	if _, w, _ := DecisionStep(c.saved["A"], "A", "s2", m, u, open); w == "" {
		t.Errorf("scope change did not withdraw")
	}
}
