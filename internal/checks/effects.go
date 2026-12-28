// SPDX-License-Identifier: MIT

package checks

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
	"sync"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/effects"
	"github.com/20041540MichaelKelly/seaworthy/internal/gitx"
	"github.com/20041540MichaelKelly/seaworthy/internal/kind"
	"github.com/20041540MichaelKelly/seaworthy/internal/model"
	"github.com/20041540MichaelKelly/seaworthy/internal/rename"
)

// ---- Effects: what else did it change? ----

const mostFiles = 400

var crashed = regexp.MustCompile(`panic: |panic\(nil\)|fatal error: `)

var errUnreached = errors.New("no test reaches the code it edits or anything that uses it")

var (
	prose  = regexp.MustCompile(`(?i)\.(md|mdx|txt|png|jpe?g|gif|svg|ico|webp|mp4|pdf|woff2?|snap)$|(^|/)(LICENSE|CODEOWNERS|\.gitignore|\.editorconfig)$|^\.github/|^seaworthy\.json$`)
	others = regexp.MustCompile(`\.(rb|java|kt|cs|php|rs|swift|scala)$`)
	pinned = regexp.MustCompile(`(^|/)(package(-lock)?\.json|pnpm-lock\.yaml|yarn\.lock|go\.(mod|sum)|uv\.lock|poetry\.lock|requirements[^/]*\.txt)$`)
)

// sideEffects follows a change to everything that depends on it. The project's
// own tests are run on the old code and the new with every function in reach
// being watched. They are used to exercise the code, not to judge it: a test
// that passes can still show that an answer moved.
func sideEffects(e *evidence) model.Check {
	if e.unsafe != "" {
		return failed("not run, because %s", e.unsafe)
	}
	out := model.Check{}
	c, tests, err := e.change()
	if err != nil {
		return failed("%v", err)
	}
	placed := map[string]bool{} // what other checks answer for
	for _, a := range []string{kind.Screen, kind.Cluster, kind.Deploy, kind.Tests, kind.Prose} {
		for _, f := range e.kind().Files[a] {
			placed[f] = !others.MatchString(f)
		}
	}
	for _, f := range e.files {
		switch {
		case placed[f] || effects.Code(f) || testFile.MatchString(f) || prose.MatchString(f):
		case pinned.MatchString(f):
			out.Blind = append(out.Blind, f+": what its package changes do")
		case others.MatchString(f):
			out.Blind = append(out.Blind, f+": only JavaScript, TypeScript, Go and Python can be followed so far")
		case strings.HasSuffix(f, ".json") && len(c.Changed) > 0:
		default:
			out.Blind = append(out.Blind, f+" is not code this can follow")
		}
	}
	if len(c.Changed) == 0 && len(c.Talk) > 0 {
		out.Status, out.Summary = model.Skipped, "edits only comments"
		return out
	}
	if len(c.Changed) == 0 {
		out.Status, out.Summary = model.Skipped, "edits no existing JavaScript, TypeScript, Go or Python"
		return out
	}
	files := c.Watchable()
	if len(files) == 0 {
		out.Status, out.Summary = model.Skipped, "nothing that depends on it can be watched"
		return out
	}
	if n := len(files) - mostFiles; n > 0 {
		out.Blind = append(out.Blind, fmt.Sprintf("the %d files furthest from the change; the nearest %d were followed", n, mostFiles))
		files = files[:mostFiles]
	}
	before, after, moves, err := e.compare(c, files, tests)
	if err != nil {
		if errors.Is(err, errUnreached) {
			err = errUnreached // on whichever side it was found
		}
		out.Status, out.Summary, out.Final = model.Unknown, err.Error(), errors.Is(err, errUnreached)
		return out
	}
	e.moves = moves
	unseen := c.Unseen(before, after)
	if n := len(unseen); n > 5 {
		out.Blind = append(out.Blind, fmt.Sprintf("%d functions that may use what changed, because no test reaches them. Such as %s and %s", n, strings.Join(unseen[:2], ", "), unseen[2]))
	} else {
		for _, u := range unseen {
			out.Blind = append(out.Blind, u+": it uses what changed, and no test reaches it")
		}
	}
	var far []effects.Move
	var hidden []string // it cannot say what differs, and nobody can judge that
	for _, m := range moves {
		switch {
		case m.Edited:
		case m.Before == m.After:
			hidden = append(hidden, "`"+m.Name+"`")
		default:
			far = append(far, m)
		}
	}
	if n := len(hidden); n > 0 {
		if n > 3 {
			hidden = append(hidden[:3], fmt.Sprintf("%d more", n-3))
		}
		out.Blind = append(out.Blind, "the end of a very long answer, which is not what it was: "+strings.Join(hidden, ", "))
	}
	out.Findings = causes(far)
	n := 0
	for k := range before.Calls {
		if len(after.Calls[c.Key(k)]) > 0 {
			n++
		}
	}
	switch {
	case n == 0:
		out.Final = true
		out.Status, out.Summary = model.Unknown, errUnreached.Error()
		for _, f := range c.Changed {
			if before.Loaded[f] {
				out.Summary = "the tests load the code it edits, but call nothing there that can be watched"
			}
		}
	case len(far) == 0 && len(hidden) > 0:
		out.Summary = "watched " + plural(n, "function") + " in " + plural(len(files), "file") + ", and nothing else moved that can be shown"
	case len(far) == 0:
		out.Summary = "watched " + plural(n, "function") + " in " + plural(len(files), "file") + ", and nothing else moved"
	case len(far) == 1:
		out.Summary = "1 function it does not edit answers differently"
	default:
		out.Summary = fmt.Sprintf("%d functions it does not edit answer differently", len(far))
	}
	return out
}

