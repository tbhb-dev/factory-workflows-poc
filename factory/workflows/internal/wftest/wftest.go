// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package wftest

import "testing"

// Env is a stub for the workflow test environment.
type Env struct{ T *testing.T }

func NewEnv(t *testing.T) *Env { return &Env{T: t} }
