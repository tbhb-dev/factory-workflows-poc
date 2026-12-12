// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package contracts

type Actor struct{ Type, ID string }

type Criterion struct{ Text, Check string }

type BuildInput struct {
	Version int
	Issue   Ref
}

type Undelivered struct{ Ref, State, Reason string }

type BuildResult struct {
	Version     int
	Delivered   map[string]string // PR to merge commit
	Undelivered []Undelivered
	Fault       string
}

type Attach struct {
	Version  int
	PR       Ref
	BuildID  string
	RunID    string
	Family   string // model family, or "unknown"
	Criteria []Criterion
}

type PREnd struct {
	Version int
	PR      Ref
	End     string // merged, closed, fault or handed_back
	Detail  string
}

type LinkPR struct {
	Version int
	PR      Ref
	Source  string
}

// Ref is a reference such as o/r#9. Contracts imports only the standard library, so it owns this type.
type Ref struct {
	Owner, Repo string
	N           int
}
