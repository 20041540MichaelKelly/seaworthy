// SPDX-License-Identifier: MIT

package planner

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/checks"
	"github.com/20041540MichaelKelly/seaworthy/internal/criteria"
	"github.com/20041540MichaelKelly/seaworthy/internal/gitx"
	"github.com/20041540MichaelKelly/seaworthy/internal/memo"
	"github.com/20041540MichaelKelly/seaworthy/internal/model"
	"github.com/20041540MichaelKelly/seaworthy/internal/policy"
	"github.com/20041540MichaelKelly/seaworthy/internal/ruling"
	"github.com/20041540MichaelKelly/seaworthy/internal/vuln"
)

// Options is what a run needs from the command line.
type Options struct {
	Dir      string
	Name     string // repository name shown in reports
	Base     string
	Org      *policy.Policy // company floor, may be nil
	PRs      []model.PR     // empty means every local branch except the base
	Results  string         // directory of reports from earlier `check` runs
	First    []string       // pull requests asked to go first
	QA       map[string]string
	Tickets  criteria.Book // nil when none were supplied
	Known    vuln.Source   // nil means osv.dev
	Evidence string        // directory to keep the evidence of trials in, if any
	Workers  int
	Now      time.Time
	Log      func(string, ...any)
	Step     func(pr, check string) // told what is about to run
	Memo     *memo.Store            // results from earlier runs on this machine, if any
	Quick    bool                   // stop before anything that runs the change
}

// Session is an opened repository with the policy it will be judged by.
type Session struct {
	Options
	Repo    gitx.Repo
	BaseSHA string
	Policy  *policy.Policy
	Notes   []string
	modules string
	shared  checks.Shared
	ruled   criteria.Book       // every ruling on the base branch or in a pull request
	clash   map[string][]string // by pull request: files that conflict with the base branch
}

// Open prepares a scratch clone and reads the policy from the base branch.
func Open(o Options) (*Session, func(), error) {
	if o.Log == nil {
		o.Log = func(string, ...any) {}
	}
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	if o.Workers < 1 {
		o.Workers = 1
	}
	src := gitx.Repo{Dir: o.Dir}
	sha, err := src.Resolve(o.Base)
	if err != nil {
		return nil, nil, err
	}
	repo, done, err := gitx.Scratch(o.Dir)
	if err != nil {
		return nil, nil, err
	}
	s := &Session{Options: o, Repo: repo, BaseSHA: sha}
	if s.Repo.Branch("seaworthy-base", sha) != nil {
		done()
		return nil, nil, errors.New("cannot read the base branch from the scratch clone")
	}
	b, had := repo.Show(sha, policy.File)
	if s.Policy, err = policy.Parse(b); err != nil {
		done()
		return nil, nil, fmt.Errorf("on %s: %w", o.Base, err)
	}
	if !had {
		s.Notes = append(s.Notes, "no "+policy.File+" on "+o.Base+", so the defaults were used")
	}
	if o.Org != nil {
		s.Notes = append(s.Notes, s.Policy.Floor(o.Org)...)
	}
	s.Notes = append(s.Notes, s.Policy.Expired(o.Now)...)
	if nm, err := filepath.Abs(filepath.Join(o.Dir, "node_modules")); err == nil {
		if st, err := os.Stat(nm); err == nil && st.IsDir() {
			s.modules = nm
		}
	}
	s.Policy.Detect(func(f string) ([]byte, bool) { return repo.Show(sha, f) })
	return s, done, nil
}