func made(m effects.Move) bool { return strings.HasSuffix(m.Name, ".__init__") }

func answer(m effects.Move) string {
	name := strings.TrimSuffix(m.Name, ".__init__") // which is how it is called
	short := func(s string, n int) string {
		if r := []rune(s); len(r) > n {
			return string(r[:n-1]) + "…"
		}
		return s
	}
	b, a := m.Before, m.After
	// In Go and Python, what a method is given starts with the object it belongs to.
	method := strings.Contains(m.Name, ".") && !made(m) && (strings.HasSuffix(m.File, ".go") || strings.HasSuffix(m.File, ".py"))
	given := effects.Arguments(m.Given, method, 90)
	const input = "changes its input to "
	turned := strings.HasPrefix(b, input) && strings.HasPrefix(a, input)
	if len(b) > 60 || len(a) > 60 { // say which part of it is not what it was
		x, y := b, a
		if turned {
			x, y = "("+b[len(input):]+")", "("+a[len(input):]+")"
		}
		if ds := effects.Differences(x, y); len(ds) > 0 && ds[0].At != "" {
			return name + "(" + given + ")" + places(ds, turned, method)
		}
	}
	if len(b) > 90 || len(a) > 90 { // show where they part
		i := 0
		for i < len(b) && i < len(a) && b[i] == a[i] {
			i++
		}
		if i > 30 {
			i -= 20
			b, a = "…"+strings.ToValidUTF8(b[i:], ""), "…"+strings.ToValidUTF8(a[i:], "")
		}
	}
	if turned && strings.HasPrefix(b, input) {
		return fmt.Sprintf("%s(%s) turned that into %s and now into %s", name, given, short(b[len(input):], 90), short(a[len(input):], 90))
	}
	return fmt.Sprintf("%s(%s) %s and now %s", name, given, fell("gave", short(b, 90)), fell("gives", short(a, 90)))
}

// fell puts "gives throws Error()" as "throws Error()".
func fell(verb, got string) string {
	for _, w := range [][2]string{{"throws ", "threw "}, {"raises ", "raised "}, {"panics ", "panicked "}} {
		if rest, ok := strings.CutPrefix(got, w[0]); ok {
			if verb == "gave" {
				return w[1] + rest
			}
			return got
		}
	}
	return verb + " " + got
}

// places tells what differs inside a long answer, or inside what was handed in.
func places(ds []effects.Difference, turned, method bool) string {
	var said []string
	for i, d := range ds {
		if i == 2 {
			said = append(said, fmt.Sprintf("%d more", len(ds)-2))
			break
		}
		at := strings.TrimPrefix(d.At, ".")
		if turned && method {
			at = strings.Replace(at, "[0].", "self.", 1)
		}
		was, is := effects.Brief(d.Was, 60), effects.Brief(d.Is, 60)
		switch {
		case was == "":
			said = append(said, fmt.Sprintf("%s is new, %s", at, is))
		case is == "":
			said = append(said, fmt.Sprintf("%s is gone, it was %s", at, was))
		case was == is: // it is long too, and only its name is left of it
			said = append(said, at+" is not what it was")
		default:
			said = append(said, fmt.Sprintf("%s was %s and is now %s", at, was, is))
		}
	}
	how := " gives something else: "
	if turned {
		how = " leaves something else behind: "
	}
	return how + strings.Join(said, "; ")
}

