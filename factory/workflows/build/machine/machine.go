// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package machine

import (
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/machine"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/policy"
)

type (
	Stage  string
	Kind   string
	Effect string
)

type Event struct {
	Kind     Kind
	Decision *policy.Decision
}

type State struct{ Stage Stage }

// Table is empty until the rows are written.
var Table machine.Table[Stage, Kind, Effect]

// Apply is a stub; no transition logic yet.
func Apply(s State, e Event) (State, []Effect, error) { return s, nil, machine.ErrNoRow }
