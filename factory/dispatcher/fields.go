// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package main

import (
	"strconv"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/ids"
)

type obj = map[string]any

func get(v any, path ...string) any {
	for _, p := range path {
		m, ok := v.(obj)
		if !ok {
			return nil
		}
		v = m[p]
	}
	return v
}

func str(v any, path ...string) string {
	switch x := get(v, path...).(type) {
	case string:
		return x
	case float64:
		return strconv.Itoa(int(x))
	}
	return ""
}

// Fields reads the routing fields from a webhook payload, per routing.md's table.
// A field the payload can't fill stays empty.
func Fields(kind string, p obj) map[string]string {
	f := map[string]string{"repository": str(p, "repository", "full_name")}
	f["number"] = str(p, "number")
	if f["number"] == "" {
		f["number"] = str(p, "pull_request", "number")
	}
	if f["number"] == "" {
		f["number"] = str(p, "issue", "number")
	}
	f["label"] = str(p, "label", "name") // the PR workflow's opt-out label reads it
	// The issue workflow starts Build on Readiness "Ready" and leaves it on "removed"; the "ready" label is that field.
	if kind == "issues" && str(p, "label", "name") == "ready" {
		switch str(p, "action") {
		case "labeled":
			f["readiness"] = "Ready"
		case "unlabeled":
			f["readiness"] = "removed"
		}
	}
	if kind == "issue_comment" && get(p, "issue", "pull_request") != nil {
		f["is_pull_request"] = "true"
	}
	f["head_ref"] = str(p, "pull_request", "head", "ref")
	if i, k, _, ok := ids.ParseBuildBranch(f["head_ref"]); ok {
		f["build_key"] = strconv.Itoa(i) + "/" + strconv.Itoa(k)
	}
	if kind == "issues" {
		// The new Status of a status_changed: GitHub's native issue Status, an object {id, name, category} (a bare
		// ID is also taken). The name is kept because the native numeric ID of Todo isn't readable from the Projects
		// v2 API, so a deploy configures Todo by name.
		if v := get(p, "status"); v != nil {
			if f["status_id"] = str(v); f["status_id"] == "" {
				f["status_id"] = str(v, "id")
				f["status_name"] = str(v, "name")
			}
		}
	}
	// Graph events carry one issue's repository in *_repo; the other is the event's own repository.
	pair := func(name string) {
		f[name+"_number"] = str(p, name, "number")
		f[name+"_repository"] = str(p, name+"_repo", "full_name")
		if f[name+"_repository"] == "" && f[name+"_number"] != "" {
			f[name+"_repository"] = f["repository"]
		}
	}
	switch kind {
	case "issue_dependencies":
		pair("blocked_issue")
		pair("blocking_issue")
	case "sub_issues":
		pair("parent_issue")
		pair("sub_issue")
	}
	return f
}
