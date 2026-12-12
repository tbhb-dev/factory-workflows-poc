// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package runs

import "context"

const (
	LaunchRunName      = "LaunchRun"
	AwaitRunName       = "AwaitRun"
	CheckRunOutputName = "CheckRunOutput"
)

// Profiles a run can have.
const (
	ProfileBuild  = "build"
	ProfileReview = "review"
)

// Request is one launch. Name is the idempotency key: the same name never launches twice. A build run starts
// a new Branch from main and publishes it. A review run is a read-only look at Ref, a branch.
type Request struct{ Name, Profile, Branch, Ref, Prompt string }
type Launched struct{ ID string }

// Record is a run's end. Pushed says the build's branch reached origin; Verdict (GO or BLOCK) is the review's
// last VERDICT line; Tail is the end of the log, for the evidence.
type Record struct {
	ID, Outcome string
	ExitCode    string
	Pushed      bool
	Verdict     string
	Tail        string
}
type Profile struct{ Name string }

// Output has State "met", "unmet" or "broken".
type Output struct{ State, Evidence string }

type Runner interface {
	LaunchRun(ctx context.Context, r Request) (Launched, error)
	AwaitRun(ctx context.Context, l Launched) (Record, error)
	CheckRunOutput(ctx context.Context, r Record, p Profile) (Output, error)
}
