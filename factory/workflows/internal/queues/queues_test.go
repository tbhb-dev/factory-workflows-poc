// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package queues

import "testing"

func TestNames(t *testing.T) {
	got := []string{Workflows, WorkflowsAPI, WorkflowsGitHub, WorkflowsRuns, WorkflowsChecks, WorkflowsPolicy, WorkflowsStart, WorkflowsEvents}
	want := []string{"workflows", "workflows-api", "workflows-github", "workflows-runs", "workflows-checks", "workflows-policy", "workflows-start", "workflows-events"}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("queue %d = %q, want %q", i, got[i], want[i])
		}
	}
}