// Describe fills in what git knows about a branch.
func (s *Session) Describe(p *model.PR) error {
	src := gitx.Repo{Dir: s.Dir}
	if p.Head == "" {
		sha, err := src.Resolve(p.Name)
		if err != nil {
			return err
		}
		p.Head = sha
	} else if _, err := src.SHA(p.Head); err != nil {
		return fmt.Errorf("%s: commit %.7s is not in this clone; fetch it first", p.Name, p.Head)
	}
	log, err := s.Repo.Git("log", "--reverse", "--format=%at%x00%an%x00%s", s.BaseSHA+".."+p.Head)
	if err != nil {
		return err
	}
	if first, _, _ := strings.Cut(log, "\n"); first != "" {
		f := strings.SplitN(first, "\x00", 3)
		if p.Opened.IsZero() {
			var at int64
			fmt.Sscan(f[0], &at)
			p.Opened = time.Unix(at, 0).UTC()
		}
		if p.Author == "" {
			p.Author = f[1]
		}
		if p.Title == "" {
			p.Title = f[2]
		}
	}
	if p.Title == "" {
		p.Title = p.Name
	}
	if book, _ := checks.Ruled(s.Repo, "", p.Head); len(book) > 0 {
		s.Policy = s.Policy.Ruled(ruling.Project)
		if s.ruled == nil {
			s.ruled = criteria.Book{}
		}
		for k, t := range book {
			s.ruled[k] = t
		}
	}
	return s.Repo.Branch(p.Name, p.Head)
}

// asks is what a pull request says it is about, and the tickets it is held
// to: the ones supplied, and the rulings it carries. A new ruling counts as
// named, so nobody has to mention it.
func (s *Session) asks(p *model.PR, base string) (string, criteria.Book) {
	about := p.Name + "\n" + p.Title
	book, added := checks.Ruled(s.Repo, base, p.Head)
	if len(book) == 0 {
		return about, s.Tickets
	}
	for k, t := range s.Tickets {
		book[k] = t
	}
	return about + "\n" + strings.Join(added, " "), book
}

// Check judges one pull request on its own.
func (s *Session) Check(p *model.PR) error { return s.check(p, s.Memo) }

// crowded reports whether tests failed. When several pull requests were being
// judged at once, that can be because two copies wanted the same port.
func crowded(p *model.PR) bool {
	for _, c := range p.Checks {
		for _, f := range c.Findings {
			if c.Name == "tests" && (f.Rule == "tests" || f.Rule == "test-fails") && f.Level == model.Block {
				return true
			}
		}
	}
	return false
}

func (s *Session) check(p *model.PR, m *memo.Store) error {
	mb, err := s.Repo.Git("merge-base", s.BaseSHA, p.Head)
	if err != nil {
		return fmt.Errorf("%s shares no history with %s", p.Name, s.Base)
	}
	repo, done, err := s.Repo.Fork()
	if err != nil {
		return err
	}
	defer done()
	about, book := s.asks(p, mb)
	clash := s.clash[p.Name]
	if s.Quick && s.Policy.Mode("together") == "block" {
		clash = s.Repo.Clash(s.BaseSHA, p.Head)
	}
	p.Checks, p.Again = checks.Again(checks.Context{Repo: repo, Base: mb, Head: p.Head, Today: s.BaseSHA, Quick: s.Quick, Policy: s.Policy, QA: s.QA[p.Name], Now: s.Now,
		About: about, Tickets: book, Modules: s.modules, Known: s.Known, Shared: &s.shared, Evidence: s.evidence(p.Name),
		Clash: clash, Memo: m, Step: func(c string) {
			if s.Step != nil {
				s.Step(p.Name, c)
			}
		}})
	p.Quick = s.Quick
	p.Settle()
	return nil
}

func (s *Session) evidence(name string) string {
	if s.Evidence == "" {
		return ""
	}
	return filepath.Join(s.Evidence, regexp.MustCompile(`[^\w.-]+`).ReplaceAllString(name, "-"))
}

func (s *Session) branches() ([]model.PR, error) {
	out, err := gitx.Repo{Dir: s.Dir}.Git("for-each-ref", "--format=%(refname:short)", "refs/heads")
	if err != nil {
		return nil, err
	}
	var prs []model.PR
	for _, b := range strings.Fields(out) {
		if b == s.Base {
			continue
		}
		if sha, err := s.Repo.SHA("origin/" + b); err == nil && s.Repo.Ancestor(sha, s.BaseSHA) {
			continue // already merged
		}
		prs = append(prs, model.PR{Name: b})
	}
	return prs, nil
}

