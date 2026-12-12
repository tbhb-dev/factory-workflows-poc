// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

// Package client launches runs on this machine. It is the working launcher of factory/loop-worker/internal/launcher
// (Local), cut to what the build and PR workflows use: no account pick or meter, no run identity, no cap. This
// module can't import that package.
package client

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/runs"
)

// Local runs one headless `claude -p` per run, in its own git worktree of the repo under State, with a hard
// timeout. A run is a directory State/runs/<name>/ with meta.json, prompt.md, log, exit and final.json.
type Local struct {
	State     string // the state folder
	Repo      string // owner/name
	RemoteURL string // clone URL; default https://github.com/<Repo>.git
	TokenFile string // holds the Claude OAuth token; it goes only into the run's environment
	ClaudeBin string // default "claude" on RunPath
	RunPath   string // PATH for runs
	Model     string
	Timeout   time.Duration
	Gitleaks  string                                    // default "gitleaks"
	GitToken  func(ctx context.Context) (string, error) // an installation token; it never reaches a run
}

type meta struct {
	Name, Profile, Branch, Base string
	Pid                         int
}

type final struct {
	Pushed   bool   `json:"pushed"`
	Rescued  bool   `json:"rescued"`
	Note     string `json:"note,omitempty"`
	ExitCode string `json:"exit_code"`
}

// generated paths a run never adds to its branch, even in a rescue commit.
var generated = []string{"MODULE.bazel.lock", "bazel-*", ".claude", "node_modules"}

var nameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,100}$`)

func (l *Local) dir(name string) string { return filepath.Join(l.State, "runs", name) }

func (l *Local) gitEnv(ctx context.Context) ([]string, error) {
	tok, err := l.GitToken(ctx)
	if err != nil {
		return nil, err
	}
	hdr := "AUTHORIZATION: basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+tok))
	return append(os.Environ(), "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.https://github.com/.extraheader", "GIT_CONFIG_VALUE_0="+hdr,
		"GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_AUTHOR_NAME=spike-bot", "GIT_AUTHOR_EMAIL=spike-bot@users.noreply.github.com",
		"GIT_COMMITTER_NAME=spike-bot", "GIT_COMMITTER_EMAIL=spike-bot@users.noreply.github.com"), nil
}

func git(ctx context.Context, dir string, env []string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir, cmd.Env = dir, env
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func alive(pid int) bool { return pid > 0 && syscall.Kill(pid, 0) == nil }

func (l *Local) readMeta(name string) (meta, bool) {
	b, err := os.ReadFile(filepath.Join(l.dir(name), "meta.json"))
	var m meta
	return m, err == nil && json.Unmarshal(b, &m) == nil
}

// mirror makes (or refreshes) the clone that every run's worktree hangs off.
func (l *Local) mirror(ctx context.Context, env []string) (string, error) {
	repoDir := filepath.Join(l.State, "repo")
	if _, err := os.Stat(filepath.Join(repoDir, ".git")); err != nil {
		if err := os.MkdirAll(l.State, 0o755); err != nil {
			return "", err
		}
		remote := l.RemoteURL
		if remote == "" {
			remote = "https://github.com/" + l.Repo + ".git"
		}
		if out, err := git(ctx, "", env, "clone", "--quiet", remote, repoDir); err != nil {
			return "", fmt.Errorf("clone: %s", out)
		}
	}
	if out, err := git(ctx, repoDir, env, "fetch", "--quiet", "--prune", "origin", "+refs/heads/*:refs/remotes/origin/*"); err != nil {
		return "", fmt.Errorf("fetch: %s", out)
	}
	_ = os.WriteFile(filepath.Join(repoDir, ".git", "info", "exclude"), []byte(strings.Join(generated, "\n")+"\n"), 0o644)
	return repoDir, nil
}

// LaunchRun starts the run once per name; a second call with the same name attaches to the first.
func (l *Local) LaunchRun(ctx context.Context, r runs.Request) (runs.Launched, error) {
	if !nameRE.MatchString(r.Name) {
		return runs.Launched{}, fmt.Errorf("runs: bad run name %q", r.Name)
	}
	if _, ok := l.readMeta(r.Name); ok {
		return runs.Launched{ID: r.Name}, nil
	}
	m := meta{Name: r.Name, Profile: r.Profile}
	switch r.Profile {
	case runs.ProfileBuild:
		m.Branch, m.Base = r.Branch, "origin/main"
	case runs.ProfileReview:
		m.Base = "origin/" + r.Ref
	default:
		return runs.Launched{}, fmt.Errorf("runs: unknown profile %q", r.Profile)
	}
	env, err := l.gitEnv(ctx)
	if err != nil {
		return runs.Launched{}, err
	}
	repoDir, err := l.mirror(ctx, env)
	if err != nil {
		return runs.Launched{}, err
	}
	rd := l.dir(r.Name)
	wt := filepath.Join(rd, "wt")
	if err := os.MkdirAll(rd, 0o755); err != nil {
		return runs.Launched{}, err
	}
	_, _ = git(ctx, repoDir, env, "worktree", "prune")
	if m.Branch != "" {
		_, _ = git(ctx, repoDir, env, "branch", "-D", m.Branch) // a stale local branch from an earlier run
		if out, err := git(ctx, repoDir, env, "worktree", "add", "--quiet", "-b", m.Branch, wt, m.Base); err != nil {
			return runs.Launched{}, fmt.Errorf("worktree for %s: %s", m.Base, out)
		}
	} else if out, err := git(ctx, repoDir, env, "worktree", "add", "--quiet", "--detach", wt, m.Base); err != nil {
		return runs.Launched{}, fmt.Errorf("worktree for %s: %s", m.Base, out)
	}
	prompt := filepath.Join(rd, "prompt.md")
	if err := os.WriteFile(prompt, []byte(r.Prompt), 0o644); err != nil {
		return runs.Launched{}, err
	}
	tok, err := os.ReadFile(l.TokenFile)
	if err != nil || strings.TrimSpace(string(tok)) == "" {
		return runs.Launched{}, errors.New("runs: cannot read the Claude token file")
	}
	home := filepath.Join(l.State, "runhome")
	_ = os.MkdirAll(home, 0o755)
	claude := l.ClaudeBin
	if claude == "" {
		claude = "claude"
	}
	timeout := l.Timeout
	if timeout <= 0 {
		timeout = 45 * time.Minute
	}
	script := fmt.Sprintf(`#!/bin/bash
