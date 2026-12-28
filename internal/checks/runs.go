// SPDX-License-Identifier: MIT

package checks

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/criteria"
	"github.com/20041540MichaelKelly/seaworthy/internal/gitx"
	"github.com/20041540MichaelKelly/seaworthy/internal/policy"
	"github.com/20041540MichaelKelly/seaworthy/internal/rename"
)

// ---- What the tests say, before and after ----

var testFile = regexp.MustCompile(`(?i)(\.(test|spec|cy)\.[cm]?[jt]sx?$|_test\.(go|py|rb|exs|dart)$|_spec\.rb$|(^|/)test_[^/]+\.py$|(^|/)conftest\.py$|(^|/)(__tests__|__mocks__|__snapshots__|tests?|spec|e2e|cypress|testdata|fixtures)/|Tests?\.(java|kt|scala|cs|php|swift)$|\.feature$)`)

var source = regexp.MustCompile(`\.([cm]?[jt]sx?|py|go)$`)

// runs is each test's outcome on the old code, on the new code, and for the
// tests as they were before this change, on the new code. Only names and
// imports are updated in those: what they expect is never touched.
type runs struct {
	before, after []criteria.Case

	original []criteria.Case     // outcome of the tests as they were
	carried  map[string]bool     // test files that were put back as they were
	renamed  []rename.Rename     // names followed from old to new
	moved    map[string]string   // files followed from old place to new
	lost     []string            // names the old tests use that have no clear successor
	mentions map[string][]string // renamed and lost names, by the test file that uses them
}

// tested works the runs out once for all checks on this pull request.
func (e *evidence) tested() (runs, error) {
	if !e.ran {
		e.ran = true
		e.runs, e.runErr = e.work()
	}
	return e.runs, e.runErr
}

func (e *evidence) work() (r runs, err error) {
	if e.Policy.Results == nil {
		return r, errors.New("no way to read each test's result; set results in " + policy.File)
	}
	ruled, over := ruledTests(e.Repo, e.Head), e.originals(&r)
	if len(over) > 0 {
		for f, b := range ruled {
			if _, ok := over[f]; !ok {
				over[f] = b
			}
		}
	}
	if e.known(r, over) {
		return r, nil
	}
	with := e.Context
	if p := e.narrow(r, over); p != nil {
		with.Policy, with.Shared = p, nil // a part of the tests is no use to the next pull request
	}
	// The three are run at the same time, each in its own checkout. Tests that
	// cannot run beside each other fail for it, all but one, so a failure that not
	// all of them had is not believed until that run has been done again alone.
	var after, original error
	var others sync.WaitGroup
	start := func(cs *[]criteria.Case, err *error, sha string, over map[string][]byte) {
		others.Add(1)
		go func() { defer others.Done(); *cs, *err = with.on(sha, over) }()
	}
	start(&r.after, &after, e.Head, ruled)
	if len(over) > 0 {
		start(&r.original, &original, e.Head, over)
	}
	r.before, err = with.Shared.onBase(e.Base, func() ([]criteria.Case, error) {
		old := ruledTests(e.Repo, e.Base)
		cs, err := with.on(e.Base, old)
		others.Wait()
		if err != nil || some(cs, r.after) || len(over) > 0 && some(cs, r.original) {
			return with.on(e.Base, old)
		}
		return cs, nil
	})
	others.Wait()
	if err != nil {
		return r, fmt.Errorf("on the base branch: %w", err)
	}
	if after != nil || some(r.after, r.before) || len(over) > 0 && some(r.after, r.original) {
		if r.after, err = with.on(e.Head, ruled); err != nil {
			return r, err
		}
	}
	if len(over) == 0 {
		r.original = r.after
	} else if original != nil || some(r.original, r.after) || some(r.original, r.before) {
		if r.original, err = with.on(e.Head, over); err != nil {
			return r, fmt.Errorf("with the original tests: %w", err)
		}
	}
	return r, nil
}

