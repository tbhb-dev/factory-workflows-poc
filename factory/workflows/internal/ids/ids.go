// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package ids

import (
	"fmt"
	"strings"
)

func Issue(owner, repo string, n int) string { return fmt.Sprintf("issue/%s/%s/%d", owner, repo, n) }
func Build(owner, repo string, issue, k int) string {
	return fmt.Sprintf("build/%s/%s/%d/%d", owner, repo, issue, k)
}
func PR(owner, repo string, n int) string { return fmt.Sprintf("pr/%s/%s/%d", owner, repo, n) }

// BuildBranch is "build/<issue>-<k>-<part>"; the branch shape is an assumption.
func BuildBranch(issue, k int, part string) string {
	return fmt.Sprintf("build/%d-%d-%s", issue, k, part)
}

func ParseBuildBranch(ref string) (issue, k int, part string, ok bool) {
	rest, found := strings.CutPrefix(ref, "build/")
	if !found {
		return 0, 0, "", false
	}
	n, err := fmt.Sscanf(rest, "%d-%d-%s", &issue, &k, &part)
	return issue, k, part, err == nil && n == 3
}