// earlier loads a verdict from a previous check of the same commit and policy.
func (s *Session) earlier(p *model.PR) bool {
	if s.Results == "" {
		return false
	}
	b, err := os.ReadFile(filepath.Join(s.Results, p.Head+".json"))
	var r model.Report
	if err != nil || json.Unmarshal(b, &r) != nil || r.PR.Head != p.Head || r.Policy != s.Policy.Hash() || len(r.PR.Checks) == 0 {
		return false
	}
	if s.Now.Sub(r.At) > 24*time.Hour && s.Policy.Mode("security") != "off" {
		return false // new vulnerabilities are published every day
	}
	if ps := s.Policy.Projects(); len(ps) > 0 { // the ticket may have changed since
		g := r.PR.Check("tickets")
		mb, err := s.Repo.Git("merge-base", s.BaseSHA, p.Head)
		if err != nil || g == nil {
			return false
		}
		about, book := s.asks(p, mb)
		if g.Basis != checks.Mentioned(s.Repo, mb, p.Head, about, ps).Basis(book) {
			return false
		}
	}
	p.Checks = r.PR.Checks
	p.Settle() // recomputed, never trusted
	return true
}

// Plan judges every pull request and works out what can merge.
func (s *Session) Plan() (*model.Plan, error) {
	t0 := time.Now()
	prs := s.PRs
	if len(prs) == 0 {
		var err error
		if prs, err = s.branches(); err != nil {
			return nil, err
		}
	}
	for i := range prs {
		if err := s.Describe(&prs[i]); err != nil {
			return nil, err
		}
	}
	sort.SliceStable(prs, func(i, j int) bool { return prs[i].Opened.Before(prs[j].Opened) })
	plan := &model.Plan{Schema: 2, Repo: s.Name, Base: s.Base, BaseSHA: s.BaseSHA, At: s.Now.UTC(), Policy: s.Policy.Hash(), Notes: s.Notes, Verify: s.Policy.Verify}

	if s.Policy.Mode("together") == "block" {
		s.clash = map[string][]string{}
		for i := range prs {
			if fs := s.Repo.Clash(s.BaseSHA, prs[i].Head); len(fs) > 0 {
				s.clash[prs[i].Name] = fs
			}
		}
	}

	var wg sync.WaitGroup
	var mu sync.Mutex
	errs, sem, n := make([]error, len(prs)), make(chan struct{}, s.Workers), 0
	say := func(i int) {
		note := ""
		if prs[i].Again {
			note = ", unchanged"
		}
		s.Log("%-8s %*d/%d  %s%s", word(prs[i].Verdict), len(fmt.Sprint(len(prs))), n, len(prs), prs[i].Name, note)
	}
	for i := range prs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			again := s.earlier(&prs[i])
			if !again {
				errs[i] = s.Check(&prs[i])
			}
			mu.Lock()
			defer mu.Unlock()
			n++
			if errs[i] == nil {
				say(i)
			}
		}(i)
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	for i := range prs {
		if s.Workers > 1 && !prs[i].Again && crowded(&prs[i]) {
			s.Log("its tests failed while others ran, so asking again alone: %s", prs[i].Name)
			if err := s.check(&prs[i], s.Memo.Fresh()); err != nil {
				return nil, err
			}
		}
	}
	plan.PRs = prs
	same := 0
	for i := range prs {
		if prs[i].Again {
			same++
		}
	}
	if same > 0 {
		plan.Notes = append(plan.Notes, fmt.Sprintf("%d of %d had not changed since an earlier run today, so only security was asked again; --fresh runs everything", same, len(prs)))
	}

	var ready []string
	for i := range prs {
		if prs[i].Ready() {
			ready = append(ready, prs[i].Name)
		}
	}
	mode, compared := s.Policy.Mode("together"), true
	if mode != "off" && len(ready) > 1 {
		s.Log("comparing %d ready pull requests with each other", len(ready))
		cs, n, err := checks.Together(s.Repo, "seaworthy-base", ready, s.modules, s.Policy.Projects(), s.Workers, s.Memo)
		if err != nil {
			compared = false
			plan.Notes = append(plan.Notes, "the pull requests could not be compared with each other: "+err.Error())
		}
		plan.Conflicts, plan.Pairs = cs, n
	}
	s.place(plan, ready, compared || mode != "block")
	claimed(plan)
	s.tickets(plan)
	plan.Seconds = time.Since(t0).Seconds()
	return plan, nil
}

