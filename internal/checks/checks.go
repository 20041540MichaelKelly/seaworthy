// SPDX-License-Identifier: MIT

// Package checks answers one question at a time about a pull request. Each
// answer can draw on several tools and on what the checks before it found, and
// a problem is reported once, by the check whose question it answers.
// Nothing here turns "could not run" into a pass.
package checks

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/criteria"
	"github.com/20041540MichaelKelly/seaworthy/internal/effects"
	"github.com/20041540MichaelKelly/seaworthy/internal/gitx"
	"github.com/20041540MichaelKelly/seaworthy/internal/kind"
	"github.com/20041540MichaelKelly/seaworthy/internal/memo"
	"github.com/20041540MichaelKelly/seaworthy/internal/model"
	"github.com/20041540MichaelKelly/seaworthy/internal/policy"
	"github.com/20041540MichaelKelly/seaworthy/internal/tools"
	"github.com/20041540MichaelKelly/seaworthy/internal/vuln"
)

// Context is one pull request and what is known about it.
type Context struct {
	Repo   gitx.Repo // scratch clone
	Base   string    // commit the branch left the base at
	Head   string
	Today  string // where the base branch is now, if that is known
	Policy *policy.Policy
	QA     string // a run made by hand: Exhibit's evidence, or a findings.md, if there is one
	Now    time.Time

	About   string        // branch name and title, to find its ticket
	Tickets criteria.Book // nil when none were supplied
	Modules string        // node_modules to borrow
	Known   vuln.Source   // nil means osv.dev
	Shared  *Shared       // nil means nothing is shared

	Evidence string // where to keep the evidence of a trial, if anywhere

	Clash []string // files that conflict with today's base branch, when that has been asked
	Quick bool     // stop before anything that runs the change

	Memo *memo.Store  // results from earlier runs; nil means there are none
	Step func(string) // told which check is about to run
}

// Shared holds work that several pull requests from the same commit repeat.
type Shared struct {
	mu   sync.Mutex
	base map[string]*baseRun

	trial sync.Mutex // one at a time: they watch a real app, and a busy machine changes what they see
}

type baseRun struct {
	once sync.Once
	cs   []criteria.Case
	err  error
}

func (s *Shared) onBase(sha string, run func() ([]criteria.Case, error)) ([]criteria.Case, error) {
	if s == nil {
		return run()
	}
	s.mu.Lock()
	if s.base == nil {
		s.base = map[string]*baseRun{}
	}
	b := s.base[sha]
	if b == nil {
		b = &baseRun{}
		s.base[sha] = b
	}
	s.mu.Unlock()
	b.once.Do(func() { b.cs, b.err = run() })
	return b.cs, b.err
}

// evidence is what the checks on one pull request share with each other.
type evidence struct {
	Context
	files  []string // changed
	unsafe string   // why its code must not be run, if so

	ran    bool // the two below were worked out
	runs   runs
	runErr error

	proof *proof         // Watertight's report
	moves []effects.Move // functions that answer differently now

	sort      *kind.Kind      // what kind of change this is
	libraries map[string]bool // by ending: whether nothing in the repository can be started
	commands  string          // what command checks that held in a trial ran
	tried     map[string]bool // criteria shown by running old and new side by side

	diff      *effects.Change // the change as the effects package sees it
	diffTests map[string][2][]byte
	diffErr   error
}

var own = regexp.MustCompile(`^(seaworthy\.json|\.customs\.yml|\.github/workflows/seaworthy[^/]*)$`)

// Judge answers every question the policy asks about one pull request.
func Judge(c Context) []model.Check {
	out, _ := Again(c)
	return out
}

