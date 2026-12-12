// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package ids

import (
	"fmt"
	"strconv"
	"strings"
)

func Issue(owner, repo string, n int) string { return fmt.Sprintf("issue/%s/%s/%d", owner, repo, n) }
func Build(owner, repo string, issue, k int) string {
	return fmt.Sprintf("build/%s/%s/%d/%d", owner, repo, issue, k)
}
func PR(owner, repo string, n int) string { return fmt.Sprintf("pr/%s/%s/%d", owner, repo, n) }

// BuildBranch is "agent/build/<issue>/<k>" or "agent/build/<issue>/<k>/<part>".
func BuildBranch(issue, k int, part string) string {
	if part == "" {
		return fmt.Sprintf("agent/build/%d/%d", issue, k)
	}
	return fmt.Sprintf("agent/build/%d/%d/%s", issue, k, part)
}

// ParseBuildBranch accepts only the two shapes above, with positive decimal numbers.
func ParseBuildBranch(ref string) (issue, k int, part string, ok bool) {
	rest, found := strings.CutPrefix(ref, "agent/build/")
	if !found {
		return 0, 0, "", false
	}
	f := strings.Split(rest, "/")
	if len(f) < 2 || len(f) > 3 {
		return 0, 0, "", false
	}
	issue, e1 := strconv.Atoi(f[0])
	k, e2 := strconv.Atoi(f[1])
	if e1 != nil || e2 != nil || issue <= 0 || k <= 0 || f[0][0] == '+' || f[1][0] == '+' {
		return 0, 0, "", false
	}
	if len(f) == 3 {
		if f[2] == "" {
			return 0, 0, "", false
		}
		part = f[2]
	}
	return issue, k, part, true
}
