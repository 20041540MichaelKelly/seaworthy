// SPDX-License-Identifier: MIT

package checks

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/criteria"
	"github.com/20041540MichaelKelly/seaworthy/internal/model"
	"github.com/20041540MichaelKelly/seaworthy/internal/policy"
	"github.com/20041540MichaelKelly/seaworthy/internal/rename"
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
	found := p.findings("tests")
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
	for i, u := range edited {
		if i == 3 {
			out = append(out, model.Finding{Rule: "test-edited", Level: model.Warn, Title: plural(len(edited)-i, "more existing test") + " changed the same way"})
			break
		}
		f := model.Finding{Rule: "test-edited", Level: model.Warn, Title: "This change rewrites an existing test, and the original no longer passes: " + said(u.name),
			Detail: u.why, Fix: "Check that the old expectation really is out of date."}
		if u.unsure {
			f.Title = "An existing test could not be run against the new code: " + said(u.name)
			f.Fix = "Check by hand that what it guarded still holds."
		}
		out = append(out, f)
	}
	return out
}

func prepareEnv(p *policy.Policy) []string {
	if len(p.Prepare) == 0 {
		return nil
	}
	b, _ := json.Marshal(p.Prepare)
	return []string{"WATERTIGHT_PREPARE=" + string(b)}
}
