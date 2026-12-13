// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package machine

import (
	"slices"
	"strconv"
	"strings"
)

// Issue is one issue as ReadPlan returns it, keyed by node ID.
type Issue struct {
	ID       string
	Type     string // Plan, Epic, Initiative, Feature, ...
	Closed   bool
	Children []string // sub-issue node IDs
}

// Plan is a Plan issue with its organization fields and direct "Related to" links.
type Plan struct {
	ID, Slug  string
	Priority  int
	WorkLimit int
	Lifecycle string // active, paused, shelved, proposed, done, removed
	Links     []string
}

// Read is the ReadPlan snapshot the machine needs.
type Read struct {
	Issues     map[string]Issue
	Plans      []Plan
	Goals      []Goal
	Milestones map[string][]string // plan slug to the issue node IDs in its marked milestones
}

// Result is one key result. A nil Current is unknown.
type Result struct {
	Baseline, Target float64
	Current          *float64
}

// Goal is one goal from the Initiative body. Plans lists the node IDs of the Plans that serve it.
type Goal struct {
	ID        string
	Rank      int
	Objective string
	Results   []Result
	Bounds    []string
	Plans     []string
}

// Members is one Plan's expanded membership: open members, and the closure set (closed issues directly linked or
// still inside a linked container's tree). Both are sorted node IDs.
type Members struct{ Open, Closure []string }

func container(t string) bool { return t == "Epic" || t == "Initiative" }

// Expand applies the membership decision to one Plan. A direct link counts the issue itself. An Epic or
// Initiative also counts every descendant, through closed branches too. Plan records are skipped and no further
// "Related to" link is followed. Each node ID counts once. An unknown reference is left out (T27 tracks it).
func Expand(r Read, p Plan) Members {
	seen := map[string]bool{}
	var m Members
	var walk func(id string, descend bool)
	walk = func(id string, descend bool) {
		is, ok := r.Issues[id]
		if seen[id] || !ok || is.Type == "Plan" {
			return
		}
		seen[id] = true
		if is.Closed {
			m.Closure = append(m.Closure, id)
		} else {
			m.Open = append(m.Open, id)
		}
		if descend {
			for _, c := range is.Children {
				walk(c, true) // inside a container every descendant counts
			}
		}
	}
	for _, id := range p.Links {
		walk(id, container(r.Issues[id].Type))
	}
	slices.Sort(m.Open)
	slices.Sort(m.Closure)
	return m
}

// Winner is the active Plan that ranks, claims and charges an open issue: the lowest priority number, then the
// lexical slug. It returns "" when no active Plan holds the issue open.
func Winner(plans []Plan, members map[string]Members, issue string) string {
	var best *Plan
	for i := range plans {
		p := &plans[i]
		if p.Lifecycle != "active" || !slices.Contains(members[p.ID].Open, issue) {
			continue
		}
		if best == nil || p.Priority < best.Priority || (p.Priority == best.Priority && p.Slug < best.Slug) {
			best = p
		}
	}
	if best == nil {
		return ""
	}
	return best.ID
}

// Saved is what the planner persists per Plan for its Decision: the open set and closure set, apart from milestone
// issues, the pending request key, a withdrawal awaiting confirmation, and the closure number.
type Saved struct {
	Open, Closure []string
	Scope         string // the Plan's scope digest at the last read
	Pending       string // key of the pending Decision request
	Withdrawing   string // key sent for withdrawal and not yet confirmed
	Number        int    // closure number; advances only on confirmed withdrawal
}

// Union is the Decision union: open members, the closure set, and milestone issues. A closed milestone issue counts
// only while it stays in the closure set, so a closed move out of the tree drops it though GitHub keeps the
// milestone. It also reports whether any issue in the union is open.
func Union(r Read, p Plan, m Members) (ids []string, open bool) {
	ids = append(slices.Clone(m.Open), m.Closure...)
	for _, id := range r.Milestones[p.Slug] {
		if !r.Issues[id].Closed || slices.Contains(m.Closure, id) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	for _, id := range ids {
		if !r.Issues[id].Closed {
			open = true
		}
	}
	return ids, open
}

// DecisionKey keys a Decision request by Plan, closure number and the sorted union IDs.
func DecisionKey(plan string, number int, union []string) string {
	return plan + "/" + strconv.Itoa(number) + "/" + strings.Join(union, ",")
}

// left reports whether an ID in prev is in none of the now sets.
func left(prev []string, now ...[]string) bool {
	for _, id := range prev {
		if !slices.ContainsFunc(now, func(s []string) bool { return slices.Contains(s, id) }) {
			return true
		}
	}
	return false
}

// DecisionStep compares a fresh read with the saved sets and returns the next saved state and the Decision
// change to request: a withdrawal of the pending key, or a new request. It withdraws when work reopens, when an
// issue leaves either saved set, or when the scope or union changes, even if the union IDs are the same. It
// creates no replacement until the withdrawal is confirmed (ConfirmWithdrawal).
func DecisionStep(prev Saved, plan, scope string, m Members, union []string, open bool) (next Saved, withdraw, create string) {
	next = prev
	next.Open, next.Closure, next.Scope = m.Open, m.Closure, scope
	if prev.Withdrawing != "" {
		return next, "", ""
	}
	if prev.Pending != "" {
		moved := left(prev.Open, m.Open, m.Closure) || left(prev.Closure, m.Closure)
		if open || moved || scope != prev.Scope || DecisionKey(plan, prev.Number, union) != prev.Pending {
			next.Withdrawing, next.Pending = prev.Pending, ""
			return next, prev.Pending, ""
		}
		return next, "", ""
	}
	if len(union) > 0 && !open {
		next.Pending = DecisionKey(plan, prev.Number, union)
		return next, "", next.Pending
	}
	return next, "", ""
}

// ConfirmWithdrawal settles a confirmed withdrawal and advances the closure number.
func ConfirmWithdrawal(s Saved) Saved {
	if s.Withdrawing != "" {
		s.Withdrawing = ""
		s.Number++
	}
	return s
}