cd %q || exit 99
timeout --signal=TERM --kill-after=20 %d %s -p --model %q --permission-mode bypassPermissions --disallowedTools %q --output-format text < %q > %q 2>&1
echo $? > %q.tmp && mv %q.tmp %q
`, wt, int(timeout.Seconds()), claude, l.Model, "SendMessage", prompt, filepath.Join(rd, "log"),
		filepath.Join(rd, "exit"), filepath.Join(rd, "exit"), filepath.Join(rd, "exit"))
	sp := filepath.Join(rd, "run.sh")
	if err := os.WriteFile(sp, []byte(script), 0o755); err != nil {
		return runs.Launched{}, err
	}
	cmd := exec.Command("/bin/bash", sp)
	cmd.Dir = wt
	cmd.Env = []string{"HOME=" + home, "PATH=" + l.RunPath, "LANG=en_US.UTF-8", "TERM=dumb", "TMPDIR=" + os.TempDir(),
		"CLAUDE_CODE_OAUTH_TOKEN=" + strings.TrimSpace(string(tok)), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=spike-bot", "GIT_AUTHOR_EMAIL=spike-bot@users.noreply.github.com",
		"GIT_COMMITTER_NAME=spike-bot", "GIT_COMMITTER_EMAIL=spike-bot@users.noreply.github.com"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return runs.Launched{}, fmt.Errorf("start: %w", err)
	}
	go func() { _ = cmd.Wait() }()
	m.Pid = cmd.Process.Pid
	b, _ := json.Marshal(m)
	return runs.Launched{ID: r.Name}, os.WriteFile(filepath.Join(rd, "meta.json"), b, 0o644)
}

// Poll reports the run: done is false while it runs. The first time it sees the exit file it finishes the
// run (rescue commit, scan, push) and keeps the result in final.json, so every later call answers the same.
func (l *Local) Poll(ctx context.Context, id string) (rec runs.Record, done bool, err error) {
	m, ok := l.readMeta(id)
	if !ok {
		return runs.Record{}, false, fmt.Errorf("runs: unknown run %q", id)
	}
	rd := l.dir(id)
	exit, err := os.ReadFile(filepath.Join(rd, "exit"))
	if err != nil {
		if alive(m.Pid) {
			return runs.Record{ID: id}, false, nil
		}
		exit = []byte("137") // the supervisor died without an exit file: a crash
	}
	var f final
	if b, err := os.ReadFile(filepath.Join(rd, "final.json")); err != nil || json.Unmarshal(b, &f) != nil {
		f = l.finish(ctx, m, strings.TrimSpace(string(exit)))
		b, _ := json.Marshal(f)
		_ = os.WriteFile(filepath.Join(rd, "final.json"), b, 0o644)
	}
	log, _ := os.ReadFile(filepath.Join(rd, "log"))
	rec = runs.Record{ID: id, ExitCode: f.ExitCode, Pushed: f.Pushed, Outcome: "ended", Tail: tail(string(log), 4000), Verdict: verdict(string(log))}
	if f.Note != "" {
		rec.Tail = "note: " + f.Note + "\n" + rec.Tail
	}
	return rec, true, nil
}

var verdictRE = regexp.MustCompile(`(?m)^\s*\**VERDICT:\s*(GO|BLOCK)\b`)

// verdict is the last VERDICT line of the log, or "".
func verdict(log string) string {
	ms := verdictRE.FindAllStringSubmatch(log, -1)
	if len(ms) == 0 {
		return ""
	}
	return ms[len(ms)-1][1]
}

func tail(s string, n int) string {
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}

func (l *Local) finish(ctx context.Context, m meta, exit string) final {
	f := final{ExitCode: exit}
	if m.Branch == "" { // a review run publishes nothing
		return f
	}
	wt := filepath.Join(l.dir(m.Name), "wt")
	env, err := l.gitEnv(ctx)
	if err != nil {
		f.Note = "no git token: " + err.Error()
		return f
	}
	if out, _ := git(ctx, wt, env, "status", "--porcelain"); out != "" { // rescue what the run left uncommitted
		_, _ = git(ctx, wt, env, "add", "-A")
		for _, g := range generated {
			_, _ = git(ctx, wt, env, "reset", "--quiet", "--", g)
		}
		if _, err := git(ctx, wt, env, "diff", "--cached", "--quiet"); err != nil {
			if out, err := git(ctx, wt, env, "commit", "--quiet", "-m", "chore: save uncommitted work from the run"); err == nil {
				f.Rescued = true
			} else {
				f.Note = "rescue commit failed: " + out
			}
		}
	}
	if n, _ := git(ctx, wt, env, "rev-list", "--count", m.Base+"..HEAD"); n == "" || n == "0" {
		f.Note = strings.TrimSpace(f.Note + " no commits to publish")
		return f
	}
	gl := l.Gitleaks
	if gl == "" {
		gl = "gitleaks"
	}
	if out, err := git(ctx, wt, env, "-c", "alias.leaks=!"+gl+" git --no-banner --redact --log-opts="+m.Base+"..HEAD .", "leaks"); err != nil {
		f.Note = "gitleaks refused the push: " + tail(out, 300)
		return f
	}
	if out, err := git(ctx, wt, env, "push", "--quiet", "origin", "HEAD:refs/heads/"+m.Branch); err != nil {
		f.Note = "push failed: " + tail(out, 300)
		return f
	}
	f.Pushed = true
	return f
}