func word(v model.Status) string {
	return map[model.Status]string{model.Pass: "ready", model.Warned: "ready", model.Blocked: "blocked", model.Unknown: "unproven"}[v]
}

// place turns verdicts and conflicts into the plan.
func (s *Session) place(plan *model.Plan, ready []string, compared bool) {
	slots := map[string]*model.Slot{}
	for i := range plan.PRs {
		p := &plan.PRs[i]
		if p.Ready() {
			continue
		}
		sl := &model.Slot{Name: p.Name, Place: model.Fix, Reason: firstProblem(p)}
		slots[p.Name] = sl
	}
	hits, stale := map[string]map[string]model.Conflict{}, map[string]string{}
	stacked := s.stacks(plan, slots)
	hard := s.Policy.Mode("together") == "block"
	for i := range plan.Conflicts {
		c := &plan.Conflicts[i]
		if c.A == "seaworthy-base" || c.B == "seaworthy-base" {
			other := c.A
			if c.A == "seaworthy-base" {
				other, c.A = c.B, plan.Base
			} else {
				c.B = plan.Base
			}
			if c.Hard && hard {
				stale[other] = c.Title
			}
			continue
		}
		if !c.Hard || !hard || stacked[c.A][c.B] || stacked[c.B][c.A] {
			continue
		}
		for _, x := range [][2]string{{c.A, c.B}, {c.B, c.A}} {
			if hits[x[0]] == nil {
				hits[x[0]] = map[string]model.Conflict{}
			}
			hits[x[0]][x[1]] = *c
		}
	}
	for n, why := range stale {
		slots[n] = &model.Slot{Name: n, Place: model.Fix, Reason: "breaks with today's " + plan.Base + ": " + why}
	}

	first := map[string]bool{}
	for _, f := range s.First {
		first[f] = true
	}
	var nodes []Node
	for _, n := range ready {
		if slots[n] != nil {
			continue
		}
		nd := Node{Name: n, Opened: plan.PR(n).Opened.Unix(), Weight: 1}
		if first[n] {
			nd.Weight = 1000
		} else if c := plan.PR(n).Check("security"); c != nil && len(c.Cures) > 0 {
			nd.Weight = 20 // it gets rid of a serious known problem
		}
		for m := range hits[n] {
			nd.Hits = append(nd.Hits, m)
		}
		for m := range stacked[n] {
			nd.Needs = append(nd.Needs, m)
		}
		nodes = append(nodes, nd)
	}
	if !compared {
		for _, n := range nodes {
			slots[n.Name] = &model.Slot{Name: n.Name, Place: model.Hold, Reason: "not compared with the other pull requests, so nothing is claimed"}
		}
		nodes = nil
	}

	var landed []string
	in := func(n string) bool {
		for _, x := range landed {
			if x == n {
				return true
			}
		}
		return false
	}
	free := func(n string) bool {
		for m := range hits[n] {
			if in(m) {
				return false
			}
		}
		for m := range stacked[n] {
			if !in(m) {
				return false
			}
		}
		return true
	}
	accept := func(n, proof string, secs float64) {
		landed = append(landed, n)
		if c := plan.PR(n).Check("cluster"); c != nil && len(c.Blind) > 0 { // say it where the decision is made
			var fs []string
			for _, b := range c.Blind {
				f, _, _ := strings.Cut(b, ": ")
				fs = append(fs, f)
			}
			proof += "; not checked by anything here: " + strings.Join(fs, ", ")
		}
		slots[n] = &model.Slot{Name: n, Place: model.Merge, Order: len(landed), Proof: proof, Seconds: secs}
	}
	pick := Choose(nodes)
	if len(pick) > 0 {
		s.prove(plan, nodes, pick, free, accept, func(n, why string) {
			slots[n] = &model.Slot{Name: n, Place: model.Hold, Reason: why}
		})
	}
	for _, n := range nodes {
		if slots[n.Name] != nil {
			continue
		}
		sl := &model.Slot{Name: n.Name, Place: model.Hold}
		for _, m := range landed {
			if c, ok := hits[n.Name][m]; ok {
				sl.WaitFor, sl.Reason = m, c.Title
				break
			}
		}
		if sl.WaitFor == "" {
			for _, m := range n.Needs {
				if !in(m) {
					sl.WaitFor, sl.Reason = m, "it is built on top of that pull request"
				}
			}
		}
		if sl.Reason == "" {
			sl.Reason = "nothing could be merged to test it against"
		}
		slots[n.Name] = sl
	}
	for i := range plan.PRs {
		plan.Slots = append(plan.Slots, *slots[plan.PRs[i].Name])
	}
}