// known says whether Watertight has already settled all that these runs could
// tell. It has when every test passes, and so do the ones this change edited as
// they were before. What is left to learn is which test keeps which promise, so
// that is asked only where promises are kept.
func (e *evidence) known(r runs, over map[string][]byte) bool {
	return e.said("tests") == "pass" && len(e.Policy.Projects()) == 0 &&
		(len(over) == 0 || e.said("locked") == "pass" && len(r.renamed)+len(r.lost)+len(r.moved) == 0)
}

// said is how one of Watertight's questions came out.
func (e *evidence) said(gate string) string {
	if e.proof != nil {
		for _, g := range e.proof.Gates {
			if g.ID == gate {
				return g.Status
			}
		}
	}
	return ""
}

var (
	runnable = regexp.MustCompile(`\.(test|spec)\.[cm]?[jt]sx?$|(^|/)test_[^/]+\.py$|_test\.py$`)
	takes    = regexp.MustCompile(`^(npx --no-install vitest run --reporter=junit |python3 -m pytest -q --junitxml=)`) // files to run, at the end
)

// quoted lists files for a shell command.
func quoted(files []string) (s string) {
	for _, f := range files {
		s += " '" + strings.ReplaceAll(f, "'", `'\''`) + "'"
	}
	return s
}

// narrow returns a policy that runs only the edited test files, for when every
// test is known to pass and what is left to learn is which of the edited ones
// would not have. It returns nil when others could be affected too.
func (e *evidence) narrow(r runs, over map[string][]byte) *policy.Policy {
	if e.said("tests") != "pass" || len(e.Policy.Projects()) > 0 || len(over) == 0 || len(r.renamed)+len(r.lost)+len(r.moved) > 0 || !takes.MatchString(e.Policy.Results.Run) {
		return nil
	}
	p, res := *e.Policy, *e.Policy.Results
	for _, f := range keys(over) {
		if over[f] == nil || !runnable.MatchString(f) {
			return nil
		}
	}
	res.Run += quoted(keys(over))
	p.Results = &res
	return &p
}

// some says whether something fails in one run that did not fail in the other.
func some(cs, other []criteria.Case) bool {
	fails := map[string]bool{}
	for _, c := range other {
		fails[c.Name] = fails[c.Name] || c.State == "fail"
	}
	for _, c := range cs {
		if c.State == "fail" && !fails[c.Name] {
			return true
		}
	}
	return false
}

