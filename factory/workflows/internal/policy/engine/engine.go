// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/cedar-policy/cedar-go"
	"github.com/cedar-policy/cedar-go/types"
	expast "github.com/cedar-policy/cedar-go/x/exp/ast"
	"github.com/cedar-policy/cedar-go/x/exp/schema"
	"github.com/cedar-policy/cedar-go/x/exp/schema/validate"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/policy"
	policydata "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/policy"
)

const ns = "Factory::"

// Engine decides requests against the embedded policy set.
type Engine struct {
	ps    *cedar.PolicySet
	val   *validate.Validator
	roles map[string][]string // role to logins
	rev   string
}

var _ policy.Decider = (*Engine)(nil)

// New loads the embedded folder and checks every policy against the schema in strict mode. Any error is fatal to
// the worker.
func New() (*Engine, error) { return NewFromFS(policydata.FS) }

func NewFromFS(fsys fs.FS) (*Engine, error) {
	h := sha256.New()
	read := func(name string) ([]byte, error) {
		b, err := fs.ReadFile(fsys, name)
		if err == nil {
			h.Write([]byte(name))
			h.Write(b)
		}
		return b, err
	}
	sb, err := read("factory.cedarschema")
	if err != nil {
		return nil, err
	}
	var sc schema.Schema
	if err := sc.UnmarshalCedar(sb); err != nil {
		return nil, fmt.Errorf("engine: schema: %w", err)
	}
	rs, err := sc.Resolve()
	if err != nil {
		return nil, fmt.Errorf("engine: schema: %w", err)
	}
	e := &Engine{ps: cedar.NewPolicySet(), val: validate.New(rs, validate.WithStrict()), roles: map[string][]string{}}
	files, err := fs.Glob(fsys, "*.cedar")
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		b, err := read(f)
		if err != nil {
			return nil, err
		}
		set, err := cedar.NewPolicySetFromBytes(f, b)
		if err != nil {
			return nil, fmt.Errorf("engine: %w", err)
		}
		for _, p := range set.All() {
			id := p.Annotations()["id"]
			if id == "" {
				return nil, fmt.Errorf("engine: %s: policy without @id", f)
			}
			if err := e.val.Policy(string(id), (*expast.Policy)(p.AST())); err != nil {
				return nil, fmt.Errorf("engine: policy %s: %w", id, err)
			}
			if !e.ps.Add(cedar.PolicyID(id), p) {
				return nil, fmt.Errorf("engine: duplicate @id %s", id)
			}
		}
	}
	rb, err := read("roles.json")
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(rb, &e.roles); err != nil {
		return nil, fmt.Errorf("engine: roles.json: %w", err)
	}
	e.rev = hex.EncodeToString(h.Sum(nil))[:12]
	return e, nil
}

// Validate checks a request against the schema, as the test of each context struct does.
func (e *Engine) Validate(r policy.Request) error {
	req, _, _, err := e.build(r, nil)
	if err != nil {
		return err
	}
	return e.val.Request(req)
}

func (e *Engine) rolesOf(login string) []string {
	var out []string
	for role, logins := range e.roles {
		if slices.Contains(logins, login) {
			out = append(out, role)
		}
	}
	sort.Strings(out)
	return out
}

func uid(typ, id string) types.EntityUID {
	return types.NewEntityUID(types.EntityType(ns+typ), types.String(id))
}

