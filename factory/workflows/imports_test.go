// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package workflows

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const module = "github.com/tbhb-dev/pr-workflow-spike/factory/workflows"

var entities = []string{"issue", "build", "pr", "plan"}

// shared packages whose root may import only the standard library.
var stdOnly = []string{"internal/machine", "internal/policy", "internal/ids", "internal/contracts"}

// sharedClients are the packages whose client subpackage only an entity's activities may import.
var sharedClients = []string{"internal/github", "internal/runs", "internal/factoryapi"}

// entityAllowed holds the allowed-imports table: entity-relative package to module-relative imports.
// A trailing "/..." is not used; entries are exact packages.
var entityAllowed = map[string][]string{
	"machine": {"internal/machine", "internal/ids", "internal/contracts", "internal/policy"},
	"workflow": {"internal/contracts", "internal/ids", "internal/signals", "internal/mode", "internal/ownership",
		"internal/policy", "internal/breaker", "internal/events", "internal/queues",
		"internal/github", "internal/runs", "internal/factoryapi"},
	"activities": {"internal/github", "internal/runs", "internal/factoryapi",
		"internal/github/client", "internal/runs/client", "internal/factoryapi/client",
		"internal/textwrite", "internal/events", "internal/queues"},
}

// allowed reports whether package pkg (module-relative) may import imp.
// imp is module-relative for module imports, otherwise the raw path.
func allowed(pkg, imp string) bool {
	external := strings.Contains(strings.SplitN(imp, "/", 2)[0], ".") // stdlib has no dot
	if !external {
		return true // standard library
	}
	rel, isModule := strings.CutPrefix(imp, module+"/")
	if !isModule {
		// third-party: only the policy engine (cedar-go), cmd (Temporal client) and entity workflow/activities (Temporal) may use it.
		if pkg == "internal/policy/engine" {
			return true
		}
		if strings.HasPrefix(pkg, "cmd/") { // the worker main dials the Temporal client
			return true
		}
		for _, e := range entities {
			if pkg == e+"/workflow" || pkg == e+"/activities" {
				return true
			}
		}
		return slices.Contains([]string{"internal/wftest", "internal/textwrite"}, pkg)
	}
	if slices.Contains(stdOnly, pkg) {
		return false
	}
	if rel == "policy" { // the embedded policy files
		return pkg == "internal/policy/engine"
	}
	if rel == "internal/policy/engine" {
		return strings.HasPrefix(pkg, "cmd/")
	}
	for _, e := range entities {
		if p, ok := strings.CutPrefix(pkg, e+"/"); ok {
			if rel == pkg || (e == "build" && strings.HasPrefix(rel, "internal/factoryapi")) {
				return false // build_never_writes_issues: no build package imports factoryapi
			}
			if p == "workflow" && (rel == e+"/machine" || rel == e+"/activities") {
				return true
			}
			return slices.Contains(entityAllowed[p], rel)
		}
	}
	if strings.HasPrefix(rel, "internal/") {
		// shared package: may import other shared packages; only a client may import a client.
		if slices.ContainsFunc(sharedClients, func(c string) bool { return rel == c+"/client" }) {
			// the design also lets the worker main import a client
			return strings.HasPrefix(pkg, "cmd/") || slices.ContainsFunc(sharedClients, func(c string) bool { return pkg == c+"/client" })
		}
		return true
	}
	// rel is an entity package: only cmd may import it, and no entity imports another (handled above).
	return strings.HasPrefix(pkg, "cmd/")
}

func TestImportRules(t *testing.T) {
	fset := token.NewFileSet()
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		pkg := filepath.ToSlash(filepath.Dir(path))
		for _, s := range f.Imports {
			imp, _ := strconv.Unquote(s.Path.Value)
			if !allowed(pkg, imp) {
				t.Errorf("%s imports %s, which the design's allowed-imports table does not permit", path, imp)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestRulesCatchViolations(t *testing.T) {
	bad := [][2]string{
		{"issue/machine", module + "/internal/github"},
		{"issue/workflow", module + "/build/machine"},
		{"issue/workflow", module + "/internal/policy/engine"},
		{"issue/workflow", module + "/internal/github/client"},
		{"build/workflow", module + "/internal/factoryapi"},
		{"internal/policy", module + "/internal/ids"},
		{"internal/github", module + "/internal/github/client"},
		{"internal/queues", module + "/issue/machine"},
		{"issue/machine", "go.temporal.io/sdk/workflow"},
	}
	for _, c := range bad {
		if allowed(c[0], c[1]) {
			t.Errorf("%s importing %s should be rejected", c[0], c[1])
		}
	}
}
