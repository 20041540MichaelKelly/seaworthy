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

// Clash lists the files git cannot merge on its own. Nothing is said when git
// is too old to try without a checkout.
func (r Repo) Clash(a, b string) []string {
	res, err := Run(r.Dir, 2*time.Minute, nil, "git", "merge-tree", "--write-tree", "--name-only", "--no-messages", "-z", a, b)
	if err != nil || res.Code != 1 {
		return nil
	}
	_, list, _ := strings.Cut(res.Out, "\x00")
	var out []string
	for _, f := range strings.Split(list, "\x00") {
		if f != "" {
			out = append(out, f)
		}
	}
	return out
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
	keep(tmp)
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

// PythonHome is the folder a scratch checkout's Python packages are in. The
// file PythonPaths in it lists the folders of the checkout that hold its own
// packages, which come first: they may have been installed for another checkout.
const PythonHome, PythonPaths = ".venv", "seaworthy-paths"

func python(dir string, env []string) []string {
	b, err := os.ReadFile(filepath.Join(dir, PythonHome, PythonPaths))
	if err != nil {
		return env
	}
	var on []string
	for _, p := range strings.Fields(string(b)) {
		on = append(on, filepath.Join(dir, p))
	}
	get := func(name string) string {
		for i := len(env) - 1; i >= 0; i-- {
			if v, ok := strings.CutPrefix(env[i], name+"="); ok {
				return v
			}
		}
		return ""
	}
	sep := string(os.PathListSeparator)
	if had := get("PYTHONPATH"); had != "" {
		on = append([]string{had}, on...)
	}
	return append(env, "PATH="+filepath.Join(dir, PythonHome, "bin")+sep+get("PATH"), "PYTHONPATH="+strings.Join(on, sep), "PYTHONHOME=", "VIRTUAL_ENV="+filepath.Join(dir, PythonHome))
}

var (
	pinnedManager = regexp.MustCompile(`"packageManager"\s*:\s*"(yarn|pnpm)@(\d+)`)
	shims         struct {
		sync.Once
		dir string
	}
)

// manager lets a project have the Yarn or pnpm its package.json names. The Yarn
// most machines have is version 1, which stops when it sees a newer one named,
// and GitHub's runners have no pnpm at all. Corepack comes with Node and
// fetches the right one. Nothing is changed on the machine itself.
func manager(dir string, env []string) []string {
	var m [][]byte
	for d := dir; m == nil; d = filepath.Dir(d) {
		b, _ := os.ReadFile(filepath.Join(d, "package.json"))
		m = pinnedManager.FindSubmatch(b)
		_, root := os.Stat(filepath.Join(d, ".git"))
		if _, own := os.Stat(filepath.Join(d, ".yarn", "releases")); own == nil || m == nil && (root == nil || d == filepath.Dir(d)) {
			return env // it brings its own, or names none
		}
	}
	if _, err := exec.LookPath(string(m[1])); err == nil && (string(m[1]) != "yarn" || string(m[2]) == "1") {
		return env // pnpm fetches the named version of itself
	}
	shims.Do(func() {
		corepack := []string{"corepack"}
		if _, err := exec.LookPath("corepack"); err != nil { // Node stopped bringing it along with version 25
			corepack = []string{"npx", "--yes", "corepack@0.37.0"}
		}
		d, err := os.MkdirTemp("", "seaworthy-")
		if err != nil {
			return
		}
		keep(d)
		if exec.Command(corepack[0], append(corepack[1:], "enable", "--install-directory", d)...).Run() == nil {
			shims.dir = d
		}
	})
	if shims.dir == "" {
		return env
	}
	path := os.Getenv("PATH")
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			path = v
		}
	}
	return append(env, "PATH="+shims.dir+string(os.PathListSeparator)+path, "COREPACK_ENABLE_DOWNLOAD_PROMPT=0", "COREPACK_ENABLE_AUTO_PIN=0", "COREPACK_ENABLE_STRICT=0")
}

// Tidy removes what was made for the whole run.
func Tidy() {
	if shims.dir != "" {
		os.RemoveAll(shims.dir)
	}
}

// live is what is running and what was made, so that being stopped half way
// leaves neither behind.
var live struct {
	sync.Mutex
	groups map[int]bool
	made   []string
	over   bool // told to stop, so nothing more is to be started or made
}

var errStopped = errors.New("told to stop")

func keep(dir string) {
	live.Lock()
	defer live.Unlock()
	live.made = append(live.made, dir)
	if live.over {
		os.RemoveAll(dir)
	}
}

// end asks process groups to stop, and then makes them. Asking first matters:
// a tool may have started others in groups of their own, and has to stop those.
func end(groups []int) {
	for _, g := range groups {
		syscall.Kill(-g, syscall.SIGTERM)
	}
	for i := 0; i < 20; i++ {
		left := false
		for _, g := range groups {
			left = left || syscall.Kill(-g, 0) == nil
		}
		if !left {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	for _, g := range groups {
		syscall.Kill(-g, syscall.SIGKILL)
	}
}

// Stop ends everything Run started and removes every scratch clone.
func Stop() {
	live.Lock()
	live.over = true
	var groups []int
	for g := range live.groups {
		groups = append(groups, g)
	}
	made := live.made
	live.Unlock()
	end(groups)
	for _, d := range made {
		for i := 0; os.RemoveAll(d) != nil && i < 20; i++ { // something was still being written there
			time.Sleep(50 * time.Millisecond)
		}
	}
}

var ours = regexp.MustCompile(`^seaworthy-(watch-)?\d+$`)

// Sweep removes scratch clones that a run which was killed outright left
// behind. None of them is meant to last more than a few minutes.
func Sweep() {
	old, _ := filepath.Glob(filepath.Join(os.TempDir(), "seaworthy-*"))
	for _, d := range old {
		if st, err := os.Stat(d); err == nil && ours.MatchString(filepath.Base(d)) && st.IsDir() && time.Since(st.ModTime()) > 24*time.Hour {
			os.RemoveAll(d)
		}
	}
}

// Run executes a command with credentials removed. The whole process group is
// killed on timeout, so a test that starts a server cannot outlive it.
func Run(dir string, limit time.Duration, env []string, name string, args ...string) (Result, error) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	c := exec.CommandContext(ctx, name, args...)
	c.Dir, c.Env = dir, manager(dir, python(dir, CleanEnv(append(env, "PYTHONDONTWRITEBYTECODE=1")...)))
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { end([]int{c.Process.Pid}); return nil }
	c.WaitDelay = 5 * time.Second
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	live.Lock()
	err := errStopped
	if !live.over {
		err = c.Start()
	}
	if err == nil {
		if live.groups == nil {
			live.groups = map[int]bool{}
		}
		live.groups[c.Process.Pid] = true
	}
	live.Unlock()
	if err == nil {
		err = c.Wait()
		live.Lock()
		delete(live.groups, c.Process.Pid)
		if live.over {
			err = errStopped
		}
		live.Unlock()
	}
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