// causes groups what moved by the edit it traces back to: one changed number
// can move a dozen functions, and that is one thing to look at, not twelve.
func causes(far []effects.Move) (out []model.Finding) {
	by, order := map[string][]effects.Move{}, []string{}
	for _, m := range far {
		if by[m.Root] == nil {
			order = append(order, m.Root)
		}
		by[m.Root] = append(by[m.Root], m)
	}
	for _, root := range order {
		ms := by[root]
		sort.SliceStable(ms, func(i, j int) bool { return ms[i].Last && !ms[j].Last })   // the far end says most about the effect
		sort.SliceStable(ms, func(i, j int) bool { return !made(ms[i]) && made(ms[j]) }) // and what an object holds when it is made says least
		what := "This change"
		if root != "" {
			what = "Changing `" + root + "`"
		}
		f := model.Finding{Rule: "side-effect", Level: model.Block, File: ms[0].File,
			Title: what + " also changes `" + ms[0].Name + "`, which it does not edit",
			Fix:   "If that is meant, say so in the pull request. If not, it is a side effect."}
		if made(ms[0]) {
			f.Title = what + " also changes what a new `" + strings.TrimSuffix(ms[0].Name, ".__init__") + "` holds"
		}
		if len(ms) > 1 {
			f.Title = fmt.Sprintf("%s also changes what %d functions give, and it does not edit them", what, len(ms))
			f.Fix = strings.Replace(f.Fix, "that is", "they are", 1)
			f.Fix = strings.Replace(f.Fix, "it is a side effect", "they are side effects", 1)
		}
		var said, rest []string
		for i, m := range ms {
			if i < 3 {
				said = append(said, answer(m)+".")
			} else {
				rest = append(rest, "`"+m.Name+"`")
			}
		}
		f.Detail = strings.Join(said, " ")
		if n := len(rest); n > 0 {
			if n > 8 {
				rest = append(rest[:8], fmt.Sprintf("%d more", n-8))
			}
			f.Detail += " Also: " + strings.Join(rest, ", ") + "."
		}
		out = append(out, f)
	}
	return
}

// moved gives an example for a function that a test uses.
func (e *evidence) moved(test string) string {
	for _, m := range e.moves {
		if !strings.Contains(m.Name, ".") && rename.Uses(test, m.Name) {
			return answer(m) + "."
		}
	}
	return ""
}

// change describes the pull request to the effects package, with the tests to
// run on each side: the original ones, and the ones it brings.
func (e *evidence) change() (*effects.Change, map[string][2][]byte, error) {
	if e.diff == nil && e.diffErr == nil {
		e.diff, e.diffTests, e.diffErr = e.describe()
	}
	return e.diff, e.diffTests, e.diffErr
}

