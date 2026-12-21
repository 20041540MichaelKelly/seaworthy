package gates

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/criteria"
	"github.com/20041540MichaelKelly/seaworthy/internal/gitx"
	"github.com/20041540MichaelKelly/seaworthy/internal/model"
	"github.com/20041540MichaelKelly/seaworthy/internal/policy"
)

// ---- Criteria: does it do what the ticket asked, and keep what was promised? ----

var testFile = regexp.MustCompile(`(?i)(\.(test|spec|cy)\.[cm]?[jt]sx?$|_test\.(go|py|rb|exs|dart)$|_spec\.rb$|(^|/)test_[^/]+\.py$|(^|/)conftest\.py$|(^|/)(__tests__|__mocks__|__snapshots__|tests?|spec|e2e|cypress|testdata|fixtures)/|Tests?\.(java|kt|scala|cs|php|swift)$|\.feature$)`)

// Mentioned finds the tickets a pull request names, in its branch, title and commits.
func Mentioned(repo gitx.Repo, base, head, about string, projects []string) criteria.Named {
	log, _ := repo.Git("log", "--format=%B", base+".."+head)
	return criteria.Mentions(about+"\n"+log, projects)
}

// results runs the project's tests in dir and reads each one's outcome.
func results(dir, modules string, g policy.Gate, limit time.Duration) ([]criteria.Case, error) {
	if g.Run == "" {
		return nil, errors.New("no run command in " + policy.File)
	}
	if modules != "" {
		os.Symlink(modules, filepath.Join(dir, "node_modules"))
	}
	found := func() []string {
		m, _ := filepath.Glob(filepath.Join(dir, g.Report))
		return m
	}
	if g.Report != "" { // a report committed to the repository is not a result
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
	if g.Report == "" {
		cs, err := criteria.Parse([]byte(res.Out))
		if err != nil {
			err = fmt.Errorf("%w (the command ended with code %d: %s)", err, res.Code, tail(res.Err))
		}
		return cs, err
	}
	var out []criteria.Case
	fs := found()
	if len(fs) == 0 {
		return nil, fmt.Errorf("no report at %s (the command ended with code %d: %s)", g.Report, res.Code, tail(res.Err))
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

// Failing lists tests tagged with a criterion that fail in dir, in words.
func Failing(dir, modules string, p *policy.Policy) []string {
	g := p.Gates["criteria"]
	if g.Mode == "off" || g.Run == "" {
		return nil
	}
	cs, err := results(dir, modules, g, time.Duration(p.Minutes)*time.Minute)
	if err != nil {
		return nil
	}
	var out []string
	for _, c := range cs {
		if ids := criteria.IDs(c.Name, g.Projects); c.State == "fail" && len(ids) > 0 {
			out = append(out, ids[0]+" ("+said(c.Name)+")")
		}
	}
	sort.Strings(out)
	return out
}

// said turns a test name into the promise it makes.
func said(name string) string {
	s := criteria.Plain(name)
	s = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "test "))
	return strings.ReplaceAll(s, "_", " ")
}

type judge struct {
	Context
	g     policy.Gate
	limit time.Duration
}

// on runs the tests on a commit, after laying other versions of files over it.
func (j judge) on(sha string, over map[string]string) (map[string]criteria.Outcome, error) {
	wt, done, err := j.Repo.Worktree(sha)
	if err != nil {
		return nil, err
	}
	defer done()
	for f, from := range over {
		p := filepath.Join(wt.Dir, f)
		b, ok := j.Repo.Show(from, f)
		if !ok {
			os.Remove(p)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(p, b, 0o644); err != nil {
			return nil, err
		}
	}
	cs, err := results(wt.Dir, j.Modules, j.g, j.limit)
	return criteria.ByCriterion(cs, j.g.Projects), err
}

func judgeCriteria(c Context, g policy.Gate) model.Gate {
	j := judge{c, g, time.Duration(c.Policy.Minutes) * time.Minute}
	named := Mentioned(c.Repo, c.Base, c.Head, c.About, g.Projects)
	asked, absent, unknown := named.Claims(c.Tickets)
	out := model.Gate{Basis: named.Basis(c.Tickets)}
	add := func(rule string, lv model.Level, file, title, detail, fix string) {
		out.Findings = append(out.Findings, model.Finding{Rule: rule, Level: lv, File: file, Title: title, Detail: detail, Fix: fix})
	}
	doubt := model.Warn
	if g.Strict {
		doubt = model.Block
	}

	files, err := c.Repo.Changed(c.Base, c.Head)
	if err != nil {
		return failed("%v", err)
	}
	before, err := j.on(c.Base, nil)
	if err != nil {
		return failed("on the base branch: %v", err)
	}
	after, err := j.on(c.Head, nil)
	if err != nil {
		return failed("%v", err)
	}

	// 1. Promises already on the base branch. They are checked with the tests as
	// they were before this change, so editing a test cannot hide a break.
	freed := map[string]string{}
	for _, a := range asked {
		for _, id := range a.Replaces {
			freed[id] = a.ID
		}
	}
	where, old := c.promises(g.Projects)
	touched := map[string]string{}
	for _, f := range files {
		if old[f] {
			touched[f] = c.Base
		}
	}
	held := after
	if len(touched) > 0 {
		if held, err = j.on(c.Head, touched); err != nil {
			return failed("with the original tests: %v", err)
		}
	}
	broke := 0
	for _, id := range keys(before) {
		if !before[id].OK() {
			continue // it was not holding before either
		}
		p := model.Claim{ID: id, Text: said(before[id].Names[0]), State: model.Kept}
		if t := c.criterion(id); t != "" {
			p.Text = t
		}
		if by := freed[id]; by != "" {
			continue // the ticket itself says this one is replaced
		}
		switch {
		case !held[id].OK():
			p.State, broke = model.Broken, broke+1
			d := "Its test passed before this change and fails after it."
			if _, edited := touched[where[id]]; edited {
				d = "This change also edits the test that guards it. The original test fails on the new code."
			}
			add("promise-broken", model.Block, where[id], "Breaks a promise already made, "+id+": "+p.Text, d,
				"Keep the promise. If the business has changed its mind, the new ticket has to say so: \"replaces "+id+"\".")
		case !after[id].Any():
			p.State, broke = model.Broken, broke+1
			add("promise-dropped", model.Block, where[id], "Removes the only test that guards "+id+": "+p.Text, "The code still keeps the promise today, but nothing would notice if it stopped.", "Put the test back.")
		}
		out.Kept = append(out.Kept, p)
	}

	// 2. What this ticket asked for.
	for _, k := range absent {
		why := "it was not among the tickets supplied, or does not exist"
		if c.Tickets == nil {
			why = "no tickets were supplied"
		}
		out.Status, out.Summary = model.Unknown, k+" could not be read: "+why
	}
	for _, id := range unknown {
		add("not-on-ticket", model.Block, "", id+" is not on the ticket", "The pull request says it delivers "+id+", and the ticket has no such criterion.", "Correct the number, or add the criterion to the ticket.")
	}
	if len(named.Keys) == 0 && g.Ticket {
		add("no-ticket", model.Block, "", "This pull request names no ticket", "", "Put the ticket in the branch name or title, for example "+g.Projects[0]+"-123.")
	}
	for _, k := range named.Keys {
		if t := c.Tickets[k]; t != nil && len(t.Criteria) == 0 {
			add("no-criteria", doubt, "", k+" has no acceptance criteria", "There is nothing to hold this change against.", "Add an \"Acceptance criteria\" list to the ticket.")
		}
	}
	if len(asked) > 0 {
		over := map[string]string{}
		for _, f := range files {
			if testFile.MatchString(f) {
				over[f] = c.Head
			}
		}
		without, err := j.on(c.Base, over) // the new tests, without the change
		if err != nil {
			without = map[string]criteria.Outcome{} // they cannot even load without it
		}
		code := c.changedText(files)
		hand := byHand(c.QA, c.Head)
		for _, a := range asked {
			o, cl := after[a.ID], model.Claim{ID: a.ID, Text: a.Text, State: model.Shown}
			name := fmt.Sprintf("Name a test \"[%s] %s\", or have someone try it and record it.", a.ID, a.Text)
			switch {
			case o.Fail > 0:
				cl.State = model.Broken
				add("criterion-fails", model.Block, "", a.ID+" is not met: "+a.Text, "Its test fails.", "Fix the code. If the ticket is wrong, change the ticket.")
			case !o.OK() && hand[a.ID]:
				cl.State = model.ByHand
			case !o.OK():
				cl.State = model.Absent
				what := "No test names it."
				if o.Any() {
					what = "Its test is skipped."
				}
				add("criterion-absent", model.Block, "", "Nothing shows "+a.ID+": "+a.Text, what, name)
			default:
				if without[a.ID].OK() {
					cl.State = model.Doubt
					add("criterion-already", doubt, "", a.ID+" passes without this change too: "+a.Text, "Its test gives the same answer on the old code, so it says nothing about this change.", "Make the test check what is new. If this was already true, say so on the ticket.")
				}
				if miss := criteria.Absent(a.Text, code); len(miss) > 0 {
					cl.State = model.Doubt
					add("criterion-figure", doubt, "", fmt.Sprintf("%s says %s. Neither the changed code nor its tests do", a.ID, strings.Join(miss, " and ")), "The ticket: \""+a.Text+"\". The code and its tests agree with each other, but not visibly with the ticket.", "Check the figure against the ticket. If it is right but written another way, add a waiver with the reason.")
				}
				if !criteria.SameTopic(a.Text, o.Names) {
					cl.State = model.Doubt
					add("criterion-other", doubt, "", "The test tagged "+a.ID+" seems to be about something else", "The ticket: \""+a.Text+"\". The test: \""+said(o.Names[0])+"\".", "Tag the right test, or check whether the ticket was renumbered.")
				}
			}
			if v := criteria.Vague(a.Text); v != "" {
				add("criterion-vague", model.Warn, "", fmt.Sprintf("%s says \"%s\", which no test can settle", a.ID, v), "The ticket: \""+a.Text+"\".", "Ask for a figure or an example.")
			}
			out.Claims = append(out.Claims, cl)
		}
	}

	// 3. In a sentence.
	if out.Status == model.Unknown {
		return out
	}
	n := 0
	for _, a := range out.Claims {
		if a.State == model.Shown || a.State == model.ByHand {
			n++
		}
	}
	var say []string
	if len(out.Claims) > 0 {
		say = append(say, fmt.Sprintf("%d of %s shown", n, strings.Replace(plural(len(out.Claims), "criterion"), "criterions", "criteria", 1)))
	}
	if len(out.Kept) > 0 {
		say = append(say, fmt.Sprintf("%d of %s kept", len(out.Kept)-broke, plural(len(out.Kept), "earlier promise")))
	}
	if len(named.Keys) == 0 {
		say = append(say, "names no ticket")
	}
	out.Summary = strings.Join(say, ", ")
	if len(say) == 1 && len(named.Keys) == 0 && len(out.Findings) == 0 {
		out.Status = model.Skipped
	}
	return out
}

func keys(m map[string]criteria.Outcome) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (c Context) criterion(id string) string {
	key, _, _ := strings.Cut(id, ".")
	if t := c.Tickets[key]; t != nil {
		for _, x := range t.Criteria {
			if x.ID == id {
				return x.Text
			}
		}
	}
	return ""
}

// promises finds the base branch's tagged tests: criterion to file, and the
// set of files that hold any.
func (c Context) promises(projects []string) (map[string]string, map[string]bool) {
	where, files := map[string]string{}, map[string]bool{}
	list, _ := c.Repo.Git("ls-tree", "-r", "-z", "--name-only", c.Base)
	for _, f := range strings.Split(list, "\x00") {
		if !testFile.MatchString(f) {
			continue
		}
		b, ok := c.Repo.Show(c.Base, f)
		if !ok || len(b) > 1<<20 {
			continue
		}
		for _, id := range criteria.IDs(string(b), projects) {
			files[f] = true
			if where[id] == "" {
				where[id] = f
			}
		}
	}
	return where, files
}

func (c Context) changedText(files []string) string {
	var b strings.Builder
	for _, f := range files {
		if t, ok := c.Repo.Show(c.Head, f); ok && len(t) < 1<<20 && !strings.Contains(string(t[:min(len(t), 8000)]), "\x00") {
			b.Write(t)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

var (
	handLine = regexp.MustCompile(`(?m)^\s*[-*]?\s*([A-Z][A-Z0-9]+-\d+\.\d+)\s*:\s*PASS\b`)
	handSHA  = regexp.MustCompile(`(?mi)^\s*[-*]?\s*commit:\s*([0-9a-f]{7,40})\b`)
)

// byHand reads criteria a person tried, from criteria.md in the QA run. It only
// counts for the commit it names.
func byHand(qa, head string) map[string]bool {
	out := map[string]bool{}
	b, err := os.ReadFile(filepath.Join(qa, "criteria.md"))
	if qa == "" || err != nil {
		return out
	}
	m := handSHA.FindSubmatch(b)
	if m == nil || !strings.HasPrefix(head, string(m[1])) {
		return out
	}
	for _, l := range handLine.FindAllSubmatch(b, -1) {
		out[string(l[1])] = true
	}
	return out
}