// originals finds the tests this change could have altered or cut off from the
// code, and returns them as they were, able to find the code again.
func (e *evidence) originals(r *runs) map[string][]byte {
	status, _ := e.Repo.Git("diff", "--name-status", "-M50%", "-z", e.Base+"..."+e.Head)
	r.moved, r.carried, r.mentions = map[string]string{}, map[string]bool{}, map[string][]string{}
	gone, movedTests := map[string]bool{}, map[string]string{}
	f := strings.Split(status, "\x00")
	var changed []rename.File
	add := func(old, now string) {
		if !source.MatchString(old + now) { // neither side is source
			return
		}
		x := rename.File{OldPath: old, Path: now}
		if b, ok := e.Repo.Show(e.Base, old); ok && old != "" {
			x.Before = string(b)
		}
		if b, ok := e.Repo.Show(e.Head, now); ok && now != "" {
			x.After = string(b)
		}
		changed = append(changed, x)
	}
	for i := 0; i+1 < len(f); {
		switch f[i][:min(1, len(f[i]))] {
		case "R", "C":
			if i+2 >= len(f) {
				i = len(f)
				continue
			}
			old, now := f[i+1], f[i+2]
			if f[i][0] == 'R' {
				gone[old] = true
				if testFile.MatchString(old) {
					movedTests[old] = now
				} else {
					r.moved[old] = now
				}
			}
			add(old, now)
			i += 3
		case "D":
			gone[f[i+1]] = true
			add(f[i+1], f[i+1])
			i += 2
		default:
			add(f[i+1], f[i+1])
			i += 2
		}
	}

	// Every test file on the base branch, because a rename can break one the change never touched.
	list, _ := e.Repo.Git("ls-tree", "-r", "-z", "--name-only", e.Base)
	tests := map[string]string{}
	for _, p := range strings.Split(list, "\x00") {
		if testFile.MatchString(p) && source.MatchString(p) {
			if b, ok := e.Repo.Show(e.Base, p); ok && len(b) < 1<<20 {
				tests[p] = string(b)
			}
		}
	}
	var code, edited []rename.File
	for _, x := range changed {
		if testFile.MatchString(x.OldPath) || testFile.MatchString(x.Path) {
			edited = append(edited, x)
		} else {
			code = append(code, x)
		}
	}
	r.renamed, r.lost = rename.Find(rename.Sources{Changed: code, Tests: tests, Edited: edited, Callers: func(name string) []rename.File {
		out, _ := e.Repo.Git("grep", "-l", "-z", "-w", "-F", "-e", name, e.Base, "--")
		var fs []rename.File
		for _, p := range strings.Split(out, "\x00") {
			p = strings.TrimPrefix(p, e.Base+":")
			if p == "" || testFile.MatchString(p) || !source.MatchString(p) {
				continue
			}
			x := rename.File{Path: p, OldPath: p}
			if n := r.moved[p]; n != "" {
				x.Path = n
			}
			if b, ok := e.Repo.Show(e.Head, x.Path); ok {
				x.After = string(b)
			}
			fs = append(fs, x)
		}
		return fs
	}})

	over := map[string][]byte{}
	touched := map[string]bool{}
	for _, p := range e.files {
		touched[p] = true
	}
	for p, text := range tests {
		now := rename.Carry(p, text, r.renamed, r.moved)
		for _, n := range append(append([]string(nil), r.lost...), olds(r.renamed)...) {
			if rename.Uses(text, n) {
				r.mentions[p] = append(r.mentions[p], n)
			}
		}
		if !touched[p] && now == text {
			continue
		}
		if at := movedTests[p]; at != "" { // put it back, and take the edited copy away
			over[at] = nil
		}
		over[p], r.carried[p] = []byte(now), true
	}
	if len(over) == 0 {
		return nil
	}
	// A new test may carry a promise's number and say something softer. It has
	// no say in whether the promise holds.
	projects := e.Policy.Projects()
	promised := map[string]bool{}
	for _, t := range tests {
		for _, id := range criteria.IDs(t, projects) {
			promised[id] = true
		}
	}
	for _, p := range e.files {
		if tests[p] != "" || !testFile.MatchString(p) {
			continue
		}
		b, ok := e.Repo.Show(e.Head, p)
		for _, id := range criteria.IDs(string(b), projects) {
			if ok && promised[id] {
				over[p] = nil
			}
		}
	}
	return over
}

func olds(rs []rename.Rename) (out []string) {
	for _, r := range rs {
		out = append(out, r.Old)
	}
	return
}

// on runs the tests on a commit, after laying other versions of files over it.
func (c Context) on(sha string, over map[string][]byte) ([]criteria.Case, error) {
	wt, done, err := c.Repo.Worktree(sha)
	if err != nil {
		return nil, err
	}
	defer done()
	if err := write(wt.Dir, over); err != nil {
		return nil, err
	}
	if err := PreparePython(wt.Dir, c.Policy); err != nil {
		return nil, err
	}
	if err := Prepare(wt.Dir, c.Modules, c.Policy); err != nil {
		return nil, err
	}
	return results(wt.Dir, *c.Policy.Results, c.limit())
}

// Prepare gives a checkout its Node packages. It borrows the ones already
// installed when they are for the same versions, and fetches them otherwise.
func Prepare(dir, modules string, p *policy.Policy) error {
	at := func(root string) func(string) ([]byte, bool) {
		return func(f string) ([]byte, bool) { b, err := os.ReadFile(filepath.Join(root, f)); return b, err == nil }
	}
	there := filepath.Join(dir, "node_modules")
	for _, d := range packageDirs(dir) { // borrowed for the merge before this one
		n := filepath.Join(d, "node_modules")
		if _, err := os.Stat(filepath.Join(n, borrowed)); err == nil {
			os.RemoveAll(n)
		}
	}
	same := modules != ""
	for _, f := range []string{"package.json", "package-lock.json", "pnpm-lock.yaml", "yarn.lock"} {
		if modules == "" {
			break
		}
		a, _ := at(dir)(f)
		b, _ := at(filepath.Dir(modules))(f)
		same = same && bytes.Equal(a, b)
	}
	if err := install(dir, modules, there, same, p, at); err != nil {
		return err
	}
	return runPrepareSteps(dir, p)
}