// Again is Judge, and also says whether the answers are from an earlier run.
// Security is always asked afresh: a vulnerability can be published while the
// code stays the same.
func Again(c Context) (out []model.Check, again bool) {
	files, err := c.Repo.Changed(c.Base, c.Head)
	if err != nil {
		return []model.Check{{Name: "rules", Mode: "block", Status: model.Unknown, Summary: err.Error()}}, false
	}
	e := &evidence{Context: c, files: files}
	out = []model.Check{rules(c, files)}
	out[0].Kind = e.kind().Name()
	if s := e.kind().Say(); s != "" {
		out[0].Summary = out[0].Kind + " change (" + s + "), " + out[0].Summary
	} else {
		out[0].Summary = out[0].Kind + ", " + out[0].Summary
	}
	key, fixed := "", len(out)
	// The order matters: later checks use what earlier ones found.
	for _, x := range []struct {
		name string
		do   func(*evidence) model.Check
	}{{"security", security}, {"review", reviewed}, {"tests", tests}, {"effects", sideEffects}, {"trial", trial}, {"tickets", tickets}, {"cluster", cluster}} {
		if x.name == "tests" && len(c.Clash) > 0 {
			// It cannot be merged as it stands, and settling the conflict changes
			// the code, so whatever its tests say now would have to be asked again.
			out = append(out, stuck(c))
			break
		}
		if x.name == "tests" && c.Quick {
			break
		}
		if x.name == "tests" && e.unsafe == "" { // everything before this was asked afresh
			key, fixed = c.key(), len(out)
			if old, ok := c.recall(key); ok {
				out, again = append(out, old...), true
				break
			}
		}
		mode := c.Policy.Mode(x.name)
		if mode == "off" {
			if x.name == "cluster" && c.Policy.Checks["cluster"] != "off" {
				if r, say := undeployed(e); say {
					out = append(out, r)
				}
			}
			continue
		}
		if c.Step != nil {
			c.Step(x.name)
		}
		t := time.Now()
		r := x.do(e)
		r.Name, r.Mode, r.Seconds = x.name, mode, time.Since(t).Seconds()
		for i := range r.Findings {
			r.Findings[i].Check = x.name
		}
		c.Policy.Waive(r.Findings, c.Now)
		if x.name == "security" {
			e.unsafe = unsafe(r.Findings)
		}
		r.Decide()
		out = append(out, r)
	}
	if !again {
		out = settleOnce(e, out)
		c.remember(key, out[fixed:])
	}
	for i := range out {
		if n := waived(out[i].Findings); n > 0 {
			out[i].Summary += fmt.Sprintf(" (%d waived)", n)
		}
	}
	return out, again
}

// stuck is the answer for a pull request that git cannot merge.
func stuck(c Context) model.Check {
	r := model.Check{Name: "together", Mode: c.Policy.Mode("together"), Summary: "conflicts with the base branch in " + plural(len(c.Clash), "file") + ", so its tests were not run"}
	f := model.Finding{Check: "together", Rule: "conflict", Level: model.Block, File: c.Clash[0],
		Title: "Conflicts with the base branch in " + firstOf(c.Clash, 3),
		Fix:   "Bring the base branch into it and settle the conflict. The rest is checked after that."}
	r.Findings = []model.Finding{f}
	r.Decide()
	return r
}

// firstOf names the first few and counts the rest.
func firstOf(xs []string, n int) string {
	if len(xs) == 1 {
		return xs[0]
	}
	if len(xs) > n+1 {
		return strings.Join(xs[:n], ", ") + fmt.Sprintf(" and %d more files", len(xs)-n)
	}
	return strings.Join(xs[:len(xs)-1], ", ") + " and " + xs[len(xs)-1]
}

// settleOnce removes a general complaint when another check already explains
// it: "npm test fails" says nothing once a broken promise has been named.
func settleOnce(e *evidence, cs []model.Check) []model.Check {
	explained(cs)
	var t, k *model.Check
	for i := range cs {
		switch cs[i].Name {
		case "tests":
			t = &cs[i]
		case "tickets":
			k = &cs[i]
		}
	}
	if t == nil || k == nil || k.Mode != t.Mode || !e.ran {
		return cs
	}
	told := map[string]bool{}
	for _, f := range k.Findings {
		if f.Waived == "" && (f.Rule == "criterion-fails" || f.Rule == "promise-broken") {
			for _, id := range criteria.IDs(f.Title, e.Policy.Projects()) {
				told[id] = true
			}
		}
	}
	var fail int
	for _, c := range e.runs.after {
		if c.State != "fail" {
			continue
		}
		fail++
		mine := false
		for _, id := range criteria.IDs(c.Name, e.Policy.Projects()) {
			mine = mine || told[id]
		}
		if !mine {
			return cs
		}
	}
	if fail == 0 {
		return cs
	}
	var left []model.Finding
	dropped := false
	for _, f := range t.Findings {
		if f.Rule == "tests" || f.Rule == "test-fails" {
			dropped = true
			continue
		}
		left = append(left, f)
	}
	if dropped {
		t.Findings, t.Summary = left, plural(fail, "test")+" fail; see tickets"
		if fail == 1 {
			t.Summary = "1 test fails; see tickets"
		}
	}
	return cs
}

