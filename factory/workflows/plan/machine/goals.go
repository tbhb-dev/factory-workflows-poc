// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package machine

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"
)

// Mapping checks that each active Plan appears under exactly one goal (rule 12). It returns each Plan's goal and
// the faults, sorted: "missing:<plan>", "duplicate:<plan>" or "unknown:<id>" for a goal entry that names no Plan
// of the pool. Any fault raises F3 and stops ranking, sync and launch.
func Mapping(goals []Goal, plans []Plan) (goalOf map[string]string, faults []string) {
	goalOf = map[string]string{}
	count := map[string]int{}
	known := map[string]bool{}
	for _, p := range plans {
		known[p.ID] = true
	}
	for _, g := range goals {
		for _, id := range g.Plans {
			if !known[id] {
				faults = append(faults, "unknown:"+id)
				continue
			}
			count[id]++
			goalOf[id] = g.ID
		}
	}
	for _, p := range plans {
		if p.Lifecycle != "active" {
			continue
		}
		switch count[p.ID] {
		case 0:
			faults = append(faults, "missing:"+p.ID)
		case 1:
		default:
			faults = append(faults, "duplicate:"+p.ID)
		}
	}
	slices.Sort(faults)
	return goalOf, slices.Compact(faults)
}

// Hash is the brief hash for validation: the ordered goals with their objectives, ranks, result triples, bounds and
// Plan lists, then each Plan's node ID, slug, priority, work limit, lifecycle and sorted direct and expanded IDs.
func Hash(r Read, members map[string]Members) string {
	var b strings.Builder // no fmt: workflowcheck counts its reflection as non-deterministic
	q := func(ss ...string) {
		for _, x := range ss {
			b.WriteString(strconv.Quote(x) + " ")
		}
	}
	list := func(name string, ids []string) { q(name); q(ids...); b.WriteString(";") }
	num := func(f float64) string { return strconv.FormatFloat(f, 'g', -1, 64) }
	for _, g := range r.Goals {
		q("goal", g.ID, g.Objective, strconv.Itoa(g.Rank))
		for _, kr := range g.Results {
			cur := "unknown"
			if kr.Current != nil {
				cur = num(*kr.Current)
			}
			q("kr", num(kr.Baseline), cur, num(kr.Target))
		}
		list("bounds", g.Bounds)
		list("plans", g.Plans)
		b.WriteString("\n")
	}
	plans := slices.Clone(r.Plans)
	slices.SortFunc(plans, func(a, c Plan) int { return cmp.Compare(a.ID, c.ID) })
	for _, p := range plans {
		m := members[p.ID]
		q("plan", p.ID, p.Slug, strconv.Itoa(p.Priority), strconv.Itoa(p.WorkLimit), p.Lifecycle)
		list("direct", slices.Sorted(slices.Values(p.Links)))
		list("expanded", slices.Sorted(slices.Values(append(slices.Clone(m.Open), m.Closure...))))
		b.WriteString("\n")
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

// gap is the remaining fraction of one target from its baseline, clipped to [0, 1]. An unknown current value
// scores one. Equal endpoints score zero only when met.
func gap(kr Result) float64 {
	if kr.Current == nil {
		return 1
	}
	if kr.Baseline == kr.Target {
		if *kr.Current == kr.Target {
			return 0
		}
		return 1
	}
	return min(1, max(0, (kr.Target-*kr.Current)/(kr.Target-kr.Baseline)))
}

// Score is a goal's mean key result gap. A goal without results scores zero.
func Score(g Goal) float64 {
	if len(g.Results) == 0 {
		return 0
	}
	var sum float64
	for _, kr := range g.Results {
		sum += gap(kr)
	}
	return sum / float64(len(g.Results))
}

// Rank orders candidate issues for the brief. Each takes the goal of the Plan chosen for it under the membership
// decision. Order is largest mean gap, then goal rank, plan priority, slug, and node ID. Rank refuses (returns the
// faults) unless every active Plan maps to exactly one goal.
func Rank(r Read, members map[string]Members, candidates []string) ([]string, []string) {
	goalOf, faults := Mapping(r.Goals, r.Plans)
	if len(faults) > 0 {
		return nil, faults
	}
	goals := map[string]Goal{}
	for _, g := range r.Goals {
		goals[g.ID] = g
	}
	plans := map[string]Plan{}
	for _, p := range r.Plans {
		plans[p.ID] = p
	}
	type cand struct {
		id    string
		score float64
		g     Goal
		p     Plan
	}
	var cs []cand
	for _, id := range candidates {
		w := Winner(r.Plans, members, id)
		if w == "" {
			continue // not open in any active Plan
		}
		g := goals[goalOf[w]]
		cs = append(cs, cand{id, Score(g), g, plans[w]})
	}
	slices.SortStableFunc(cs, func(a, b cand) int {
		return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(a.g.Rank, b.g.Rank),
			cmp.Compare(a.p.Priority, b.p.Priority), cmp.Compare(a.p.Slug, b.p.Slug), cmp.Compare(a.id, b.id))
	})
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.id
	}
	return out, nil
}

// Capacity is ReadCapacity's answer: queued and running builds by issue node ID.
type Capacity struct {
	Free, Total     int
	Queued, Running []string
}

// Supply counts buildable work once per issue: open members of active Plans that are neither blocked nor
// running a build, together with queued builds.
func Supply(r Read, members map[string]Members, blocked []string, c Capacity) int {
	seen := map[string]bool{}
	n := 0
	add := func(id string) {
		if !seen[id] {
			seen[id] = true
			n++
		}
	}
	for _, id := range c.Queued {
		add(id)
	}
	for _, p := range r.Plans {
		if p.Lifecycle != "active" {
			continue
		}
		for _, id := range members[p.ID].Open {
			if !slices.Contains(blocked, id) && !slices.Contains(c.Running, id) {
				add(id)
			}
		}
	}
	return n
}