func install(dir, modules, there string, same bool, p *policy.Policy, at func(string) func(string) ([]byte, bool)) error {
	if modules != "" && (same || !p.Auto) {
		if len(p.Prepare) > 0 {
			// Prepare steps such as prisma generate write into node_modules, so the borrowed copy must not be shared.
			return borrowCopy(modules, there, p)
		}
		return borrow(filepath.Dir(modules), dir)
	}
	if !p.Auto {
		return nil
	}
	cmd := policy.Install(at(dir))
	if cmd == "" {
		return nil
	}
	res, err := gitx.Run(dir, minutes(p), []string{"CI=true"}, "sh", "-c", cmd)
	if err == nil && (res.Code != 0 || res.TimedOut) {
		err = fmt.Errorf("its packages could not be installed: `%s` ended with code %d: %s", cmd, res.Code, tail(res.Err))
	}
	return err
}

const borrowed = ".seaworthy-borrowed"

// packageDirs lists the folders of a checkout that hold a package.json.
func packageDirs(root string) (out []string) {
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && (d.Name() == "node_modules" || d.Name() == ".git") {
			return filepath.SkipDir
		}
		if d.Name() == "package.json" {
			out = append(out, filepath.Dir(p))
		}
		return nil
	})
	return
}

// borrow makes the packages installed in one checkout usable from another.
// Each is linked on its own, because a repository's own packages are links in
// there too. Those have to lead to this checkout's copy: linking the whole
// folder would test a pull request against the shared code it was meant to change.
func borrow(from, to string) error {
	for _, d := range packageDirs(to) {
		rel, err := filepath.Rel(to, d)
		if err != nil {
			return err
		}
		src := filepath.Join(from, rel, "node_modules")
		if st, err := os.Stat(src); err != nil || !st.IsDir() {
			continue
		}
		dst := filepath.Join(d, "node_modules")
		if _, err := os.Lstat(dst); err == nil {
			continue // it brought its own
		}
		if err := linkEach(from, src, dst); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dst, borrowed), nil, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func linkEach(root, src, dst string) error {
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	es, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range es {
		s, d := filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())
		if strings.HasPrefix(e.Name(), "@") && e.IsDir() {
			if err := linkEach(root, s, d); err != nil {
				return err
			}
			continue
		}
		to := s
		if e.Type()&os.ModeSymlink != 0 {
			real, err := filepath.EvalSymlinks(s)
			if err != nil {
				continue // a link to nothing is no use here either
			}
			top, err := filepath.EvalSymlinks(root)
			if err != nil {
				return err
			}
			if in, err := filepath.Rel(top, real); err == nil && !strings.HasPrefix(in, "..") && !strings.Contains("/"+filepath.ToSlash(in)+"/", "/node_modules/") {
				if t, err := os.Readlink(s); err == nil && !filepath.IsAbs(t) {
					to = t // one of the repository's own packages: the same link, from here
				}
			}
		}
		if err := os.Symlink(to, d); err != nil {
			return err
		}
	}
	return nil
}

func borrowCopy(modules, there string, p *policy.Policy) error {
	if err := os.RemoveAll(there); err != nil { // a copy left by the merge before this one
		return err
	}
	res, err := gitx.Run(filepath.Dir(there), minutes(p), nil, "cp", "-a", modules, there)
	if err == nil && (res.Code != 0 || res.TimedOut) {
		err = fmt.Errorf("node_modules could not be copied for the prepare steps: cp ended with code %d: %s", res.Code, tail(res.Err))
	}
	return err
}

// runPrepareSteps builds files git does not track, such as a shared package or a generated client.
func runPrepareSteps(dir string, p *policy.Policy) error {
	for _, cmd := range p.Prepare {
		res, err := gitx.Run(dir, minutes(p), []string{"CI=true"}, "sh", "-c", cmd)
		if err != nil {
			return err
		}
		if res.Code != 0 || res.TimedOut {
			return fmt.Errorf("prepare step `%s` ended with code %d: %s", cmd, res.Code, tail(res.Err))
		}
	}
	return nil
}

