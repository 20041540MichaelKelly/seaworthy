// SPDX-License-Identifier: MIT

// Package gitx runs git. All judging happens in a scratch clone, so the
// caller's checkout, branches and worktree list are never touched.
package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Repo is a git directory.
type Repo struct{ Dir string }

// Git runs one git command and returns its trimmed output.
func (r Repo) Git(args ...string) (string, error) {
	c := exec.Command("git", append([]string{"-C", r.Dir}, args...)...)
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	if err := c.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = strings.TrimSpace(out.String())
		}
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("git %s: %s", args[0], msg)
	}
	return strings.TrimRight(out.String(), "\n"), nil
}

// Show returns a file at a commit, and whether it exists there.
func (r Repo) Show(sha, path string) ([]byte, bool) {
	c := exec.Command("git", "-C", r.Dir, "show", sha+":"+path)
	b, err := c.Output()
	return b, err == nil
}

// SHA resolves a ref to a commit.
func (r Repo) SHA(ref string) (string, error) {
	return r.Git("rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
}

// Resolve finds a branch locally or on origin.
func (r Repo) Resolve(ref string) (string, error) {
	for _, x := range []string{ref, "origin/" + ref} {
		if s, err := r.SHA(x); err == nil {
			return s, nil
		}
	}
	return "", fmt.Errorf("no branch or commit called %q", ref)
}

// Ancestor reports whether a is contained in b.
func (r Repo) Ancestor(a, b string) bool {
	_, err := r.Git("merge-base", "--is-ancestor", a, b)
	return err == nil
}

// Changed lists files a branch changes, compared with where it left the base.
func (r Repo) Changed(base, head string) ([]string, error) {
	out, err := r.Git("diff", "--name-only", "--no-renames", "-z", base+"..."+head)
	if err != nil {
		return nil, err
	}
	return strings.FieldsFunc(out, func(c rune) bool { return c == 0 }), nil
}

// Scratch makes a throwaway clone that borrows the source's objects.
func Scratch(src string) (Repo, func(), error) {
	s := Repo{src}
	top, err := s.Git("rev-parse", "--show-toplevel")
	if err != nil {
		return Repo{}, nil, err
	}
	if sh, _ := s.Git("rev-parse", "--is-shallow-repository"); sh == "true" {
		return Repo{}, nil, errors.New("this is a shallow clone; fetch full history first (actions/checkout: fetch-depth: 0)")
	}
	return borrow(top)
}

// Fork makes a second throwaway clone of a scratch clone. Git cannot safely
// add worktrees to one repository from several processes at once, and
// Watertight adds its own, so work done in parallel gets a clone each.
func (r Repo) Fork() (Repo, func(), error) { return borrow(r.Dir) }

func borrow(top string) (Repo, func(), error) {
	tmp, err := os.MkdirTemp("", "seaworthy-")
	if err != nil {
		return Repo{}, nil, err
	}
	done := func() { os.RemoveAll(tmp) }
	dir := filepath.Join(tmp, "repo")
	if out, err := exec.Command("git", "clone", "-q", "--shared", "--no-checkout", top, dir).CombinedOutput(); err != nil {
		done()
		return Repo{}, nil, fmt.Errorf("git clone: %s", out)
	}
	r := Repo{dir}
	for _, kv := range [][2]string{{"user.name", "seaworthy"}, {"user.email", "seaworthy@localhost"}, {"commit.gpgsign", "false"}, {"core.hooksPath", "/dev/null"}, {"gc.auto", "0"}, {"advice.detachedHead", "false"}} {
		if _, err := r.Git("config", kv[0], kv[1]); err != nil {
			done()
			return Repo{}, nil, err
		}
	}
	return r, done, nil
}

// Branch points a branch in the scratch clone at a commit.
func (r Repo) Branch(name, sha string) error {
	_, err := r.Git("update-ref", "refs/heads/"+name, sha)
	return err
}

var adding sync.Mutex // git cannot add two worktrees to one repository at once

// Worktree checks a commit out beside the scratch clone.
func (r Repo) Worktree(sha string) (Repo, func(), error) {
	d, err := os.MkdirTemp(filepath.Dir(r.Dir), "wt-")
	if err != nil {
		return Repo{}, nil, err
	}
	adding.Lock()
	defer adding.Unlock()
	if _, err := r.Git("worktree", "add", "--detach", "--force", d, sha); err != nil {
		return Repo{}, nil, err
	}
	return Repo{d}, func() {
		adding.Lock()
		defer adding.Unlock()
		r.Git("worktree", "remove", "--force", d)
	}, nil
}

var secretish = regexp.MustCompile(`(?i)(token|secret|password|passwd|credential|api_?key|private_?key)`)

// CleanEnv blanks credentials before anything that may run pull request code.
// They stay set but empty, because yarn and npm fail on an unset ${VAR} in .npmrc.
func CleanEnv(extra ...string) []string {
	var env []string
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); secretish.MatchString(name) {
			env = append(env, name+"=")
		} else {
			env = append(env, kv)
		}
	}
	return append(env, extra...)
}

// Result is what a command did.
type Result struct {
	Out, Err string
	Code     int
	TimedOut bool
}

// Run executes a command with credentials removed. The whole process group is
// killed on timeout, so a test that starts a server cannot outlive it.
func Run(dir string, limit time.Duration, env []string, name string, args ...string) (Result, error) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	c := exec.CommandContext(ctx, name, args...)
	c.Dir, c.Env = dir, CleanEnv(env...)
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
	c.WaitDelay = 5 * time.Second
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	err := c.Run()
	res := Result{Out: out.String(), Err: errb.String(), TimedOut: ctx.Err() != nil}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		res.Code, err = ee.ExitCode(), nil
	}
	if res.TimedOut {
		res.Code, err = -1, nil
	}
	return res, err
}