func (e *evidence) describe() (*effects.Change, map[string][2][]byte, error) {
	tree := func(sha string) (*effects.Tree, error) {
		list, err := e.Repo.Git("ls-tree", "-r", "-z", "--name-only", sha)
		if err != nil {
			return nil, err
		}
		return &effects.Tree{Files: strings.Split(strings.TrimSuffix(list, "\x00"), "\x00"), Read: func(p string) string {
			b, _ := e.Repo.Show(sha, p)
			return string(b)
		}}, nil
	}
	c := &effects.Change{Renamed: map[string]string{}}
	var err error
	if c.Old, err = tree(e.Base); err != nil {
		return nil, nil, err
	}
	if c.New, err = tree(e.Head); err != nil {
		return nil, nil, err
	}
	var r runs
	over := e.originals(&r) // the original tests, able to find the new code
	c.Moved = r.moved
	back, home := []rename.Rename{}, map[string]string{}
	for _, x := range r.renamed {
		c.Renamed[x.Old] = x.New
		back = append(back, rename.Rename{Old: x.New, New: x.Old})
	}
	for o, n := range r.moved {
		home[n] = o
	}
	was := map[string]bool{}
	for _, f := range c.Old.Files {
		was[f] = true
	}
	for _, f := range e.files {
		if home[f] != "" {
			f = home[f]
		}
		if was[f] && (effects.Code(f) || strings.HasSuffix(f, ".json") && !pinned.MatchString(f)) && !testFile.MatchString(f) {
			now := f
			if r.moved[f] != "" {
				now = r.moved[f]
			}
			if a, b := effects.Bare(f, c.Old.Read(f)), effects.Bare(now, c.New.Read(now)); a != "" && a == b {
				c.Talk = append(c.Talk, f)
				continue
			}
			c.Changed = append(c.Changed, f)
		}
	}
	// Both sides get both sets of tests. Path to the text on the old side and on the new; nil removes it.
	tests := map[string][2][]byte{}
	for p, b := range over {
		old, _ := e.Repo.Show(e.Base, p)
		tests[p] = [2][]byte{old, b}
	}
	for _, f := range e.files {
		b, ok := e.Repo.Show(e.Head, f)
		if !ok || !effects.Test(f) {
			continue
		}
		carried := []byte(rename.Carry(f, string(b), back, home))
		if strings.HasSuffix(f, ".go") { // a package can hold a name once, so the old version steps aside
			if had, set := tests[f]; set && had[0] != nil {
				tests[effects.ApartName(f)] = [2][]byte{apart(had[0]), apart(had[1])}
			}
			tests[f] = [2][]byte{carried, b}
			continue
		}
		p := f
		if was[f] {
			p = effects.Beside(strings.TrimSuffix(f, effects.Suffix(f)), f, "seaworthy-new")
		}
		tests[p] = [2][]byte{carried, b}
	}
	return c, tests, nil
}

func apart(b []byte) []byte {
	if s := effects.Apart(string(b)); s != "" {
		return []byte(s)
	}
	return nil
}