// stacks finds pull requests built on top of others. One built on a blocked
// pull request carries that problem with it, so it waits.
func (s *Session) stacks(plan *model.Plan, slots map[string]*model.Slot) map[string]map[string]bool {
	out, holds := map[string]map[string]bool{}, map[string]map[string]bool{}
	for i := range plan.PRs { // the commits each one adds, asked for once and not for every pair
		in := map[string]bool{}
		if l, err := s.Repo.Git("rev-list", s.BaseSHA+".."+plan.PRs[i].Head); err == nil {
			for _, c := range strings.Fields(l) {
				in[c] = true
			}
		}
		holds[plan.PRs[i].Head] = in
	}
	for i := range plan.PRs {
		for j := range plan.PRs {
			a, b := &plan.PRs[i], &plan.PRs[j]
			if i == j || a.Head == b.Head || !holds[b.Head][a.Head] {
				continue
			}
			if out[b.Name] == nil {
				out[b.Name] = map[string]bool{}
			}
			out[b.Name][a.Name] = true
			if slots[a.Name] != nil && (slots[b.Name] == nil || s.inherits(b, a)) {
				slots[b.Name] = &model.Slot{Name: b.Name, Place: model.Hold, WaitFor: a.Name, Reason: "it is built on top of that pull request"}
			}
		}
	}
	return out
}

// inherits says whether all that stops a pull request is a conflict that came
// with the one it is built on, so that there is nothing to settle in it.
func (s *Session) inherits(p, under *model.PR) bool {
	mine, theirs := s.clash[p.Name], map[string]bool{}
	for _, f := range s.clash[under.Name] {
		theirs[f] = true
	}
	for _, f := range mine {
		if !theirs[f] {
			return false
		}
	}
	bad := p.Problems(model.Block)
	return len(mine) > 0 && len(bad) == 1 && bad[0].Rule == "conflict"
}

func firstProblem(p *model.PR) string {
	bad := p.Problems(model.Block)
	if len(bad) == 0 {
		bad = p.Problems(model.Open)
	}
	if len(bad) > 0 {
		if len(bad) > 1 {
			return fmt.Sprintf("%s (and %d more)", bad[0].Title, len(bad)-1)
		}
		return bad[0].Title
	}
	for _, g := range p.Checks {
		if g.Status == model.Unknown && g.Mode == "block" {
			return g.Name + ": " + g.Summary
		}
	}
	return "not proven"
}