func minutes(p *policy.Policy) time.Duration { return time.Duration(max(1, p.Minutes)) * time.Minute }

// results runs the project's tests in dir and reads each one's outcome.
func results(dir string, g policy.Results, limit time.Duration) ([]criteria.Case, error) {
	found := func() []string {
		m, _ := filepath.Glob(filepath.Join(dir, g.File))
		return m
	}
	if g.File != "" { // a report committed to the repository is not a result
		for _, f := range found() {
			os.Remove(f)
		}
	}
	res, err := gitx.Run(dir, limit, []string{"CI=true"}, "sh", "-c", g.Run)
	if err != nil {
		return nil, err
	}
	if res.TimedOut {
		return nil, fmt.Errorf("the tests did not finish within %s", limit)
	}
	if g.File == "" {
		cs, err := criteria.Parse([]byte(res.Out))
		if err != nil {
			err = fmt.Errorf("%w (the command ended with code %d: %s)", err, res.Code, tail(res.Err))
		}
		return cs, err
	}
	var out []criteria.Case
	fs := found()
	if len(fs) == 0 {
		return nil, fmt.Errorf("no report at %s (the command ended with code %d: %s)", g.File, res.Code, tail(res.Err))
	}
	for _, f := range fs {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		cs, err := criteria.Parse(b)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Base(f), err)
		}
		out = append(out, cs...)
	}
	return out, nil
}

// Failing lists the promises that no longer hold in dir, in words.
func Failing(dir string, p *policy.Policy) []string {
	if len(p.Projects()) == 0 || p.Results == nil {
		return nil
	}
	cs, err := results(dir, *p.Results, time.Duration(max(1, p.Minutes))*time.Minute)
	if err != nil {
		return nil
	}
	var out []string
	for _, c := range cs {
		if ids := criteria.IDs(c.Name, p.Projects()); c.State == "fail" && len(ids) > 0 {
			out = append(out, ids[0]+" stops being true: "+said(c.Name))
		}
	}
	sort.Strings(out)
	return out
}

// said turns a test name into the promise it makes.
func said(name string) string {
	s := criteria.Plain(name)
	s = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "test "))
	return strings.TrimSpace(strings.ReplaceAll(s, "_", " "))
}

// upset is one old test that passed before and does not pass now.
type upset struct {
	name, why string
	unsure    bool // it could not find the code, so it says nothing either way
}

// upsets takes the tests as they were, and lists those that no longer pass.
func (r runs) upsets() (out []upset) {
	now := map[string]criteria.Case{}
	for _, c := range r.original {
		if old, dup := now[c.Name]; !dup || old.State != "fail" {
			now[c.Name] = c
		}
	}
	seen := map[string]bool{}
	for _, b := range r.before {
		c, ran := now[b.Name]
		if b.State != "pass" || seen[b.Name] || ran && c.State == "pass" {
			continue
		}
		seen[b.Name] = true
		out = append(out, upset{b.Name, c.Why, !ran || c.State == "skip" || missing.MatchString(c.Why)})
	}
	return
}

// missing is what a runner says when a test cannot find the code it is about.
var missing = regexp.MustCompile(`(?i)(is not a function|is not defined|is not a constructor|does not provide an export|cannot find module|has no attribute|cannot import name|no module named|undefined: |NameError|ImportError|ModuleNotFound|AttributeError)`)

// lostIn names what a test file needs and can no longer find.
func (r runs) lostIn(file string) string {
	var out []string
	for _, n := range r.mentions[file] {
		for _, l := range r.lost {
			if n == l {
				out = append(out, "`"+n+"`")
			}
		}
	}
	return strings.Join(out, " and ")
}

// followed says which names and files the original tests were pointed at.
func (r runs) followed(file string) string {
	var out []string
	for _, x := range r.renamed {
		for _, n := range r.mentions[file] {
			if n == x.Old {
				out = append(out, "`"+x.Old+"` is now `"+x.New+"`")
			}
		}
	}
	return strings.Join(out, " and ")
}
