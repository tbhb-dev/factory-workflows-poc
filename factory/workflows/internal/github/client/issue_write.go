// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/github"
)

// readyLabel is Readiness "Ready" in the PoC: the dispatcher reads the label (factory/dispatcher/fields.go).
const readyLabel = "ready"

// SetReadiness sets Readiness to Ready, or clears it when the value is empty. Clearing a label that is already
// gone succeeds, so a retry after a timed-out call is harmless.
func (c *Client) SetReadiness(ctx context.Context, in github.ReadinessInput) error {
	root, n, err := c.split(in.Ref)
	if err != nil {
		return err
	}
	base := root + "/issues/" + strconv.Itoa(n) + "/labels"
	switch in.Value {
	case "Ready":
		_, err = c.do(ctx, "POST", base, map[string]any{"labels": []string{readyLabel}})
	case "":
		_, err = c.do(ctx, "DELETE", base+"/"+readyLabel, nil)
		var he *httpError
		if errors.As(err, &he) && he.status == http.StatusNotFound {
			err = nil
		}
	default:
		err = fmt.Errorf("github: Readiness %q has no label", in.Value)
	}
	return err
}

const itemsQuery = `query($owner: String!, $repo: String!, $n: Int!) {
  repository(owner: $owner, name: $repo) { issue(number: $n) { projectItems(first: 50) { nodes { id project { id } } } } }
}`

const setStatusMutation = `mutation($project: ID!, $item: ID!, $field: ID!, $option: String!) {
  updateProjectV2ItemFieldValue(input: {projectId: $project, itemId: $item, fieldId: $field, value: {singleSelectOptionId: $option}}) { projectV2Item { id } }
}`

const clearStatusMutation = `mutation($project: ID!, $item: ID!, $field: ID!) {
  clearProjectV2ItemFieldValue(input: {projectId: $project, itemId: $item, fieldId: $field}) { projectV2Item { id } }
}`

// SetIssueStatus writes the Status of the issue's item on the Work project, or clears it when the status is empty.
func (c *Client) SetIssueStatus(ctx context.Context, in github.StatusInput) error {
	_, n, err := c.split(in.Ref)
	if err != nil {
		return err
	}
	if c.o.StatusProjectID == "" || c.o.StatusFieldID == "" {
		return errors.New("github: no Work project Status field is configured")
	}
	option := ""
	if in.Status != "" {
		if option = c.o.StatusOptions[in.Status]; option == "" {
			return fmt.Errorf("github: no Status option for %q", in.Status)
		}
	}
	owner, repo, _ := strings.Cut(c.o.Repo, "/")
	data, err := c.graphql(ctx, itemsQuery, map[string]any{"owner": owner, "repo": repo, "n": n})
	if err != nil {
		return err
	}
	var r struct {
		Repository struct {
			Issue struct {
				ProjectItems struct {
					Nodes []struct {
						ID      string
						Project struct{ ID string }
					}
				}
			}
		}
	}
	if json.Unmarshal(data, &r) != nil {
		return errors.New("github: bad project items response")
	}
	item := ""
	for _, node := range r.Repository.Issue.ProjectItems.Nodes {
		if node.Project.ID == c.o.StatusProjectID {
			item = node.ID
		}
	}
	if item == "" {
		return fmt.Errorf("github: %s is not on the Work project", in.Ref)
	}
	vars := map[string]any{"project": c.o.StatusProjectID, "item": item, "field": c.o.StatusFieldID}
	if option == "" {
		_, err = c.graphql(ctx, clearStatusMutation, vars)
	} else {
		vars["option"] = option
		_, err = c.graphql(ctx, setStatusMutation, vars)
	}
	return err
}

// marker is the hidden line that makes a comment findable by its key.
func marker(key string) string { return "<!-- tbhb-key: " + key + " -->" }

// CommentOnIssue posts the comment and returns its ID. The comment ends with a hidden marker made from the key;
// a call whose key is already on the issue returns that comment's ID and posts nothing, so the retry of a
// timed-out call doesn't post twice.
func (c *Client) CommentOnIssue(ctx context.Context, in github.CommentInput) (int64, error) {
	root, n, err := c.split(in.Ref)
	if err != nil {
		return 0, err
	}
	path := root + "/issues/" + strconv.Itoa(n) + "/comments"
	m := marker(in.Key)
	if in.Key != "" {
		for page := 1; ; page++ { // the retry is shortly after the first call, so its comment is near the end
			raw, err := c.do(ctx, "GET", path+"?per_page=100&page="+strconv.Itoa(page), nil)
			if err != nil {
				return 0, err
			}
			var cs []struct {
				ID   int64
				Body string
			}
			if json.Unmarshal(raw, &cs) != nil {
				return 0, errors.New("github: bad comments response")
			}
			for _, cm := range cs {
				if strings.Contains(cm.Body, m) {
					return cm.ID, nil
				}
			}
			if len(cs) < 100 {
				break
			}
		}
	}
	body := in.Text
	if in.Key != "" {
		body += "\n\n" + m
	}
	raw, err := c.do(ctx, "POST", path, map[string]any{"body": body})
	if err != nil {
		return 0, err
	}
	var one struct{ ID int64 }
	if json.Unmarshal(raw, &one) != nil || one.ID == 0 {
		return 0, errors.New("github: bad comment response")
	}
	return one.ID, nil
}