// prove performs the merges, one after another, in a scratch checkout and runs
// the policy's verify commands after each. Pairwise checks cannot see three
// pull requests that only break together; this can.
func (s *Session) prove(plan *model.Plan, nodes []Node, pick []string, free func(string) bool, accept func(string, string, float64), drop func(string, string)) {
	wt, done, err := s.Repo.Worktree(s.BaseSHA)
	if err != nil {
		plan.Notes = append(plan.Notes, "the plan could not be tested: "+err.Error())
		for _, n := range pick {
			drop(n, "the merges could not be tried")
		}
		return
	}
	defer done()
	verify := func() (string, bool) {
		if err := checks.PreparePython(wt.Dir, s.Policy); err != nil {
			return err.Error(), false
		}
		if err := checks.Prepare(wt.Dir, s.modules, s.Policy); err != nil {
			return err.Error(), false
		}
		for _, cmd := range s.Policy.Verify {
			res, err := gitx.Run(wt.Dir, time.Duration(s.Policy.Minutes)*time.Minute, []string{"CI=true"}, "sh", "-c", cmd)
			if err != nil {
				return err.Error(), false
			}
			if res.TimedOut {
				return fmt.Sprintf("`%s` did not finish in %d minutes", cmd, s.Policy.Minutes), false
			}
			if res.Code != 0 {
				if bad := checks.Failing(wt.Dir, s.Policy); len(bad) > 0 {
					return strings.Join(bad, " and "), false
				}
				return "`" + cmd + "` fails", false
			}
		}
		return "", true
	}
	tests := len(s.Policy.Verify) > 0
	if !tests {
		plan.Notes = append(plan.Notes, "no verify commands in "+policy.File+", so the merges were tried but no tests were run on the result")
	} else if why, ok := verify(); !ok {
		plan.Notes = append(plan.Notes, fmt.Sprintf("%s is already failing: %s. Fix that first; nothing can be proven on top of it", s.Base, why))
		for _, n := range pick {
			drop(n, s.Base+" is already failing, so nothing can be proven on top of it")
		}
		return
	}
	plan.Verified = tests
	try := func(n string) string {
		t := time.Now()
		before, err := wt.Git("rev-parse", "HEAD")
		if err != nil {
			return err.Error()
		}
		undo := func() {
			wt.Git("merge", "--abort")
			wt.Git("reset", "-q", "--hard", before)
			wt.Git("clean", "-fdq")
		}
		wt.Git("clean", "-fdq")
		wt.Git("checkout", "-q", "--", ".") // drop anything the last test run edited
		if _, err := wt.Git("merge", "--no-ff", "--no-edit",
			"-m", "Merge "+n, plan.PR(n).Head); err != nil {
			undo()
			return "git cannot merge it on top of the ones before it"
		}
		proof := "merged cleanly"
		if tests {
			if why, ok := verify(); !ok {
				undo()
				return "fine alone and with each other pull request, " +
					"but once the ones before it are in, " + why
			}
			proof = "merged, then " + strings.Join(s.Policy.Verify, " and ") + " passed"
		}
		accept(n, proof, time.Since(t).Seconds())
		s.Log("%-8s %s", "merged", n)
		return ""
	}
	failed := map[string]bool{}
	for _, n := range pick {
		if !free(n) { // its parent was dropped
			continue
		}
		if why := try(n); why != "" {
			failed[n] = true
			drop(n, why)
			s.Log("%-8s %s: %s", "dropped", n, why)
		}
	}
	// If something was dropped, a pull request that was waiting for it may fit now.
	if len(failed) > 0 {
		chosen := map[string]bool{}
		for _, n := range pick {
			chosen[n] = true
		}
		for _, n := range order(nodes) {
			if chosen[n.Name] || !free(n.Name) {
				continue
			}
			if why := try(n.Name); why != "" {
				drop(n.Name, why)
			}
		}
	}
	if t, err := wt.Git("rev-parse", "HEAD^{tree}"); err == nil {
		plan.Tree = t
	}
}

// Context is a change between any two commits, judged by the base branch's policy.
func (s *Session) Context(base, head string) checks.Context {
	return checks.Context{Repo: s.Repo, Base: base, Head: head, Policy: s.Policy, Now: s.Now, Modules: s.modules, Known: s.Known, Shared: &s.shared}
}
