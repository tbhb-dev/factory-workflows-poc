// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package activities

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/github"
	ghclient "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/github/client"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/runs"
	runclient "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/runs/client"
)

// RealNames are the activities Real registers. LaunchRun, AwaitRun and CheckRunOutput are shared with the issue
// and the PR, whose stubs the worker main skips; OpenPR is the build's (build/activities.md leaves the PR's
// opening to the author run, which the local launcher can't do, so the activity opens it).
var RealNames = []string{runs.LaunchRunName, runs.AwaitRunName, runs.CheckRunOutputName, github.OpenPRName}

// Real is the build's real activities: runs through the local launcher, and the PR through the GitHub App.
type Real struct {
	Runs *runclient.Local
	GH   *ghclient.Client
	// Poll is how often AwaitRun looks at the run and heartbeats; default 10 s.
	Poll time.Duration
}

// CheckInput is the input of CheckRunOutput.
type CheckInput struct {
	Record  runs.Record
	Profile runs.Profile
}

func (r *Real) LaunchRun(ctx context.Context, in runs.Request) (runs.Launched, error) {
	l, err := r.Runs.LaunchRun(ctx, in)
	if err != nil {
		return l, temporal.NewNonRetryableApplicationError(err.Error(), "launch_refused", nil)
	}
	return l, nil
}

// AwaitRun waits for the run's end and heartbeats while it does.
func (r *Real) AwaitRun(ctx context.Context, l runs.Launched) (runs.Record, error) {
	d := r.Poll
	if d <= 0 {
		d = 10 * time.Second
	}
	for {
		rec, done, err := r.Runs.Poll(ctx, l.ID)
		if err != nil {
			return runs.Record{}, err
		}
		if done {
			return rec, nil
		}
		activity.RecordHeartbeat(ctx, l.ID)
		select {
		case <-ctx.Done():
			return runs.Record{}, ctx.Err()
		case <-time.After(d):
		}
	}
}

// CheckRunOutput checks a record against its profile. A build run must have pushed its branch. A review run
// must have ended with a verdict. A run that crashed or timed out is broken.
func (r *Real) CheckRunOutput(_ context.Context, in CheckInput) (runs.Output, error) {
	rec := in.Record
	switch {
	case rec.ExitCode != "0":
		return runs.Output{State: "broken", Evidence: "exit code " + rec.ExitCode + "\n" + rec.Tail}, nil
	case in.Profile.Name == runs.ProfileBuild && !rec.Pushed:
		return runs.Output{State: "unmet", Evidence: "the run's branch was not pushed\n" + rec.Tail}, nil
	case in.Profile.Name == runs.ProfileReview && rec.Verdict == "":
		return runs.Output{State: "unmet", Evidence: "the review has no VERDICT line\n" + rec.Tail}, nil
	}
	return runs.Output{State: "met", Evidence: rec.Verdict}, nil
}

func (r *Real) OpenPR(ctx context.Context, in github.OpenPRInput) (github.PRRef, error) {
	if strings.TrimSpace(in.Branch) == "" {
		return github.PRRef{}, errors.New("build: no branch to open a PR for")
	}
	ref, err := r.GH.OpenPR(ctx, in)
	if err != nil {
		return ref, fmt.Errorf("open PR: %w", err)
	}
	return ref, nil
}

// Register registers the real activities on w. The caller skips the stubs of the same names.
func (r *Real) Register(w worker.Registry) {
	reg := func(name string, fn any) { w.RegisterActivityWithOptions(fn, activity.RegisterOptions{Name: name}) }
	reg(runs.LaunchRunName, r.LaunchRun)
	reg(runs.AwaitRunName, r.AwaitRun)
	reg(runs.CheckRunOutputName, r.CheckRunOutput)
	reg(github.OpenPRName, r.OpenPR)
}