// explained drops a side effect that a broken promise already describes.
func explained(cs []model.Check) {
	said := ""
	var x *model.Check
	for i := range cs {
		if cs[i].Name == "effects" {
			x = &cs[i]
		}
		if cs[i].Name == "tickets" {
			for _, f := range cs[i].Findings {
				if f.Rule == "promise-broken" && f.Waived == "" {
					said += f.Detail
				}
			}
		}
	}
	if x == nil || said == "" {
		return
	}
	var left []model.Finding
	for _, f := range x.Findings {
		if f.Rule != "side-effect" || !strings.Contains(said, strings.TrimSuffix(f.Detail, ".")) {
			left = append(left, f)
		}
	}
	if n := len(x.Findings) - len(left); n > 0 {
		x.Findings = left
		x.Summary += fmt.Sprintf(" (%d under tickets)", n) // and it keeps the status that gave it
	}
}

func waived(fs []model.Finding) (n int) {
	for _, f := range fs {
		if f.Waived != "" {
			n++
		}
	}
	return
}

// rules stops a pull request from editing the rules it is judged by.
func rules(c Context, files []string) model.Check {
	g := model.Check{Name: "rules", Mode: "block", Status: model.Pass, Summary: "judged by the base branch's rules"}
	if switchesOn(c, files) {
		g.Findings = []model.Finding{{Check: "rules", Rule: "switches-on", Level: model.Warn, File: policy.File, Line: 1, Title: "This switches Seaworthy on here",
			Detail: "There were no rules before it, and its own are no looser than the defaults that apply without any.", Fix: "Someone who looks after this repository should be the one to merge it."}}
		g.Summary = "switches Seaworthy on"
		g.Decide()
		return g
	}
	for _, f := range files {
		if own.MatchString(f) {
			g.Findings = append(g.Findings, model.Finding{Check: "rules", Rule: "edits-rules", Level: model.Block, File: f, Line: 1,
				Title: "This pull request edits the rules that judge it",
				Fix:   "Move the change to its own pull request and have an admin merge it."})
			g.Summary = "edits the rules that judge it"
		}
	}
	g.Decide()
	return g
}

// switchesOn says whether this only adds rules where there were none, and none
// that let more through than having no rules file does.
func switchesOn(c Context, files []string) bool {
	for _, f := range files {
		if f == ".customs.yml" { // this one can let packages through
			return false
		}
	}
	list, err := c.Repo.Git("ls-tree", "-r", "-z", "--name-only", c.Base)
	if err != nil {
		return false
	}
	for _, f := range strings.Split(list, "\x00") {
		if own.MatchString(f) {
			return false
		}
	}
	b, ok := c.Repo.Show(c.Head, policy.File)
	if !ok {
		return false
	}
	p, err := policy.Parse(b)
	return err == nil && len(p.Waivers)+len(p.Verify)+len(p.Prepare) == 0 && p.Results == nil && len(p.Floor(policy.Default())) == 0
}

func failed(format string, a ...any) model.Check {
	return model.Check{Status: model.Unknown, Summary: fmt.Sprintf(format, a...)}
}

func tail(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		s = s[i+1:]
	}
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}

// run executes a tool and decodes the JSON it prints. A tool that is not there
// yet is fetched first.
func run(tool, dir string, limit time.Duration, env []string, into any, args ...string) (gitx.Result, error) {
	cmd, err := tools.Ready(tool)
	if err != nil {
		return gitx.Result{}, err
	}
	res, err := gitx.Run(dir, limit, env, cmd[0], append(cmd[1:], args...)...)
	if err != nil {
		return res, err
	}
	if res.TimedOut {
		return res, fmt.Errorf("%s did not finish within %s", tool, limit)
	}
	if into != nil {
		if err := json.Unmarshal([]byte(res.Out), into); err != nil {
			why := tail(res.Err)
			if why == "" {
				why = "it printed no report"
			}
			return res, fmt.Errorf("%s stopped with code %d: %s", tool, res.Code, why)
		}
	}
	return res, nil
}

func plural(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	if one == "criterion" {
		return fmt.Sprintf("%d criteria", n)
	}
	return fmt.Sprintf("%d %ss", n, one)
}

func lower(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}

func (c Context) limit() time.Duration { return time.Duration(max(1, c.Policy.Minutes)) * time.Minute }

// write lays files over a checkout. A nil body removes the file.
func write(dir string, over map[string][]byte) error {
	for f, b := range over {
		p := filepath.Join(dir, f)
		if b == nil {
			os.Remove(p)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, b, 0o644); err != nil {
			return err
		}
	}
	return nil
}
