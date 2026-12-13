// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

// Package client holds the code that calls GitHub.
package client

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/github"
)

// Repo is the PoC's only target and the one source of the default: workflows and run launcher read it too.
const Repo = "tbhb-dev/factory-workflows-poc"

// agentPrefix marks the branch of a PR that an agent run opened.
const agentPrefix = "agent/" // a PR from a branch agent/... is an agent's

type Options struct {
	BaseURL        string // default https://api.github.com
	AppID          string
	InstallationID string
	KeyPEM         []byte // the key, held in memory only; never logged
	Repo           string // the one repository this client may touch; default Repo
	StaticToken    string // tests only
	// The Work project's Status field, for SetIssueStatus: the project and field node IDs, and the option ID of
	// each Status the workflow writes (in_progress, in_review). Unset, SetIssueStatus refuses to write.
	StatusProjectID, StatusFieldID string
	StatusOptions                  map[string]string
	HTTP                           *http.Client
	Now                            func() time.Time
}

// Client reads GitHub with an installation token and keeps the entity tag and snapshot of each read.
type Client struct {
	o Options

	mu      sync.Mutex
	token   string
	expires time.Time
	cache   map[string]cached
}

type cached struct {
	etag string
	snap any
}

func New(o Options) *Client {
	if o.BaseURL == "" {
		o.BaseURL = "https://api.github.com"
	}
	if o.Repo == "" {
		o.Repo = Repo
	}
	if o.HTTP == nil {
		o.HTTP = &http.Client{Timeout: 30 * time.Second}
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Client{o: o, cache: map[string]cached{}}
}

func (c *Client) bearer(ctx context.Context) (string, error) {
	if c.o.StaticToken != "" {
		return c.o.StaticToken, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token != "" && c.o.Now().Before(c.expires.Add(-5*time.Minute)) {
		return c.token, nil
	}
	block, _ := pem.Decode(c.o.KeyPEM)
	if block == nil {
		return "", errors.New("github: the app key is not PEM")
	}
	key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		k8, err8 := x509.ParsePKCS8PrivateKey(block.Bytes)
		rk, ok := k8.(*rsa.PrivateKey)
		if err8 != nil || !ok {
			return "", errors.New("github: the app key is not an RSA key")
		}
		key = rk
	}
	jwt, err := signJWT(key, c.o.AppID, c.o.Now())
	if err != nil {
		return "", errors.New("github: cannot sign the app JWT")
	}
	inst := c.o.InstallationID
	if inst == "" { // the App's installation on this client's repository
		r, _ := http.NewRequestWithContext(ctx, "GET", c.o.BaseURL+"/repos/"+c.o.Repo+"/installation", nil)
		r.Header.Set("Authorization", "Bearer "+jwt)
		r.Header.Set("Accept", "application/vnd.github+json")
		rr, err := c.o.HTTP.Do(r)
		if err != nil {
			return "", err
		}
		defer rr.Body.Close()
		var in struct{ ID int64 }
		if rr.StatusCode/100 != 2 || json.NewDecoder(rr.Body).Decode(&in) != nil || in.ID == 0 {
			return "", fmt.Errorf("github: no installation on %s: status %d", c.o.Repo, rr.StatusCode)
		}
		inst = strconv.FormatInt(in.ID, 10)
	}
	req, _ := http.NewRequestWithContext(ctx, "POST", c.o.BaseURL+"/app/installations/"+inst+"/access_tokens", nil)
	req.Header.Set("Authorization", "Bearer "+jwt)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := c.o.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var out struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if resp.StatusCode/100 != 2 || json.Unmarshal(body, &out) != nil || out.Token == "" {
		return "", fmt.Errorf("github: installation token: status %d", resp.StatusCode)
	}
	c.token, c.expires = out.Token, out.ExpiresAt
	return c.token, nil
}

func signJWT(key *rsa.PrivateKey, appID string, now time.Time) (string, error) {
	enc := base64.RawURLEncoding
	head, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT"})
	claims, _ := json.Marshal(map[string]any{"iss": appID, "iat": now.Add(-60 * time.Second).Unix(), "exp": now.Add(9 * time.Minute).Unix()})
	signing := enc.EncodeToString(head) + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return signing + "." + enc.EncodeToString(sig), nil
}

// get reads path with the stored entity tag. On 304 notModified is true and the caller returns its cached snapshot.
func (c *Client) get(ctx context.Context, path, etag string) (body []byte, newTag string, notModified bool, err error) {
	tok, err := c.bearer(ctx)
	if err != nil {
		return nil, "", false, err
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", c.o.BaseURL+path, nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept", "application/vnd.github+json")
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := c.o.HTTP.Do(req)
	if err != nil {
		return nil, "", false, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotModified:
		return nil, etag, true, nil
	case resp.StatusCode != http.StatusOK:
		return nil, "", false, fmt.Errorf("github: GET %s: status %d", path, resp.StatusCode)
	}
	body, err = io.ReadAll(resp.Body)
	return body, resp.Header.Get("ETag"), false, err
}

// split checks the reference against the one repository a live run may read.
func (c *Client) split(ref string) (path string, n int, err error) {
	repo, num, ok := strings.Cut(ref, "#")
	n, aerr := strconv.Atoi(num)
	if !ok || aerr != nil || repo != c.o.Repo {
		return "", 0, fmt.Errorf("github: %q is not a reference in %s", ref, c.o.Repo)
	}
	return "/repos/" + repo, n, nil
}

func (c *Client) ReadIssue(ctx context.Context, in github.ReadInput) (github.IssueSnapshot, error) {
	root, n, err := c.split(in.Ref)
	if err != nil {
		return github.IssueSnapshot{}, err
	}
	path := root + "/issues/" + strconv.Itoa(n)
	c.mu.Lock()
	prev := c.cache[path]
	c.mu.Unlock()
	body, tag, same, err := c.get(ctx, path, prev.etag)
	if err != nil {
		return github.IssueSnapshot{}, err
	}
	if same {
		if s, ok := prev.snap.(github.IssueSnapshot); ok {
			return s, nil
		}
	}
	var r struct {
		State       string `json:"state"`
		StateReason string `json:"state_reason"`
		Body        string `json:"body"`
		UpdatedAt   string `json:"updated_at"`
		Title       string `json:"title"`
		Type        *struct{ Name string }
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return github.IssueSnapshot{}, errors.New("github: bad issue response")
	}
	sum := sha256.Sum256([]byte(r.Body))
	s := github.IssueSnapshot{Ref: in.Ref, ETag: tag, State: r.State, StateReason: r.StateReason, UpdatedAt: r.UpdatedAt,
		BodyRevision: hex.EncodeToString(sum[:])[:12], Title: r.Title, Body: r.Body}
	if r.Type != nil {
		s.Type = r.Type.Name
	}
	c.mu.Lock()
	c.cache[path] = cached{tag, s}
	c.mu.Unlock()
	return s, nil
}

func (c *Client) ReadPR(ctx context.Context, in github.ReadInput) (github.PRSnapshot, error) {
	root, n, err := c.split(in.Ref)
	if err != nil {
		return github.PRSnapshot{}, err
	}
	path := root + "/pulls/" + strconv.Itoa(n)
	c.mu.Lock()
	prev := c.cache[path]
	c.mu.Unlock()
	body, tag, same, err := c.get(ctx, path, prev.etag)
	if err != nil {
		return github.PRSnapshot{}, err
	}
	if same {
		if s, ok := prev.snap.(github.PRSnapshot); ok {
			return s, nil
		}
	}
	var r struct {
		State     string `json:"state"`
		Draft     bool   `json:"draft"`
		Merged    bool   `json:"merged"`
		UpdatedAt string `json:"updated_at"`
		User      struct{ Login string }
		Head      struct{ SHA, Ref string }
		Base      struct{ Ref string }
		Labels    []struct{ Name string }
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return github.PRSnapshot{}, errors.New("github: bad pull response")
	}
	s := github.PRSnapshot{Ref: in.Ref, ETag: tag, Author: r.User.Login, Head: r.Head.SHA, HeadRef: r.Head.Ref, Base: r.Base.Ref, Draft: r.Draft,
		Merged: r.Merged, Closed: r.State == "closed", UpdatedAt: r.UpdatedAt}
	switch {
	case strings.HasSuffix(r.User.Login, "[bot]"):
		s.AuthorKind = "bot"
	case strings.HasPrefix(r.Head.Ref, agentPrefix):
		s.AuthorKind = "agent"
	default:
		s.AuthorKind = "person"
	}
	for _, l := range r.Labels {
		s.Labels = append(s.Labels, l.Name)
	}
	var files []struct{ Filename string }
	if b, _, _, err := c.get(ctx, path+"/files?per_page=100", ""); err == nil {
		_ = json.Unmarshal(b, &files)
		for _, f := range files {
			s.Changed = append(s.Changed, f.Filename)
		}
	} else {
		return github.PRSnapshot{}, err
	}
	var reviews []struct {
		User     struct{ Login string }
		State    string
		CommitID string `json:"commit_id"`
	}
	if b, _, _, err := c.get(ctx, path+"/reviews?per_page=100", ""); err != nil {
		return github.PRSnapshot{}, err
	} else if err := json.Unmarshal(b, &reviews); err != nil {
		return github.PRSnapshot{}, errors.New("github: bad reviews response")
	}
	for _, r := range reviews {
		s.Reviews = append(s.Reviews, github.Review{Author: r.User.Login, State: r.State, Head: r.CommitID})
	}
	for _, l := range s.Labels {
		if l == "skip_workflow" {
			s.LabelBy = c.labelBy(ctx, root, n)
		}
	}
	c.mu.Lock()
	c.cache[path] = cached{tag, s}
	c.mu.Unlock()
	return s, nil
}

// labelBy reads the issue timeline for the login that last added skip_workflow.
func (c *Client) labelBy(ctx context.Context, root string, n int) string {
	b, _, _, err := c.get(ctx, root+"/issues/"+strconv.Itoa(n)+"/timeline?per_page=100", "")
	if err != nil {
		return ""
	}
	var ev []struct {
		Event string
		Actor struct{ Login string }
		Label struct{ Name string }
	}
	_ = json.Unmarshal(b, &ev)
	by := ""
	for _, e := range ev {
		if e.Event == "labeled" && e.Label.Name == "skip_workflow" {
			by = e.Actor.Login
		}
	}
	return by
}