// build turns a request into a Cedar request and its entities, with approvals as the context's role set.
func (e *Engine) build(r policy.Request, approvals []string) (cedar.Request, types.EntityMap, []string, error) {
	var ctx map[string]any
	if r.Context != nil {
		b, err := json.Marshal(r.Context)
		if err != nil {
			return cedar.Request{}, nil, nil, err
		}
		if err := json.Unmarshal(b, &ctx); err != nil {
			return cedar.Request{}, nil, nil, err
		}
	}
	if ctx == nil {
		ctx = map[string]any{}
	}
	var classes []string
	if len(r.Changed) > 0 || hasPRFacts(ctx) {
		classes = Classify(r.Changed)
		if pr, ok := ctx["pr"].(map[string]any); ok {
			pr["path_classes"] = classes
		}
	}
	ctx["approvals"] = approvals
	emptySets(ctx)
	cb, _ := json.Marshal(ctx)
	var rec types.Record
	if err := rec.UnmarshalJSON(cb); err != nil {
		return cedar.Request{}, nil, nil, fmt.Errorf("engine: context: %w", err)
	}
	ents := types.EntityMap{}
	add := func(ref policy.Ref, parents ...types.EntityUID) error {
		u := uid(ref.Type, ref.ID)
		attrs := types.NewRecord(nil)
		if a := r.Attrs[ref]; a != nil {
			b, _ := json.Marshal(a)
			if err := attrs.UnmarshalJSON(b); err != nil {
				return fmt.Errorf("engine: attributes of %v: %w", ref, err)
			}
		}
		ents[u] = types.Entity{UID: u, Parents: types.NewEntityUIDSet(parents...), Attributes: attrs}
		return nil
	}
	var pp []types.EntityUID
	if r.Principal.Type == "Person" {
		for _, role := range e.rolesOf(r.Principal.ID) {
			pp = append(pp, uid("Role", role))
			ents[uid("Role", role)] = types.Entity{UID: uid("Role", role), Attributes: types.NewRecord(nil)}
		}
	}
	if err := add(r.Principal, pp...); err != nil {
		return cedar.Request{}, nil, nil, err
	}
	var rp []types.EntityUID
	if repo, _, ok := strings.Cut(r.Resource.ID, "#"); ok {
		rp = append(rp, uid("Repo", repo))
		ents[uid("Repo", repo)] = types.Entity{UID: uid("Repo", repo), Attributes: types.NewRecord(nil)}
	}
	if err := add(r.Resource, rp...); err != nil {
		return cedar.Request{}, nil, nil, err
	}
	return cedar.Request{Principal: uid(r.Principal.Type, r.Principal.ID), Action: uid("Action", string(r.Action)),
		Resource: uid(r.Resource.Type, r.Resource.ID), Context: rec}, ents, classes, nil
}

// emptySets turns a nil slice, which JSON writes as null, into an empty set. Optional attributes use omitempty
// instead, so a null is always a set here.
func emptySets(m map[string]any) {
	for k, v := range m {
		switch x := v.(type) {
		case nil:
			m[k] = []string{}
		case []string:
			if x == nil {
				m[k] = []string{}
			}
		case map[string]any:
			emptySets(x)
		}
	}
}

func hasPRFacts(ctx map[string]any) bool { _, ok := ctx["pr"]; return ok }

type result struct {
	allow   bool
	reasons []string // policy IDs
}

func (e *Engine) eval(req cedar.Request, ents types.EntityMap) (result, error) {
	d, diag := cedar.Authorize(e.ps, ents, req)
	if len(diag.Errors) > 0 { // Cedar skips a policy that errors, which could drop a forbid
		return result{}, fmt.Errorf("engine: policy %s: %s", diag.Errors[0].PolicyID, diag.Errors[0].Message)
	}
	res := result{allow: bool(d)}
	for _, rs := range diag.Reasons {
		res.reasons = append(res.reasons, string(rs.PolicyID))
	}
	sort.Strings(res.reasons)
	return res, nil
}

