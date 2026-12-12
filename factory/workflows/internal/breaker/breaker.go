// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package breaker

type Result struct {
	OK    bool
	Class string
}

// WorkflowID is breaker/<name>.
func WorkflowID(name string) string { return "breaker/" + name }
