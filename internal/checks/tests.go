// SPDX-License-Identifier: MIT

package checks

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/criteria"
	"github.com/20041540MichaelKelly/seaworthy/internal/model"
	"github.com/20041540MichaelKelly/seaworthy/internal/policy"
	"github.com/20041540MichaelKelly/seaworthy/internal/rename"
	"github.com/20041540MichaelKelly/seaworthy/internal/review"
)

// ---- Tests: do they prove it works? ----

// proof is what Watertight found. Other checks use parts of it.
type proof struct {
	Verdict string
	Gates   []struct {
		ID, Title, Status, Summary string
		Failures, Warnings, Asks   []proofItem
	}
}

type proofItem struct {
	Path, What, Fix, Before, After, Output string
	Line                                   int
	Table                                  []sample
}

// sample is one call on the old code and on the new.
type sample struct{ Call, Before, After string }

func prove(c Context) (*proof, error) {
	dir, err := os.MkdirTemp(filepath.Dir(c.Repo.Dir), "proof-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	res, err := run("watertight", c.Repo.Dir, 45*time.Minute, prepareEnv(c.Policy), nil, "run", "--base", c.Base, "--head", c.Head, "--out", dir)
	if err != nil {
		return nil, err
	}
	var p proof
	b, err := os.ReadFile(filepath.Join(dir, "report.json"))
	if err != nil || json.Unmarshal(b, &p) != nil {
		return nil, fmt.Errorf("watertight stopped with code %d: %s", res.Code, tail(res.Err))
	}
	switch p.Verdict {
	case "pass", "fail", "inconclusive", "approval":
		return &p, nil
	}
	return nil, fmt.Errorf("watertight gave no verdict")
}

// belongs says which check answers for a part of Watertight's report.
func belongs(gate string) string {
	switch gate {
	case "probes", "visual":
		return "trial"
	case "spec":
		return "tickets"
	}
	return "tests"
}

func (p *proof) findings(check string) (out []model.Finding) {
	if p == nil {
		return nil
	}
	for _, g := range p.Gates {
		if belongs(g.ID) != check || g.ID == "locked" {
			continue
		}
		add := func(items []proofItem, lv model.Level) {
			for _, f := range items {
				if strings.Contains("/"+f.Path, "/.exhibit/") { // a script that belongs to a case is not part of the product
					continue
				}
				d := ""
				if f.Before != "" && g.ID == "mutation" {
					d = "Changing `" + f.Before + "` to `" + f.After + "` breaks no test."
				}
				if len(f.Table) > 0 {
					d = examples(f.Table, 2)
				}
				if d == "" && (g.ID == "tests" || g.ID == "commands") {
					d = telling(f.Output)
				}
				out = append(out, model.Finding{Rule: g.ID, Level: lv, File: f.Path, Line: f.Line, Title: strings.TrimSuffix(f.What, "."), Detail: d, Fix: f.Fix})
			}
		}
		if g.Status == "fail" && len(g.Failures) == 0 {
			g.Failures = []proofItem{{What: g.Title + ": " + g.Summary}}
		}
		if g.Status == "fail" {
			add(g.Failures, model.Block)
		}
		add(g.Asks, model.Warn)
		add(g.Warnings, model.Warn)
	}
	return
}

// blames marks the lines in which test runners, compilers and linters say what went wrong.
var blames = regexp.MustCompile(`(?i)^\s*(not ok \d|[✕✖✗✘×●]|FAIL(ED)?\b|--- FAIL|E\s{2,}\S|\w*Error\b.*:|.*\berror(\[| TS\d|:))`)

// telling picks the part of a command's output that says what went wrong.
func telling(out string) string {
	var said []string
	last, seen := "", map[string]bool{}
	for _, l := range strings.Split(colour.ReplaceAllString(out, ""), "\n") {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		last = l
		if blames.MatchString(l) && !seen[l] && len(said) < 3 {
			said, seen[l] = append(said, l), true
		}
	}
	if len(said) == 0 {
		said = []string{last}
	}
	for i, l := range said {
		if r := []rune(l); len(r) > 200 {
			said[i] = string(r[:200]) + "…"
		}
	}
	return strings.Join(said, " | ")
}

func examples(t []sample, n int) string {
	var s []string
	for _, x := range t[:min(n, len(t))] {
		s = append(s, fmt.Sprintf("%s gave %s and now gives %s", x.Call, x.Before, x.After))
	}
	return strings.Join(s, "; ") + "."
}

// about finds a worked example, old answer against new, for a function a test uses.
func (p *proof) about(test string) string {
	if p == nil {
		return ""
	}
	for _, g := range p.Gates {
		for _, a := range append(g.Asks, g.Failures...) {
			if len(a.Table) > 0 {
				if name, _, ok := strings.Cut(a.Table[0].Call, "("); ok && rename.Uses(test, name) {
					return examples(a.Table, 1)
				}
			}
		}
	}
	return ""
}

func tests(e *evidence) model.Check {
	if e.unsafe != "" {
		return failed("not run, because %s", e.unsafe)
	}
	p, err := prove(e.Context)
	if err != nil {
		return failed("%v", err)
	}
	e.proof = p
	out := model.Check{}
	r, rerr := e.tested()
	var open, good []string
	held := false // the suite passes, run where its own packages were installed
	for _, g := range p.Gates {
		held = held || g.ID == "tests" && g.Status == "pass"
		if belongs(g.ID) != "tests" {
			continue
		}
		switch {
		case g.Status == "unknown" && g.ID != "locked":
			open = append(open, lower(g.Title)+" ("+g.Summary+")")
		case g.Status == "pass" && g.ID == "tests":
			good = append(good, "pass")
		case g.Status == "pass" && g.ID == "failtopass":
			good = append(good, "fail without the change")
		case g.Status == "pass" && g.ID == "mutation":
			n, _, _ := strings.Cut(g.Summary, " (") // "7 of 7 deliberate breakages caught (100%, needs 80%)"
			good = append(good, "caught "+strings.TrimSuffix(n, " caught"))
		case g.ID == "locked" && rerr != nil && len(g.Asks) > 0: // no way to look closer
			for _, a := range g.Asks {
				out.Findings = append(out.Findings, model.Finding{Rule: "test-edited", Level: model.Warn, File: a.Path, Line: a.Line, Title: strings.TrimSuffix(strings.ReplaceAll(a.What, "This PR", "This pull request"), "."), Fix: a.Fix})
			}
		}
	}
	found, old := broken(e.gathered(p, p.findings("tests")))
	if old != "" {
		out.Blind = append(out.Blind, old)
	}
	found = unrun(found, r.after, e.apart)
	if rerr == nil {
		found = plain(e, r, found, held)
	}
	// Changed answers are easier to judge next to what was asked for.
	if asked, _, _ := Mentioned(e.Repo, e.Base, e.Head, e.About, e.Policy.Projects()).Claims(e.Tickets); len(asked) > 0 {
		for i := range found {
			if found[i].Rule == "behaviour" {
				found[i].Fix = "Check that this is what " + asked[0].ID + " asks for, and nothing else: \"" + asked[0].Text + "\"."
				if len(asked) > 1 {
					found[i].Fix = "Check that this is what the ticket asks for, and nothing else."
				}
			}
		}
	}
	out.Findings = append(found, out.Findings...)
	bad := 0
	for _, f := range out.Findings {
		if f.Level == model.Block {
			bad++
		}
	}
	for _, f := range out.Findings {
		if f.Rule == "failed-before" && bad == 0 && p.Verdict == "fail" {
			p.Verdict, open = "inconclusive", append(open, "its tests were already failing")
		}
	}
	switch {
	case p.Verdict == "inconclusive" && bad == 0 && len(open) == 0 && settingsOnly(e.files):
		out.Summary = "only settings changed, and no test could cover those"
	case p.Verdict == "inconclusive" && bad == 0:
		out.Status, out.Summary = model.Unknown, "could not finish: "+strings.Join(open, ", ")
		if len(open) == 0 {
			out.Summary = "nothing in this change could be checked"
		}
	case bad > 0:
		out.Summary = plural(bad, "problem")
	case len(good) == 0:
		out.Summary = "nothing here needed a test"
	default:
		out.Summary = "its tests " + strings.Join(good, ", ")
	}
	return out
}

var colour = regexp.MustCompile("\x1b\\[[0-9;]*[A-Za-z]")

var setting = regexp.MustCompile(`^(seaworthy\.json|\.github/workflows/[^/]+\.ya?ml|(.*/)?\.exhibit/(app\.json|\.gitignore))$`)

// settingsOnly says whether all that changed is how the project is checked.
// That is for a person to read, which other findings ask for, not for a test.
func settingsOnly(files []string) bool {
	for _, f := range files {
		if !setting.MatchString(f) {
			return false
		}
	}
	return len(files) > 0
}

// plain replaces "npm test fails" with which test, and why.
func plain(e *evidence, r runs, fs []model.Finding, held bool) []model.Finding {
	was := map[string]string{}
	for _, c := range r.before {
		was[c.Name] = c.State
	}
	ups, bad, stood := r.upsets(), []criteria.Case{}, []string{}
	for _, c := range r.after {
		if c.State == "fail" && was[c.Name] == "fail" {
			stood = append(stood, said(c.Name))
		} else if c.State == "fail" {
			bad = append(bad, c)
		}
	}
	if held { // so whatever stops them here is this machine's doing
		stood = nil
	}
	var out []model.Finding
	failing := false
	for _, f := range fs {
		// Watertight goes by the suite as a whole. With each test's own result, what is new can be told from what is old.
		if f.Rule == "tests" && (f.Level == model.Block || len(stood) > 0) {
			failing = failing || f.Level == model.Block || len(bad) > 0
			continue
		}
		out = append(out, f)
	}
	if n := len(stood); n > 0 {
		f := model.Finding{Rule: "failed-before", Level: model.Warn, Title: "This test was already failing: " + stood[0], Fix: "Nothing to do with this change. Until it is fixed, it cannot catch anything."}
		if n > 1 {
			f.Title, f.Detail = plural(n, "test")+" were already failing", "Such as: "+strings.Join(stood[:min(n, 3)], "; ")+"."
			f.Fix = "Nothing to do with this change. Until they are fixed, they cannot catch anything."
		}
		out = append(out, f)
	}
	if failing {
		n := len(out)
		stale := false
		for _, x := range r.renamed {
			for _, f := range keys(r.carried) {
				b, ok := e.Repo.Show(e.Head, f)
				if ok && rename.Uses(string(b), x.Old) && !rename.Uses(string(b), x.New) {
					stale = true
					out = append(out, model.Finding{Rule: "old-name", Level: model.Block, File: f,
						Title:  fmt.Sprintf("`%s` is now `%s`, but this test still uses the old name", x.Old, x.New),
						Detail: "Nothing else is wrong with it: with the new name in place it passes.",
						Fix:    fmt.Sprintf("Use `%s` in the test, or keep `%s` as an alias.", x.New, x.Old)})
				}
			}
		}
		if len(ups) > 0 { // so something else is wrong with it
			for i := n; i < len(out); i++ {
				out[i].Detail = ""
			}
		}
		if !stale || len(ups) > 0 {
			for i, c := range bad {
				if i == 5 {
					out = append(out, model.Finding{Rule: "test-fails", Level: model.Block, Title: plural(len(bad)-i, "more test") + " fail"})
					break
				}
				f := model.Finding{Rule: "test-fails", Level: model.Block, Title: "This test fails: " + said(c.Name), Detail: c.Why, Fix: "Fix the test, or the code it caught."}
				if was[c.Name] == "pass" {
					f.Title = "This test passed before this change and fails now: " + said(c.Name)
				}
				out = append(out, f)
			}
			if len(bad) == 0 && len(stood) == 0 {
				for _, f := range fs {
					if f.Rule == "tests" {
						out = append(out, f)
					}
				}
			}
		}
	}
	// Existing tests this change edited, whose old version the new code fails.
	// Ones that carry a promise are the tickets check's business.
	var edited []upset
	broke := map[string]bool{}
	for _, c := range bad {
		broke[c.Name] = true
	}
	for _, u := range ups {
		if len(criteria.IDs(u.name, e.Policy.Projects())) == 0 && !broke[u.name] {
			edited = append(edited, u)
		}
	}
	return append(out, rewritten(edited)...)
}

// Many runners put the file in front of a test's name, some of them twice.
var namedIn = regexp.MustCompile(`^(?:[\w@./+-]+\.(?:[cm]?[jt]sx?|py)\s+)?([\w@./+-]+\.(?:[cm]?[jt]sx?|py))(?:\s+|::)`)

// rewritten says it once for each test file, however many tests in it changed.
func rewritten(edited []upset) (out []model.Finding) {
	type pile struct {
		file   string
		unsure bool
		all    []upset
	}
	var piles []*pile
	for _, u := range edited {
		file, name := "", u.name
		if m := namedIn.FindStringSubmatch(name); m != nil {
			file, name = m[1], name[len(m[0]):]
		}
		var in *pile
		for _, p := range piles {
			if p.file == file && p.unsure == u.unsure && file != "" {
				in = p
			}
		}
		if in == nil {
			in = &pile{file: file, unsure: u.unsure}
			piles = append(piles, in)
		}
		u.name = said(name)
		in.all = append(in.all, u)
	}
	for i, p := range piles {
		if i == 3 {
			n := 0
			for _, q := range piles[i:] {
				n += len(q.all)
			}
			return append(out, model.Finding{Rule: "test-edited", Level: model.Warn, Title: plural(n, "more existing test") + " changed the same way"})
		}
		one := p.all[0]
		f := model.Finding{Rule: "test-edited", Level: model.Warn, File: p.file, Title: "This change rewrites an existing test, and the original no longer passes: " + one.name,
			Detail: one.why, Fix: "Check that the old expectation really is out of date."}
		if n := len(p.all); n > 1 {
			f.Title, f.Detail = fmt.Sprintf("This change rewrites %d existing tests in one file, and the originals no longer pass", n), "Such as: "+one.name+". "+one.why
			f.Fix = "Check that the old expectations really are out of date."
		}
		if p.unsure {
			f.Title, f.Fix = "An existing test could not be run against the new code: "+one.name, "Check by hand that what it guarded still holds."
			if n := len(p.all); n > 1 {
				f.Title = fmt.Sprintf("%d existing tests in one file could not be run against the new code", n)
			}
		}
		out = append(out, f)
	}
	return out
}

var (
	ticked  = regexp.MustCompile("`([^`]+)`")
	already = regexp.MustCompile("^`(.+?)(?:\\s+\\(in ([^)]*)\\))?` already fails without this change$")
)

// broken takes out the commands that failed before this change too. They are
// not its doing, and said on every pull request they would hide what is.
func broken(fs []model.Finding) (left []model.Finding, said string) {
	in := map[string][]string{}
	var order []string
	for _, f := range fs {
		m := already.FindStringSubmatch(f.Title)
		if f.Rule != "commands" || f.Level != model.Warn || m == nil {
			left = append(left, f)
			continue
		}
		cmd := strings.TrimPrefix(m[1], "npx --no-install ")
		if _, had := in[cmd]; !had {
			order = append(order, cmd)
		}
		if in[cmd] = append(in[cmd], m[2]); m[2] == "" {
			in[cmd][len(in[cmd])-1] = "the top folder"
		}
	}
	for _, cmd := range order {
		if said != "" {
			said += "; "
		}
		said += "`" + cmd + "` in " + firstOf(in[cmd], 3)
	}
	if said != "" {
		said = "what these say about it, because they were failing already: " + said
	}
	return
}

// apart says whether a file has tests for a browser that the project's own test
// command does not run, and whether it is code at all.
func (e *evidence) apart(file string) (is, code bool) {
	b, ok := e.Repo.Show(e.Head, file)
	if !ok || !regexp.MustCompile(`\.[cm]?[jt]sx?$`).MatchString(file) {
		return false, false
	}
	m := regexp.MustCompile(`['"](@playwright|playwright|cypress|@wdio|webdriverio|testcafe|nightwatch)[/'"-]`).FindSubmatch(b)
	if m == nil {
		return false, true
	}
	var j struct{ Scripts map[string]string }
	for dir := path.Dir(file); ; dir = path.Dir(dir) {
		if b, ok := e.Repo.Show(e.Head, path.Join(dir, "package.json")); ok {
			if json.Unmarshal(b, &j); strings.Contains(j.Scripts["test"], strings.Trim(string(m[1]), "@")) {
				return false, true
			}
		}
		if dir == "." || dir == "/" {
			return true, true
		}
	}
}

// unrun corrects a complaint that new tests pass on the old code, when they
// were never run at all: a browser test often has a command of its own.
func unrun(fs []model.Finding, ran []criteria.Case, apart func(string) (bool, bool)) (out []model.Finding) {
	named := false // whether this runner says which file a test is in
	for _, c := range ran {
		named = named || namedIn.MatchString(c.Name)
	}
	for _, f := range fs {
		if f.Rule != "failtopass" || !strings.HasPrefix(f.Title, "The new tests pass on the old code too") {
			out = append(out, f)
			continue
		}
		var idle, asked []string
		for _, m := range ticked.FindAllStringSubmatch(f.Title, -1) {
			on, code := false, true
			if !named { // nobody made a list, so it goes by what is in the file
				on, code = apart(m[1])
				on = !on
			}
			for _, c := range ran {
				on = on || strings.Contains(c.Name, m[1])
			}
			if !code {
				continue // a text that goes with them
			}
			if asked = append(asked, m[1]); !on {
				idle = append(idle, m[1])
			}
		}
		if len(idle) == len(asked) && len(idle) > 0 {
			out = append(out, model.Finding{Rule: "not-run", Level: model.Warn, File: idle[0], Title: "The tests it changes are not run by the project's own test command: " + firstOf(idle, 2),
				Detail: "So whether they pass, and whether they would notice if this change were taken out, is not known here.", Fix: "Check that they pass where they do run, such as in CI."})
			continue
		}
		out = append(out, f)
	}
	return
}

var (
	score = regexp.MustCompile(`^(\d+) of (\d+) `)
	// How big a limit is, somebody decided. No test can say whether it is right.
	amount = regexp.MustCompile("^Changing `\\s*(?:export\\s+)?(?:const|final|static)?\\s*[A-Z][A-Z0-9_]*\\s*(?::\\s*\\w+\\s*)?=\\s*-?[\\d_.*\\s]+;?`")
)

// howMuch says whether a breakage only changed how big some limit is.
func howMuch(detail string) bool {
	if amount.MatchString(detail) {
		return true
	}
	m := regexp.MustCompile("(?s)^Changing `(.*)` to `(.*)` breaks no test").FindStringSubmatch(detail)
	if m == nil {
		return false
	}
	i := 0
	for i < len(m[1]) && i < len(m[2]) && m[1][i] == m[2][i] {
		i++
	}
	return regexp.MustCompile(`(?i)(limit|max|size|timeout|delay|ttl|retries|attempts)\w*\s*(:\s*number\s*)?=\s*[\d_]*$`).MatchString(m[1][:i]) && regexp.MustCompile(`^\d|\d$`).MatchString(m[1][max(i-1, 0):min(i+1, len(m[1]))])
}

// gathered puts the breakages that no test noticed together by the function
// they are in. A dozen lines about one function are one thing to do.
func (e *evidence) gathered(p *proof, fs []model.Finding) []model.Finding {
	type spot struct {
		at    int // in out
		in    string
		lines []int
	}
	var out []model.Finding
	spots := map[string]*spot{}
	small := 0
	for _, f := range fs {
		if f.Rule != "mutation" || !strings.HasPrefix(f.Detail, "Changing `") {
			out = append(out, f)
			continue
		}
		if howMuch(f.Detail) {
			small++
			continue
		}
		b, _ := e.Repo.Show(e.Head, f.File)
		in := review.Around(f.File, string(b), f.Line)
		key := string(f.Level) + f.File + "\x00" + in
		if spots[key] == nil {
			spots[key] = &spot{at: len(out), in: in}
			out = append(out, f)
		}
		spots[key].lines = append(spots[key].lines, f.Line)
	}
	for _, s := range spots {
		if len(s.lines) < 2 {
			continue
		}
		f, what := &out[s.at], "`"+s.in+"`"
		if s.in == "" {
			what = "This file"
		}
		f.Title = fmt.Sprintf("%s can be broken in %d places without a test noticing", what, len(s.lines))
		f.Detail = "Lines " + numbers(s.lines) + ". For example: " + lower(f.Detail)
		f.Fix = "Add a test that looks at what it gives back in those cases."
	}
	// With the amounts left out, enough may have been caught after all.
	for _, g := range p.Gates {
		m := score.FindStringSubmatch(g.Summary)
		if g.ID != "mutation" || m == nil || small == 0 {
			continue
		}
		caught, _ := strconv.Atoi(m[1])
		if all, _ := strconv.Atoi(m[2]); all > small && caught*5 >= (all-small)*4 {
			for i := range out {
				if out[i].Rule == "mutation" && out[i].Level == model.Block {
					out[i].Level = model.Warn
				}
			}
		}
	}
	return out
}

// numbers lists lines in order: 3, 5 and 8.
func numbers(ns []int) string {
	sort.Ints(ns)
	var s []string
	for i, n := range ns {
		if i == 0 || n != ns[i-1] {
			s = append(s, strconv.Itoa(n))
		}
	}
	if len(s) > 8 {
		return strings.Join(s[:8], ", ") + fmt.Sprintf(" and %d more", len(s)-8)
	}
	if len(s) == 1 {
		return s[0]
	}
	return strings.Join(s[:len(s)-1], ", ") + " and " + s[len(s)-1]
}

func prepareEnv(p *policy.Policy) []string {
	if len(p.Prepare) == 0 {
		return nil
	}
	b, _ := json.Marshal(p.Prepare)
	return []string{"WATERTIGHT_PREPARE=" + string(b)}
}
