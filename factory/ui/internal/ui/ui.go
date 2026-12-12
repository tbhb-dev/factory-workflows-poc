// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

// Package ui is the read-only web UI of the factory workflows: server-rendered pages that list the issue, build and
// PR workflows from Temporal visibility, and show one of them with its "state" query, its children and its history.
package ui

import (
	"context"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// BuildID is the worker-versioning build id this deploy runs, shown on every page.
var BuildID string

// kinds are the three workflow kinds of factory/workflows, by workflow ID prefix.
var kinds = []struct{ Title, Prefix string }{
	{"Issue workflows", "issue/"}, {"Build workflows", "build/"}, {"PR workflows", "pr/"},
}

// stageCap bounds how many rows of one table the page queries for a stage.
const stageCap = 50

const csp = "default-src 'none'; style-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

const css = `body{font:14px system-ui,sans-serif;margin:1.5rem;color:#222}
nav a{margin-right:1rem}table{border-collapse:collapse;margin:.5rem 0 1.5rem}
td,th{border:1px solid #ccc;padding:.25rem .5rem;text-align:left}th{background:#f2f2f2}
.child td:first-child{padding-left:2rem}.ok{background:#d8f3dc}.bad{background:#fcd5ce}.muted{color:#777}
.mono{font-family:ui-monospace,monospace;font-size:12px}`

var tmpl = template.Must(template.New("").Funcs(template.FuncMap{
	"ts": func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.UTC().Format("2006-01-02 15:04:05Z")
	},
	"clock": func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.UTC().Format("15:04:05Z")
	},
	"tui": temporalUI,
	"gh":  githubURL,
	"build": func() string {
		if BuildID == "" {
			return "unversioned"
		}
		return BuildID
	},
}).Parse(`
{{define "head"}}<!doctype html><html><head><meta charset="utf-8"><meta http-equiv="refresh" content="5">
<title>{{.Title}}</title><link rel="stylesheet" href="/style.css"></head><body>
<nav><a href="/">Workflows</a> <span class="muted">build {{build}}</span></nav>
<h1>{{.Title}}</h1>{{if .Err}}<p class="bad">{{.Err}}</p>{{end}}{{end}}
{{define "foot"}}</body></html>{{end}}

{{define "wfrow"}}<tr class="{{.Class}}"><td><a href="/workflow?id={{.R.ID | urlquery}}">{{.R.ID}}</a> <a class="muted" href="{{tui .R.ID ""}}">[temporal]</a></td><td>{{.R.Type}}</td><td>{{.R.Status}}</td><td>{{.R.Stage}}</td><td>{{ts .R.Start}}</td></tr>{{end}}

{{define "index"}}{{template "head" .}}
{{range .Tables}}<h2>{{.Title}}</h2>
<table><tr><th>Workflow</th><th>Type</th><th>Status</th><th>Stage</th><th>Started</th></tr>
{{range .Rows}}{{template "wfrow" .}}{{else}}<tr><td colspan="5" class="muted">none</td></tr>{{end}}</table>
{{end}}{{template "foot"}}{{end}}

{{define "workflow"}}{{template "head" .}}
{{with .D}}<p><b>{{.ID}}</b>{{with gh .ID}} · <a href="{{.}}">on GitHub</a>{{end}} · run <span class="mono">{{.RunID}}</span> · status <b>{{.Status}}</b> · started {{ts .Start}}{{if not .Close.IsZero}} · closed {{ts .Close}}{{end}} · <a href="{{tui .ID .RunID}}">Temporal web UI</a></p>{{end}}
<h2>State</h2>
<table><tr><th>Field</th><th>Value</th></tr>
{{range .State}}<tr><td>{{.Key}}</td><td>{{.Value}}</td></tr>{{else}}<tr><td colspan="2" class="muted">{{.NoState}}</td></tr>{{end}}</table>
<h2>Children</h2>
<table><tr><th>Workflow</th><th>Type</th><th>Status</th><th>Stage</th><th>Started</th></tr>
{{range .Children}}{{template "wfrow" .}}{{else}}<tr><td colspan="5" class="muted">none</td></tr>{{end}}</table>
<h2>History</h2>
<table><tr><th>At</th><th>Kind</th><th>Event</th></tr>{{range .Events}}<tr><td>{{ts .At}}</td><td>{{.Type}}</td><td>{{.Text}}</td></tr>{{else}}<tr><td colspan="3" class="muted">none</td></tr>{{end}}</table>
{{template "foot"}}{{end}}
`))

type wfRow struct {
	R     Row
	Class string
}

type table struct {
	Title string
	Rows  []wfRow
}

type field struct{ Key, Value string }

// New returns the read-only UI handler.
func New(src Source) http.Handler {
	s := &server{src: src}
	mux := http.NewServeMux()
	mux.HandleFunc("/{$}", s.index)
	mux.HandleFunc("/workflow", s.workflow)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprint(w, "ok")
	})
	mux.HandleFunc("/style.css", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		fmt.Fprint(w, css)
	})
	return guard(mux)
}

// guard enforces GET/HEAD only and sets the no-store and CSP headers on every response.
func guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			h.Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type server struct{ src Source }

func render(w http.ResponseWriter, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := tmpl.ExecuteTemplate(w, name, data); err != nil {
		fmt.Fprintf(w, "<p>render error</p>")
	}
}