// compare runs the tests with every function in reach being watched: twice on
// the old code, to learn what varies on its own, and once on the new.
func (e *evidence) compare(c *effects.Change, files [][2]string, tests map[string][2][]byte) (before, after *effects.Record, moves []effects.Move, err error) {
	cmd := ""
	if e.Policy.Results != nil {
		cmd = e.Policy.Results.Run
	} else if len(e.Policy.Verify) > 0 {
		cmd = strings.Join(e.Policy.Verify, "; ")
	}
	if cmd == "" {
		return nil, nil, nil, fmt.Errorf("no test command is known; set verify in seaworthy.json")
	}
	for _, f := range c.Changed { // the results may come from one runner of several
		if strings.HasSuffix(f, ".py") && !strings.Contains(cmd, "pytest") && len(e.Policy.Verify) > 1 {
			cmd = strings.Join(e.Policy.Verify, "; ")
		}
	}
	type side struct {
		wt        gitx.Repo
		rec, sha  string
		tree      *effects.Tree
		n         int
		from      []string
		firstTest string
		packages  map[string][]string // Go packages with tests, by module
		onPath    string              // a folder Python has to load from, to be watched
		mixed     bool                // its Go packages also hold the other version's tests
		foreign   bool                // it has tests of the other version, in any language
		cmd       string
		loose     bool     // its command has been taken to pieces
		near      []string // tests that load something the change reaches
		res       gitx.Result
	}
	// own leaves a side with only its own tests. The tests of one version need
	// not compile, or finish, with the code of the other.
	own := func(s *side, goOnly bool) error {
		s.mixed, s.foreign = false, s.foreign && goOnly
		for p := range tests {
			if goOnly && !strings.HasSuffix(p, ".go") {
				continue
			}
			b, ok := e.Repo.Show(s.sha, p)
			if !ok {
				b = nil
			}
			if err := write(s.wt.Dir, map[string][]byte{p: b}); err != nil {
				return err
			}
		}
		return nil
	}
	var newFrom []string
	for _, f := range c.Changed {
		if n := c.Moved[f]; n != "" {
			f = n
		}
		newFrom = append(newFrom, f)
	}
	sides := [2]*side{{sha: e.Base, tree: c.Old, n: 0, from: c.Changed, cmd: cmd}, {sha: e.Head, tree: c.New, n: 1, from: newFrom, cmd: cmd}}
	for _, s := range sides {
		wt, done, err := e.Repo.Worktree(s.sha)
		if err != nil {
			return nil, nil, nil, err
		}
		defer done()
		s.wt = wt
		if s.rec, err = os.MkdirTemp(filepath.Dir(e.Repo.Dir), "watch-"); err != nil {
			return nil, nil, nil, err
		}
		defer os.RemoveAll(s.rec)
		if err := effects.Recorder(s.rec, wt.Dir, c.Reached(s.n == 0)); err != nil {
			return nil, nil, nil, err
		}
		over := map[string][]byte{}
		near, far := s.tree.Tests(s.from)
		s.near = near
		for _, f := range far { // they cannot notice this change, and would only take time
			over[f] = nil
		}
		for p, b := range tests {
			over[p] = b[s.n]
		}
		for _, f := range files {
			b, _ := e.Repo.Show(s.sha, f[s.n])
			if strings.HasSuffix(f[s.n], ".py") {
				continue // watched from outside
			}
			if strings.HasSuffix(f[s.n], ".go") {
				over[f[s.n]] = []byte(s.tree.WatchGo(string(b), f[s.n]))
			} else {
				over[f[s.n]] = []byte(effects.Watch(string(b), f[s.n], s.rec))
			}
		}
		var now []string
		for _, f := range files {
			now = append(now, f[s.n])
		}
		if s.onPath, err = effects.WatchPython(s.rec, wt.Dir, now, c.Reached(s.n == 0)); err != nil {
			return nil, nil, nil, err
		}
		for p, b := range s.tree.Lay(now, s.rec, wt.Dir) {
			over[p] = b
		}
		for _, f := range near {
			if b, set := over[f]; (!set || b != nil) && (s.firstTest == "" || f < s.firstTest) {
				s.firstTest = f
			}
		}
		for p := range tests {
			if effects.Test(p) && over[p] != nil && s.firstTest == "" {
				s.firstTest = p
			}
		}
		if err := write(wt.Dir, over); err != nil {
			return nil, nil, nil, err
		}
		for p := range tests {
			if effects.Test(p) && over[p] != nil {
				near = append(near, p)
			}
		}
		s.packages = s.tree.Packages(near)
		s.mixed, s.foreign = len(s.packages) > 0, len(tests) > 0
		if s.mixed && !e.builds(s.wt.Dir, s.packages) {
			if err := own(s, true); err != nil {
				return nil, nil, nil, err
			}
		}
	}
	if sides[0].firstTest == "" && sides[1].firstTest == "" {
		return nil, nil, nil, errUnreached
	}
	var ready [2]error
	var wg sync.WaitGroup
	for i, s := range sides {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if ready[i] = PreparePython(s.wt.Dir, e.Policy); ready[i] == nil {
				ready[i] = Prepare(s.wt.Dir, e.Modules, e.Policy)
			}
		}()
	}
	wg.Wait()
	only := ""
	var run func(s *side) (*effects.Record, error)
	run = func(s *side) (*effects.Record, error) {
		if ready[s.n] != nil {
			return nil, ready[s.n]
		}
		env := []string{"CI=true", goFlags()}
		if s.onPath != "" {
			env = append(env, "PYTHONPATH="+strings.Trim(s.onPath+string(os.PathListSeparator)+os.Getenv("PYTHONPATH"), string(os.PathListSeparator)), "PYTHONHASHSEED=0",
				// The tests are only here to exercise the code, so one file that will not load should not stop the others.
				strings.TrimSpace("PYTEST_ADDOPTS="+os.Getenv("PYTEST_ADDOPTS")+" --continue-on-collection-errors -p seaworthy_limit"), "SEAWORTHY_ONLY="+only)
		}
		limit := e.limit()
		if s.foreign { // what a change mends may be code that never ends, and its new test will find it
			limit = max(limit/2, time.Minute)
		}
		res, err := gitx.Run(s.wt.Dir, limit, append(env, "PATH="+filepath.Join(s.wt.Dir, "node_modules", ".bin")+string(os.PathListSeparator)+os.Getenv("PATH")), "sh", "-c", s.cmd)
		if err != nil {
			return nil, err
		}
		s.res = res
		if res.TimedOut && s.foreign {
			if err := own(s, false); err != nil {
				return nil, err
			}
			r, err := effects.Read(s.rec)
			if err != nil {
				return nil, err
			}
			rest, err := run(s)
			if err == nil {
				r.Add(rest)
			}
			return r, err
		}
		if res.TimedOut {
			return nil, fmt.Errorf("the tests did not finish within %s while being watched", e.limit())
		}
		r, err := effects.Read(s.rec)
		if err == nil && s.mixed && crashed.MatchString(res.Out+res.Err) { // which ends every test in the package
			if err := own(s, true); err != nil {
				return nil, err
			}
			rest, err := run(s)
			if err == nil {
				r.Add(rest)
			}
			return r, err
		}
		if err == nil && len(r.Loaded) == 0 && !s.loose {
			// "lint && test" stops at the lint, which has a lot to say about code being watched.
			s.loose = true
			if b, ok := e.Repo.Show(e.Base, "package.json"); ok {
				if parts := apartFrom(s.cmd, b); parts != "" {
					s.cmd = parts
					return run(s)
				}
			}
		}
		if err == nil && len(r.Loaded) == 0 && r.On && res.Code == 0 {
			return nil, errUnreached
		}
		if err == nil && len(r.Loaded) == 0 {
			err = fmt.Errorf("nothing could be watched while the tests ran (they ended with code %d: %s)", res.Code, tail(res.Err+res.Out))
		}
		return r, err
	}
	start := time.Now()
	if before, err = run(sides[0]); err != nil {
		return nil, nil, nil, fmt.Errorf("on the old code: %w", err)
	}
	took, alone := time.Since(start), sides[0].res
	sides[1].cmd, sides[1].loose = sides[0].cmd, sides[0].loose
	if len(before.Tests) > 0 {
		list := make([]string, 0, len(before.Tests))
		for t := range before.Tests {
			list = append(list, t)
		}
		only = filepath.Join(sides[0].rec, "only")
		if err := os.WriteFile(only, []byte(strings.Join(list, "\n")), 0o644); err != nil {
			return nil, nil, nil, err
		}
	}
	// Loading something is not the same as calling it. Only the tests that called
	// what the change touches can have noticed it, so the others are not run again.
	fewer := len(before.Tests) > 0 && !before.Unsure
	first := ""
	for _, s := range sides {
		if first == "" {
			first = s.firstTest
		}
	}
	if fewer {
		if at := earliest(before.Tests); at != "" {
			first = at
		}
		for _, s := range sides {
			gone := map[string][]byte{}
			for _, f := range append(keys(tests), s.near...) {
				if effects.Script(f) && !before.Tests[f] && f != first {
					gone[f] = nil
				}
			}
			if err := write(s.wt.Dir, gone); err != nil {
				return nil, nil, nil, err
			}
		}
	}
	extra := [2]map[string][]byte{}
	extra[0], extra[1] = c.ReplayGo(before)
	for i, s := range sides {
		if err := write(s.wt.Dir, extra[i]); err != nil {
			return nil, nil, nil, err
		}
	}
	if len(extra[0]) > 0 && !(e.builds(sides[0].wt.Dir, sides[0].packages) && e.builds(sides[1].wt.Dir, sides[1].packages)) {
		for i, s := range sides {
			for p := range extra[i] {
				os.Remove(filepath.Join(s.wt.Dir, p))
			}
		}
		extra[0] = nil
	}
	name := effects.Beside(path.Join(path.Dir(first), "seaworthy"), first, "again")
	runner := ""
	if strings.Contains(cmd, "vitest") {
		runner = "vitest"
	}
	if strings.HasSuffix(first, ".py") {
		name = effects.Beside(path.Join(path.Dir(first), "seaworthy_asks"), first, "again")
	}
	a, b := c.Replay(before, path.Dir(name), runner)
	if a == "" && strings.HasSuffix(first, ".py") {
		a, b = c.ReplayPython(before)
	}
	if a != "" {
		if err := write(sides[0].wt.Dir, map[string][]byte{name: []byte(a)}); err != nil {
			return nil, nil, nil, err
		}
		if err := write(sides[1].wt.Dir, map[string][]byte{name: []byte(b)}); err != nil {
			return nil, nil, nil, err
		}
	}
	if fewer && runner == "vitest" && takes.MatchString(cmd) && sides[0].cmd == cmd { // tests can have names only their runner knows
		list := append(keys(before.Tests), name)
		for _, s := range sides {
			s.cmd += quoted(list)
		}
	}
	var again *effects.Record
	var err0, err1 error
	if took > together {
		wg.Add(1)
		go func() { defer wg.Done(); again, err0 = run(sides[0]) }()
		after, err1 = run(sides[1])
		wg.Wait()
		// Some tests cannot run beside each other. Where one failed that may have
		// failed for that, and it would make a difference, what they gave is thrown away.
		as := func(k string) string { return k }
		if err0 != nil || sides[0].res.Code != 0 && (alone.Code == 0 || only == "" && !fewer && !reaches(before, again, as)) {
			again = nil
		}
		if err1 != nil || sides[1].res.Code != 0 && (again == nil || !reaches(again, after, c.Key) || tells(c.Compare(before, again, after))) {
			after = nil
		}
	}
	if again == nil {
		if again, err = run(sides[0]); err != nil {
			return nil, nil, nil, fmt.Errorf("on the old code: %w", err)
		}
	}
	if after == nil {
		if after, err = run(sides[1]); err != nil {
			return nil, nil, nil, err
		}
	}
	// The extra questions were only asked from the second run on. They go to
	// code that works things out from its arguments, so once is enough.
	for k, calls := range again.Calls {
		for g, s := range calls {
			if before.Calls[k] == nil {
				before.Calls[k] = map[string]*effects.Seen{}
			}
			if before.Calls[k][g] == nil && (a != "" || len(extra[0]) > 0) && c.Old.Calculates(strings.SplitN(k, "\x00", 2)[0]) {
				before.Calls[k][g] = s
			}
		}
	}
	return before, after, c.Compare(before, again, after), nil
}

