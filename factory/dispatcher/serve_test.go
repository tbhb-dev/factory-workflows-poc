// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
)

type fakeRouter struct {
	got []Event
	err error
}

func (f *fakeRouter) Route(_ context.Context, e Event) error { f.got = append(f.got, e); return f.err }

func TestHandle(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	body := []byte(`{"action":"opened","number":7,"repository":{"full_name":"o/r"},"issue":{"number":7},"sender":{"login":"u"}}`)

	r := &fakeRouter{}
	if handle(context.Background(), r, log, "issues", "d1", body) || len(r.got) != 1 {
		t.Fatalf("routed: %+v", r.got)
	}
	if e := r.got[0]; e.Delivery != "d1" || e.Kind != "issues" || e.Action != "opened" || e.Sender != "u" || e.Fields["repository"] != "o/r" || e.Fields["number"] != "7" {
		t.Fatalf("event %+v", e)
	}

	r = &fakeRouter{err: errors.Join(ErrTransient)}
	if !handle(context.Background(), r, log, "issues", "d1", body) {
		t.Fatal("a transient outcome must be retried")
	}

	for name, c := range map[string]struct{ kind, delivery, body string }{
		"no kind": {"", "d", "{}"}, "no delivery": {"issues", "", "{}"}, "not json": {"issues", "d", "nope"},
	} {
		r = &fakeRouter{}
		if handle(context.Background(), r, log, c.kind, c.delivery, []byte(c.body)) || len(r.got) != 0 {
			t.Errorf("%s: should be dropped, not routed or retried", name)
		}
	}
}