// hasState reports whether the workflow answers the "state" query. The build workflow is a stub with none.
func hasState(id string) bool { return strings.HasPrefix(id, "issue/") || strings.HasPrefix(id, "pr/") }

// fillStages sets the Stage of up to stageCap rows from their "state" query, in parallel. A workflow that does
// not answer (no worker for its build, say) keeps an empty stage.
func (s *server) fillStages(ctx context.Context, rows []Row) {
	var wg sync.WaitGroup
	for i := range rows {
		if i >= stageCap || !hasState(rows[i].ID) {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			qctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			if m, err := s.src.State(qctx, rows[i].ID); err == nil {
				rows[i].Stage = fmt.Sprint(m["Stage"])
			}
		}()
	}
	wg.Wait()
}

func wrap(rows []Row, class string) []wfRow {
	out := make([]wfRow, len(rows))
	for i, r := range rows {
		out[i] = wfRow{r, class}
	}
	return out
}

func (s *server) index(w http.ResponseWriter, r *http.Request) {
	data := struct {
		Title, Err string
		Tables     []table
	}{Title: "Workflows"}
	for _, k := range kinds {
		rows, err := s.src.List(r.Context(), "WorkflowId STARTS_WITH '"+k.Prefix+"'")
		if err != nil {
			data.Err = "listing " + k.Prefix + " workflows: " + err.Error()
		}
		s.fillStages(r.Context(), rows)
		data.Tables = append(data.Tables, table{k.Title, wrap(rows, "")})
	}
	render(w, "index", data)
}

// quote escapes a value for a single-quoted visibility query string.
func quote(s string) string {
	return strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s)
}

func (s *server) workflow(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	data := struct {
		Title, Err, NoState string
		D                   *Row
		State               []field
		Children            []wfRow
		Events              []Event
	}{Title: "Workflow " + id, NoState: "none"}
	if !strings.HasPrefix(id, "issue/") && !strings.HasPrefix(id, "build/") && !strings.HasPrefix(id, "pr/") {
		data.Err = "not an issue, build or PR workflow id"
		render(w, "workflow", data)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	d, err := s.src.Describe(ctx, id)
	if err != nil {
		data.Err = "reading " + id + ": " + err.Error()
		render(w, "workflow", data)
		return
	}
	data.D = &d
	if hasState(id) {
		if m, err := s.src.State(ctx, id); err != nil {
			data.NoState = "state query failed: " + err.Error()
		} else {
			data.State = flatten("", m)
		}
	} else {
		data.NoState = "a build workflow answers no state query; its result is in the history"
	}
	kids, err := s.src.List(ctx, "ParentWorkflowId = '"+quote(id)+"'")
	if err != nil {
		data.Err = "listing children of " + id + ": " + err.Error()
	}
	data.Children = wrap(kids, "child")
	if data.Events, err = s.src.History(ctx, id); err != nil {
		data.Err = "reading the history of " + id + ": " + err.Error()
	}
	render(w, "workflow", data)
}

// flatten renders nested JSON-shaped state as sorted key/value rows, with dotted keys for nested objects.
func flatten(prefix string, m map[string]any) []field {
	var out []field
	for k, v := range m {
		key := prefix + k
		if sub, ok := v.(map[string]any); ok {
			out = append(out, flatten(key+".", sub)...)
			continue
		}
		out = append(out, field{key, fmt.Sprint(v)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// temporalUI returns the link to a workflow's page in the Temporal web UI.
func temporalUI(id, runID string) string {
	base := os.Getenv("SPIKE_TEMPORAL_UI")
	if base == "" {
		base = "http://127.0.0.1:8233"
	}
	ns := os.Getenv("TEMPORAL_NAMESPACE")
	if ns == "" {
		ns = "default"
	}
	u := strings.TrimRight(base, "/") + "/namespaces/" + url.PathEscape(ns) + "/workflows/" + url.PathEscape(id)
	if runID != "" {
		u += "/" + url.PathEscape(runID) + "/history"
	}
	return u
}

var (
	partRe = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	numRe  = regexp.MustCompile(`^[0-9]+$`)
)

// githubURL is the GitHub page a workflow ID names: issue/<o>/<r>/<n> and build/<o>/<r>/<issue>/<k> name an
// issue, pr/<o>/<r>/<n> a pull request. "" when the ID has another shape, or a segment is "." or "..".
func githubURL(id string) string {
	f := strings.Split(id, "/")
	want := map[string]int{"issue": 4, "pr": 4, "build": 5}[f[0]]
	if want == 0 || len(f) != want || !numRe.MatchString(f[3]) {
		return ""
	}
	for _, p := range f[1:3] {
		if p == "." || p == ".." || !partRe.MatchString(p) {
			return ""
		}
	}
	path := "issues"
	if f[0] == "pr" {
		path = "pull"
	}
	return "https://github.com/" + f[1] + "/" + f[2] + "/" + path + "/" + f[3]
}

// ListenLocal serves h on addr until ctx is cancelled. It refuses any address that is not loopback.
func ListenLocal(ctx context.Context, addr string, h http.Handler) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("ui listen address %q: %w", addr, err)
	}
	switch host {
	case "127.0.0.1", "::1", "localhost":
	default:
		return fmt.Errorf("ui listen address %q: refusing non-loopback host", addr)
	}
	srv := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 5 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
		sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		return srv.Shutdown(sctx)
	}
}
