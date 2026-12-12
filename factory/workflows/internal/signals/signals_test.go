// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package signals

import (
	"context"
	"testing"
)

type rec struct{ got []Request }

func (r *rec) Send(_ context.Context, q Request) error { r.got = append(r.got, q); return nil }

func TestSignalWithStartKey(t *testing.T) {
	r := &rec{}
	Default = r
	err := SignalWithStart(context.Background(), Target{WorkflowID: "pr/o/r/1", WorkflowType: "PR", Signal: LinkPR, SenderID: "build/o/r/7/1", SenderSeq: 4})
	if err != nil || len(r.got) != 1 {
		t.Fatal(err, r.got)
	}
	g := r.got[0]
	if g.RequestID != "build/o/r/7/1|pr/o/r/1|4" || g.TaskQueue != "workflows" || !g.StartIfAbsent || !g.AllowDuplicate {
		t.Fatalf("%+v", g)
	}
}
