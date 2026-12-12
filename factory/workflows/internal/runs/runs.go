// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package runs

import "context"

const (
	LaunchRunName      = "LaunchRun"
	AwaitRunName       = "AwaitRun"
	CheckRunOutputName = "CheckRunOutput"
)

type Request struct{ Prompt string }
type Launched struct{ ID string }
type Record struct{ ID, Outcome string }
type Profile struct{ Name string }

// Output has State "met", "unmet" or "broken".
type Output struct{ State, Evidence string }

type Runner interface {
	LaunchRun(ctx context.Context, r Request) (Launched, error)
	AwaitRun(ctx context.Context, l Launched) (Record, error)
	CheckRunOutput(ctx context.Context, r Record, p Profile) (Output, error)
}
