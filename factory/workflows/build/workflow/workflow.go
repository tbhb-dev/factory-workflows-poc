// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package workflow

import (
	"sync/atomic"

	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/build/activities"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/contracts"
)

// Starts counts the stub's executions, for the skeleton's acceptance test.
var Starts atomic.Int64

// Build is the skeleton's stub: no-op stages, a fixed result with an empty delivery. It launches no run
// and creates no GitHub object.
func Build(_ workflow.Context, _ contracts.BuildInput) (contracts.BuildResult, error) {
	Starts.Add(1)
	return contracts.BuildResult{Version: 1, Delivered: map[string]string{}}, nil
}

func Register(w worker.Registry, a *activities.Activities) {
	w.RegisterWorkflowWithOptions(Build, workflow.RegisterOptions{Name: "Build"})
	a.Register(w)
}
