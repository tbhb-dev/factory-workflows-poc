// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package telemetry

import "testing"

func TestLocalEndpoint(t *testing.T) {
	for ep, want := range map[string]bool{
		"http://127.0.0.1:4318":          true,
		"http://localhost:4318":          true,
		"http://otelcol:4318":            true,
		"http://localhost.example.com":   false,
		"http://x.example/?127.0.0.1":    false,
		"https://evil.example/localhost": false,
		"://bad":                         false,
	} {
		if got := localEndpoint(ep); got != want {
			t.Errorf("localEndpoint(%q) = %v, want %v", ep, got, want)
		}
	}
}
