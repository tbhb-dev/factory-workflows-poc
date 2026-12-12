// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

package client

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/runs"
)

func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// launcher makes a bare "origin" with a main branch and a Local whose claude is a script.
func launcher(t *testing.T, claude string) (*Local, string) {
	t.Helper()
	root := t.TempDir()
	origin := filepath.Join(root, "origin.git")
	seed := filepath.Join(root, "seed")
	run(t, root, "git", "init", "--bare", "-b", "main", origin)
	run(t, root, "git", "init", "-b", "main", seed)
	if err := os.WriteFile(filepath.Join(seed, "README"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, seed, "git", "add", ".")
	run(t, seed, "git", "commit", "-m", "init")
	run(t, seed, "git", "push", origin, "main")
	tok := filepath.Join(root, "token")
	_ = os.WriteFile(tok, []byte("secret-token\n"), 0o600)
	bin := filepath.Join(root, "claude")
	_ = os.WriteFile(bin, []byte("#!/bin/bash\n"+claude), 0o755)
	gl := filepath.Join(root, "gitleaks")
	_ = os.WriteFile(gl, []byte("#!/bin/bash\nexit 0\n"), 0o755)
	return &Local{State: filepath.Join(root, "state"), Repo: "o/r", RemoteURL: origin, TokenFile: tok, ClaudeBin: bin, Model: "m",
		RunPath: os.Getenv("PATH"), Gitleaks: gl, Timeout: time.Minute,
		GitToken: func(context.Context) (string, error) { return "x", nil }}, origin
}

func await(t *testing.T, l *Local, id string) runs.Record {
	t.Helper()
	for range 200 {
		rec, done, err := l.Poll(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if done {
			return rec
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("run did not end")
	return runs.Record{}
}

func TestBuildRunPushesItsBranchAndNeverSeesTheGitToken(t *testing.T) {
	l, origin := launcher(t, `echo "$CLAUDE_CODE_OAUTH_TOKEN" > /dev/null
env | grep -q 'x-access-token' && exit 7
echo work > feature.txt && git add feature.txt && git commit -qm "feat: add feature" && echo done
`)
	id, err := l.LaunchRun(context.Background(), runs.Request{Name: "build-1", Profile: runs.ProfileBuild, Branch: "agent/build/5/1", Prompt: "do it"})
	if err != nil {
		t.Fatal(err)
	}
	if again, err := l.LaunchRun(context.Background(), runs.Request{Name: "build-1", Profile: runs.ProfileBuild, Branch: "agent/build/5/1"}); err != nil || again != id {
		t.Errorf("same name must attach: %+v, %v", again, err)
	}
	rec := await(t, l, id.ID)
	if rec.ExitCode != "0" || !rec.Pushed {
		t.Fatalf("record = %+v", rec)
	}
	if got := run(t, origin, "git", "log", "-1", "--format=%s", "agent/build/5/1"); got != "feat: add feature" {
		t.Errorf("origin branch tip = %q", got)
	}
}

func TestBuildRunRescuesUncommittedWork(t *testing.T) {
	l, origin := launcher(t, "echo work > loose.txt\n")
	id, _ := l.LaunchRun(context.Background(), runs.Request{Name: "build-2", Profile: runs.ProfileBuild, Branch: "agent/build/6/1"})
	if rec := await(t, l, id.ID); !rec.Pushed {
		t.Fatalf("record = %+v", rec)
	}
	if got := run(t, origin, "git", "show", "agent/build/6/1:loose.txt"); got != "work" {
		t.Errorf("rescued file = %q", got)
	}
}

func TestBuildRunWithNoCommitsPushesNothing(t *testing.T) {
	l, _ := launcher(t, "echo nothing\n")
	id, _ := l.LaunchRun(context.Background(), runs.Request{Name: "build-3", Profile: runs.ProfileBuild, Branch: "agent/build/7/1"})
	if rec := await(t, l, id.ID); rec.Pushed || !strings.Contains(rec.Tail, "no commits to publish") {
		t.Errorf("record = %+v", rec)
	}
}

func TestReviewRunGivesTheLastVerdictAndPublishesNothing(t *testing.T) {
	l, origin := launcher(t, "echo 'VERDICT: BLOCK'; echo findings; echo '**VERDICT: GO**'\n")
	run(t, origin, "git", "branch", "agent/x", "main")
	id, err := l.LaunchRun(context.Background(), runs.Request{Name: "review-1", Profile: runs.ProfileReview, Ref: "agent/x"})
	if err != nil {
		t.Fatal(err)
	}
	if rec := await(t, l, id.ID); rec.Verdict != "GO" || rec.Pushed || rec.ExitCode != "0" {
		t.Errorf("record = %+v", rec)
	}
}

func TestLaunchRefusals(t *testing.T) {
	l, _ := launcher(t, "true\n")
	for _, r := range []runs.Request{{Name: "../x", Profile: runs.ProfileBuild}, {Name: "ok", Profile: "nope"}} {
		if _, err := l.LaunchRun(context.Background(), r); err == nil {
			t.Errorf("%+v launched", r)
		}
	}
	if err := os.Remove(l.TokenFile); err != nil {
		t.Fatal(err)
	}
	if _, err := l.LaunchRun(context.Background(), runs.Request{Name: "ok", Profile: runs.ProfileBuild, Branch: "b"}); err == nil || strings.Contains(err.Error(), "secret-token") {
		t.Errorf("a missing token file must refuse without naming the token: %v", err)
	}
}
