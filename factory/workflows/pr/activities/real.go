// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package activities

import (
	"context"
	"errors"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/github"
	ghclient "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/github/client"
)

// RealNames are the activities Real registers; the worker main skips the stubs of the same names.
// PostReview is new to the PoC: it posts the review run's verdict as a review through the reviews App.
var RealNames = []string{github.PostReviewName, github.EnqueuePRName}

// Real is the PR's real activities. Reviews is the reviews App's client: its login must not be the PR's author,
// or GitHub won't count its approval. GH is the spike App's, which opens and merges.
type Real struct {
	GH      *ghclient.Client
	Reviews *ghclient.Client
}

func (r *Real) PostReview(ctx context.Context, in github.ReviewInput) error {
	return r.Reviews.PostReview(ctx, in)
}

// EnqueuePR adds the PR to the merge queue at the judged head. A moved head isn't retried.
func (r *Real) EnqueuePR(ctx context.Context, in github.EnqueueInput) error {
	err := r.GH.EnqueuePR(ctx, in)
	if errors.Is(err, github.ErrHeadMoved) {
		return temporal.NewNonRetryableApplicationError(err.Error(), github.HeadMoved, nil)
	}
	return err
}

func (r *Real) Register(w worker.Registry) {
	w.RegisterActivityWithOptions(r.PostReview, activity.RegisterOptions{Name: github.PostReviewName})
	w.RegisterActivityWithOptions(r.EnqueuePR, activity.RegisterOptions{Name: github.EnqueuePRName})
}
