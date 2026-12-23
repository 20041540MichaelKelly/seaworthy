// SPDX-License-Identifier: MIT

package ruling

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/criteria"
	"github.com/20041540MichaelKelly/seaworthy/internal/gitx"
)

// Disk is a checkout.
type Disk string

func (d Disk) Show(p string) ([]byte, bool) {
	b, err := os.ReadFile(filepath.Join(string(d), filepath.FromSlash(p)))
	return b, err == nil
}

func (d Disk) List(dir string) (out []string) {
	es, _ := os.ReadDir(filepath.Join(string(d), filepath.FromSlash(dir)))
	for _, e := range es {
		if !e.IsDir() {
			out = append(out, e.Name())
		}
	}
	return
}

// Commit is the repository as it was at one commit.
type Commit struct {
	Repo gitx.Repo
	SHA  string
}

func (c Commit) Show(p string) ([]byte, bool) { return c.Repo.Show(c.SHA, p) }

func (c Commit) List(dir string) (out []string) {
	at := c.SHA + ":"
	if dir = path.Clean(dir); dir != "." {
		at += dir
	}
	s, err := c.Repo.Git("ls-tree", "-z", "--name-only", at)
	if err != nil {
		return nil
	}
	return strings.FieldsFunc(s, func(r rune) bool { return r == 0 })
}

// Next is the first number no branch has used. Two branches that each rule on
// something would otherwise both start from the same one.
func Next(root string) int {
	r, top := gitx.Repo{Dir: root}, 0
	see := func(names []string) {
		for _, n := range names {
			if fileName.MatchString(n) {
				top = max(top, number(strings.TrimSuffix(n, ".json")))
			}
		}
	}
	see(Disk(root).List(Dir))
	refs, _ := r.Git("for-each-ref", "--format=%(objectname)", "refs/heads", "refs/remotes")
	seen := map[string]bool{}
	for _, sha := range strings.Fields(refs) {
		if !seen[sha] {
			seen[sha] = true
			see(Commit{r, sha}.List(Dir))
		}
	}
	return top + 1
}

// There says whether a function is still where a ruling says it is.
func There(t Tree, p Place) bool {
	b, ok := t.Show(p.File)
	return ok && regexp.MustCompile(`(^|[^\w$])`+regexp.QuoteMeta(p.Function)+`($|[^\w$])`).Match(b)
}

// Save writes a set and its tests into a checkout.
func Save(root string, s *Set) ([]string, error) {
	at := Dir + "/" + s.Key + ".json"
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := put(root, at, append(b, '\n')); err != nil {
		return nil, err
	}
	wrote, err := Restore(root)
	return append([]string{at}, wrote...), err
}

// Restore writes every ruling's test as the ruling has it, and removes tests
// for rulings that have been replaced. It returns the files it changed.
func Restore(root string) ([]string, error) {
	t := Disk(root)
	sets, bad := Load(t)
	if len(bad) > 0 {
		return nil, errors.Join(bad...)
	}
	want := Tests(t, sets)
	var changed []string
	for f, text := range want {
		if b, ok := t.Show(f); !ok || string(b) != text {
			if err := put(root, f, []byte(text)); err != nil {
				return changed, err
			}
			changed = append(changed, f)
		}
	}
	for _, s := range sets { // every ruling in the file was replaced
		for _, r := range s.Rulings {
			f := s.TestFile(s.At(r))
			if _, ok := t.Show(f); ok && want[f] == "" {
				if err := os.Remove(filepath.Join(root, filepath.FromSlash(f))); err != nil {
					return changed, err
				}
				changed = append(changed, f)
			}
		}
	}
	sort.Strings(changed)
	return changed, nil
}

func put(root, p string, b []byte) error {
	at := filepath.Join(root, filepath.FromSlash(p))
	if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
		return err
	}
	return os.WriteFile(at, b, 0o644)
}

// Held is one ruling and whether the code in a checkout keeps it.
type Held struct {
	ID   string
	Set  *Set
	Rule Ruling
	By   string // the ruling that replaced it, if one has
	OK   bool
	Why  string
}

