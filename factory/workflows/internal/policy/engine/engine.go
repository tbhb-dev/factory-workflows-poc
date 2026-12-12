// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package engine

import (
	"context"
	"errors"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/policy"
)

// Engine is a stub; cedar-go is not wired in yet.
type Engine struct{}

var _ policy.Decider = (*Engine)(nil)

func (*Engine) Decide(context.Context, policy.Request) (policy.Decision, error) {
	return policy.Decision{}, errors.New("engine: not implemented")
}