// earliest is the first by name of the files a test runner starts by itself.
func earliest(files map[string]bool) string {
	for _, f := range keys(files) {
		if effects.Script(f) {
			return f
		}
	}
	return ""
}

// together is how long the tests have to take before the last two runs are done
// at the same time.
var together = 5 * time.Second

// tells says whether there is something to report among what moved.
func tells(ms []effects.Move) bool {
	for _, m := range ms {
		if !m.Edited && m.Before != m.After {
			return true
		}
	}
	return false
}

// reaches says whether one run called every function that another did.
func reaches(was, now *effects.Record, as func(string) string) bool {
	for k := range was.Calls {
		if len(now.Calls[as(k)]) == 0 {
			return false
		}
	}
	return true
}

var npmTest = regexp.MustCompile(`^(CI=\S+ )?(npm|pnpm|yarn)( run)?( -s| --silent)? (test|t)$`)

// apartFrom takes a package's test script to pieces, so that one failing does
// not keep the next from running. It returns nothing if there is only one.
func apartFrom(cmd string, pkg []byte) string {
	var p struct{ Scripts map[string]string }
	if !npmTest.MatchString(strings.TrimSpace(cmd)) || json.Unmarshal(pkg, &p) != nil || !strings.Contains(p.Scripts["test"], "&&") {
		return ""
	}
	return strings.ReplaceAll(p.Scripts["test"], "&&", ";")
}

// goFlags makes Go run every test again, and leaves out go vet, which would
// object to the names given to the copies.
func goFlags() string {
	return strings.TrimSpace("GOFLAGS="+os.Getenv("GOFLAGS")) + " -count=1 -vet=off"
}

// builds says whether the Go tests of some packages compile.
func (e *evidence) builds(dir string, packages map[string][]string) bool {
	for m, ps := range packages {
		res, err := gitx.Run(filepath.Join(dir, m), e.limit(), []string{goFlags()}, "go", append([]string{"test", "-run", "^$"}, ps...)...)
		if err != nil || res.Code != 0 || res.TimedOut {
			return false
		}
	}
	return true
}

// Effects runs this one check on its own, for looking back over past changes.
// Nothing has judged the change safe to run first, so it is for code that is
// already trusted.
func Effects(c Context) (model.Check, error) {
	files, err := c.Repo.Changed(c.Base, c.Head)
	if err != nil {
		return model.Check{}, err
	}
	r := sideEffects(&evidence{Context: c, files: files})
	r.Name, r.Mode = "effects", "warn"
	for i := range r.Findings {
		r.Findings[i].Check = r.Name
	}
	c.Policy.Waive(r.Findings, c.Now)
	r.Decide()
	return r, nil
}