func (e *Engine) Decide(_ context.Context, r policy.Request) (policy.Decision, error) {
	approvals := e.approvalRoles(r.Approvers)
	req, ents, classes, err := e.build(r, approvals)
	if err != nil {
		return policy.Decision{}, err
	}
	dec := policy.Decision{PathClasses: classes, PolicyRev: e.rev}
	res, err := e.eval(req, ents)
	if err != nil {
		return policy.Decision{}, err
	}
	matched := res.reasons
	switch {
	case res.allow:
		dec.Outcome = policy.Allow
	case len(res.reasons) > 0: // a forbid matched, and no approval overrides it
		dec.Outcome = policy.Deny
	default:
		dec.Outcome = policy.Deny
		dec.Reasons = []policy.Reason{{Text: "no permit matched"}}
		for _, role := range slices.Sorted(maps.Keys(e.roles)) {
			if slices.Contains(approvals, role) {
				continue
			}
			req2, ents2, _, err := e.build(r, append(slices.Clone(approvals), role))
			if err != nil {
				return policy.Decision{}, err
			}
			res2, err := e.eval(req2, ents2)
			if err != nil {
				return policy.Decision{}, err
			}
			if res2.allow {
				dec.Outcome, dec.AskRole, matched, dec.Reasons = policy.Ask, role, res2.reasons, nil
				break
			}
		}
	}
	e.annotate(&dec, matched)
	return dec, nil
}

// approvalRoles maps the approvers' logins to their roles.
func (e *Engine) approvalRoles(logins []string) []string {
	set := map[string]bool{}
	for _, l := range logins {
		for _, role := range e.rolesOf(l) {
			set[role] = true
		}
	}
	return slices.Sorted(maps.Keys(set))
}

// annotate adds the matched policies as reasons and, for a permit, its obligations.
func (e *Engine) annotate(dec *policy.Decision, ids []string) {
	for _, id := range ids {
		p := e.ps.Get(cedar.PolicyID(id))
		if p == nil {
			continue
		}
		a := p.Annotations()
		if p.Effect() == cedar.Forbid || dec.Outcome == policy.Deny {
			dec.Reasons = append(dec.Reasons, policy.Reason{ID: id, Text: string(a["reason"])})
			continue
		}
		dec.Reasons = append(dec.Reasons, policy.Reason{ID: id})
		if t, err := strconv.Atoi(string(a["review_tier"])); err == nil && t > dec.ReviewTier {
			dec.ReviewTier = t
		}
		if v := a["exclude_family"]; v != "" && !slices.Contains(dec.ExcludeFamily, string(v)) {
			dec.ExcludeFamily = append(dec.ExcludeFamily, string(v))
		}
		if v := a["independent_run"]; v != "" && dec.IndependentRun == "" {
			dec.IndependentRun = string(v)
		}
		if v := a["disposition"]; v != "" && dec.Disposition == "" {
			dec.Disposition = string(v)
		}
	}
}

// Classify gives each changed path a class. A path that fits no named class is "other", so the set of a PR with
// changed files is never empty.
func Classify(paths []string) []string {
	set := map[string]bool{}
	for _, p := range paths {
		set[classOf(p)] = true
	}
	return slices.Sorted(maps.Keys(set))
}

func classOf(p string) string {
	base := p[strings.LastIndex(p, "/")+1:]
	switch {
	case base == "go.mod":
		return "go_mod"
	case slices.Contains([]string{"go.sum", "package-lock.json", "pnpm-lock.yaml", "yarn.lock", "Cargo.lock", "uv.lock", "MODULE.bazel.lock", "go.work.sum"}, base):
		return "lockfile"
	case strings.HasSuffix(base, ".digest"):
		return "digest_pin"
	case strings.HasPrefix(p, "policy/") || strings.HasPrefix(p, "factory/workflows/policy/"):
		return "policy"
	case strings.HasPrefix(p, ".github/"):
		return "ci_config"
	case strings.HasPrefix(p, "factory/workflows/") && strings.HasSuffix(base, ".go") && !strings.HasSuffix(base, "_test.go"):
		return "workflow_code"
	case strings.HasSuffix(base, "_test.go"):
		return "tests"
	case strings.HasSuffix(base, ".md"):
		return "docs"
	case strings.HasSuffix(base, ".go"):
		return "source"
	}
	return "other"
}
