// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/signals"
)

type Clause struct {
	Kind          []string `yaml:"kind"`
	Action        []string `yaml:"action"`
	NotAction     []string `yaml:"not_action"`
	IsPullRequest *bool    `yaml:"is_pull_request"`
	BuildKey      string   `yaml:"build_key"` // "set" or "empty"
}

type Rule struct {
	Name         string   `yaml:"name"`
	Live         bool     `yaml:"live"`
	Match        []Clause `yaml:"match"`
	Action       string   `yaml:"action"` // signal_with_start or signal
	WorkflowID   string   `yaml:"workflow_id"`
	WorkflowType string   `yaml:"workflow_type"`
	Reuse        string   `yaml:"reuse"`
	DropNotFound bool     `yaml:"drop_not_found"`
}

func LoadRules(b []byte) ([]Rule, error) {
	var f struct{ Rules []Rule }
	err := yaml.Unmarshal(b, &f)
	return f.Rules, err
}

type Event struct {
	Delivery, Kind, Action, Sender string
	Fields                         map[string]string
}

func (c Clause) matches(e Event) bool {
	has := func(l []string, v string) bool { return slices.Contains(l, v) }
	return has(c.Kind, e.Kind) &&
		(len(c.Action) == 0 || has(c.Action, e.Action)) &&
		!has(c.NotAction, e.Action) &&
		(c.IsPullRequest == nil || *c.IsPullRequest == (e.Fields["is_pull_request"] == "true")) &&
		(c.BuildKey == "" || (c.BuildKey == "set") == (e.Fields["build_key"] != ""))
}

func (r Rule) matches(e Event) bool {
	return slices.ContainsFunc(r.Match, func(c Clause) bool { return c.matches(e) })
}

var tmplRe = regexp.MustCompile(`\{\{\.(\w+)\}\}`)

// Expand fills a template from the routing fields. An empty field is an error.
func Expand(t string, f map[string]string) (string, error) {
	var missing string
	out := tmplRe.ReplaceAllStringFunc(t, func(m string) string {
		k := tmplRe.FindStringSubmatch(m)[1]
		if f[k] == "" && missing == "" {
			missing = k
		}
		return f[k]
	})
	if missing != "" {
		return "", fmt.Errorf("empty field %q", missing)
	}
	return out, nil
}

// Temporal outcomes the rule runner distinguishes. Anything else parks the rule.
var (
	ErrNotFound  = errors.New("workflow not found")
	ErrTransient = errors.New("transient temporal error")
)

type Dispatcher struct {
	Rules []Rule
	// TodoStatusID is the Status ID of Todo on the Work project. routing.md says only that the new status ID
	// "matches Todo", so the value is configuration, not a constant.
	TodoStatusID string
	Backend      signals.Backend
	Parks        ParkStore
	Log          *slog.Logger
}

// Route runs every matching rule. It returns an error only for a pending (transient) outcome,
// after which the caller redelivers the whole event.
func (d *Dispatcher) Route(ctx context.Context, e Event) error {
	if !d.mapStatus(&e) {
		return nil
	}
	var pending []error
	for _, r := range d.Rules {
		if !r.matches(e) {
			continue
		}
		if d.Parks.Has(e.Delivery, r.Name) {
			d.Log.Info("skip parked", "rule", r.Name, "delivery", e.Delivery)
			continue
		}
		id, err := Expand(r.WorkflowID, e.Fields)
		if err != nil {
			d.park(e, r, err)
			continue
		}
		if !r.Live {
			d.Log.Info("not live", "rule", r.Name, "workflow_id", id)
			continue
		}
		err = d.Backend.Send(ctx, signals.Request{
			Target: signals.Target{
				WorkflowID: id, WorkflowType: r.WorkflowType, Signal: "github_event",
				Payload: obj{"delivery": e.Delivery, "kind": e.Kind, "action": e.Action, "sender": e.Sender, "fields": e.Fields},
			},
			TaskQueue:      "workflows",
			RequestID:      e.Delivery + ":" + r.Name,
			StartIfAbsent:  r.Action == "signal_with_start",
			AllowDuplicate: r.Reuse == "allow_duplicate",
		})
		switch {
		case err == nil:
		case errors.Is(err, ErrNotFound) && r.DropNotFound:
			d.Log.Info("dropped, not found", "rule", r.Name, "workflow_id", id)
		case errors.Is(err, ErrTransient):
			pending = append(pending, fmt.Errorf("%s: %w", r.Name, err))
		default:
			d.park(e, r, err)
		}
	}
	return errors.Join(pending...)
}

func (d *Dispatcher) park(e Event, r Rule, err error) {
	d.Log.Warn("parked", "rule", r.Name, "delivery", e.Delivery, "err", err)
	if perr := d.Parks.Put(ParkRecord{Delivery: e.Delivery, Rule: r.Name, Kind: e.Kind, Error: err.Error()}); perr != nil {
		d.Log.Error("park write failed", "err", perr)
	}
}

// mapStatus is the routing map's two `status_changed` rows. A move to Todo goes on as the factory event
// issue_marked_todo, which it names in Fields["factory_event"]. Any other Status change is the drop own_output:
// only Todo requests work. It returns false for a drop.
func (d *Dispatcher) mapStatus(e *Event) bool {
	if e.Kind != "issues" || e.Action != "status_changed" {
		return true
	}
	// TodoStatusID is the native Status ID of Todo or its name: the event carries both.
	if d.TodoStatusID == "" || (e.Fields["status_id"] != d.TodoStatusID && !strings.EqualFold(e.Fields["status_name"], d.TodoStatusID)) {
		d.Log.Info("dropped", "reason", "own_output", "delivery", e.Delivery, "status_id", e.Fields["status_id"])
		return false
	}
	e.Fields["factory_event"] = "issue_marked_todo"
	return true
}
