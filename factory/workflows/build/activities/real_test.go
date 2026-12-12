// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package activities

import (
	"context"
	"testing"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/runs"
)

func TestCheckRunOutput(t *testing.T) {
	r := &Real{}
	build, review := runs.Profile{Name: runs.ProfileBuild}, runs.Profile{Name: runs.ProfileReview}
	for name, c := range map[string]struct {
		rec  runs.Record
		prof runs.Profile
		want string
	}{
		"build_pushed":      {runs.Record{ExitCode: "0", Pushed: true}, build, "met"},
		"build_not_pushed":  {runs.Record{ExitCode: "0"}, build, "unmet"},
		"build_crashed":     {runs.Record{ExitCode: "137", Pushed: true}, build, "broken"},
		"review_go":         {runs.Record{ExitCode: "0", Verdict: "GO"}, review, "met"},
		"review_block":      {runs.Record{ExitCode: "0", Verdict: "BLOCK"}, review, "met"},
		"review_no_verdict": {runs.Record{ExitCode: "0"}, review, "unmet"},
		"review_timed_out":  {runs.Record{ExitCode: "124", Verdict: "GO"}, review, "broken"},
	} {
		got, err := r.CheckRunOutput(context.Background(), CheckInput{Record: c.rec, Profile: c.prof})
		if err != nil || got.State != c.want {
			t.Errorf("%s: %+v, %v; want %s", name, got, err, c.want)
		}
	}
}