// Hold runs the test of every ruling in force, and nothing else.
func Hold(root string) (out []Held, restored []string, err error) {
	t := Disk(root)
	sets, bad := Load(t)
	if len(bad) > 0 {
		return nil, nil, errors.Join(bad...)
	}
	if len(sets) == 0 {
		return nil, nil, nil
	}
	if restored, err = Restore(root); err != nil {
		return nil, nil, err
	}
	type home struct {
		dir string
		r   Runner
	}
	groups := map[home][]string{}
	for f := range Tests(t, sets) {
		d, r := Home(t, f)
		groups[home{d, r}] = append(groups[home{d, r}], f)
	}
	var cs []criteria.Case
	said := map[string]string{} // what a runner said when it could not even start
	for h, fs := range groups {
		sort.Strings(fs)
		got, why := results(root, h.dir, h.r, fs)
		cs = append(cs, got...)
		for _, f := range fs {
			said[f] = why
		}
	}
	by, ended := criteria.ByCriterion(cs, []string{Project}), Ended(sets)
	for _, s := range sets {
		for _, r := range s.Rulings {
			id := s.ID(r)
			h := Held{ID: id, Set: s, Rule: r, By: ended[id], OK: by[id].OK(), Why: by[id].Why}
			if p := s.At(r); h.By == "" && !h.OK && !There(t, p) {
				h.Why = fmt.Sprintf("there is no %s in %s", p.Function, p.File)
			} else if h.By == "" && !by[id].Any() {
				h.Why = said[s.TestFile(p)]
			}
			out = append(out, h)
		}
	}
	return out, restored, nil
}

func results(root, dir string, r Runner, files []string) ([]criteria.Case, string) {
	tmp, err := os.MkdirTemp("", "seaworthy-")
	if err != nil {
		return nil, err.Error()
	}
	defer os.RemoveAll(tmp)
	var args []string
	env := []string{"CI=true"}
	near := func(f string) string { return relative(dir, f) }
	switch r {
	case GoTest:
		args = []string{"go", "test", "-json", "-run", "^TestRULING_"}
		seen := map[string]bool{}
		for _, f := range files {
			if d := near(path.Dir(f)); !seen[d] {
				seen[d] = true
				args = append(args, d)
			}
		}
	case Vitest:
		args = []string{"npx", "--no-install", "vitest", "run", "--reporter=junit", "--outputFile=" + filepath.Join(tmp, "report.xml")}
	case Jest:
		args = []string{"npx", "--no-install", "jest", "--json", "--runTestsByPath"}
	default:
		args = []string{"node", "--no-warnings", "--experimental-strip-types", "--test", "--test-reporter=junit"}
	}
	if r != GoTest {
		for _, f := range files {
			f = near(f)
			if r == Vitest { // it looks for this text in each path, so "./" finds nothing
				f = strings.TrimPrefix(f, "./")
			}
			args = append(args, f)
		}
	}
	res, err := gitx.Run(filepath.Join(root, filepath.FromSlash(dir)), 5*time.Minute, env, args[0], args[1:]...)
	if err != nil {
		return nil, err.Error()
	}
	if res.TimedOut {
		return nil, "its test did not finish"
	}
	var cs []criteria.Case
	switch r {
	case Jest:
		cs = jest(res.Out)
	case Vitest: // version 5 stopped printing its report
		b, _ := os.ReadFile(filepath.Join(tmp, "report.xml"))
		cs, _ = criteria.Parse(b)
	default:
		cs, _ = criteria.Parse([]byte(res.Out))
	}
	why := gist(res.Err)
	if r == GoTest && res.Err == "" {
		why = goSaid(res.Out)
	}
	for _, c := range cs { // a file that cannot load is one failed test named after the file
		if c.State == "fail" && len(criteria.IDs(c.Name, []string{Project})) == 0 && c.Why != "" {
			why = c.Why
		}
	}
	return cs, why
}

// goSaid finds the compiler's complaint in go test -json.
func goSaid(out string) string {
	var b strings.Builder
	for _, l := range strings.Split(out, "\n") {
		var e struct{ Output string }
		if json.Unmarshal([]byte(l), &e) == nil {
			b.WriteString(e.Output)
		}
	}
	return gist(b.String())
}

func jest(out string) (cs []criteria.Case) {
	var r struct {
		TestResults []struct {
			Message          string
			AssertionResults []struct {
				FullName, Status string
				FailureMessages  []string
			}
		}
	}
	i := strings.Index(out, "{")
	if i < 0 || json.Unmarshal([]byte(out[i:]), &r) != nil {
		return nil
	}
	states := map[string]string{"passed": "pass", "failed": "fail"}
	for _, f := range r.TestResults {
		for _, a := range f.AssertionResults {
			c := criteria.Case{Name: a.FullName, State: states[a.Status]}
			if c.State == "" {
				c.State = "skip"
			}
			if len(a.FailureMessages) > 0 {
				c.Why, _, _ = strings.Cut(a.FailureMessages[0], "\n")
			}
			cs = append(cs, c)
		}
		if len(f.AssertionResults) == 0 && f.Message != "" {
			cs = append(cs, criteria.Case{Name: "a file", State: "fail", Why: gist(f.Message)})
		}
	}
	return
}
