// SPDX-License-Identifier: MIT

package checks

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/20041540MichaelKelly/seaworthy/internal/criteria"
	"github.com/20041540MichaelKelly/seaworthy/internal/gitx"
	"github.com/20041540MichaelKelly/seaworthy/internal/model"
	"github.com/20041540MichaelKelly/seaworthy/internal/rename"
	"github.com/20041540MichaelKelly/seaworthy/internal/ruling"
)

// ---- Tickets: does it do what was asked, and keep what was promised? ----

// Mentioned finds the tickets a pull request names, in its branch, title and commits.
func Mentioned(repo gitx.Repo, base, head, about string, projects []string) criteria.Named {
	log, _ := repo.Git("log", "--format=%B", base+".."+head)
	n := criteria.Mentions(about+"\n"+log, projects)
	there := n.Keys[:0:0]
	for _, k := range n.Keys { // "ruling-3" in a sentence is only a ruling if there is one
		if _, ok := repo.Show(head, ruling.Dir+"/"+k+".json"); ok || !ruling.Is(k) {
			there = append(there, k)
		}
	}
	n.Keys = there
	return n
}

func tickets(e *evidence) model.Check {
	c, g := e.Context, e.Policy.Tickets
	named := Mentioned(c.Repo, c.Base, c.Head, c.About, g.Projects)
	asked, absent, unknown := named.Claims(c.Tickets)
	out := model.Check{Basis: named.Basis(c.Tickets)}
	stop := func(format string, a ...any) model.Check {
		out.Status, out.Summary = model.Unknown, fmt.Sprintf(format, a...)
		return out
	}
	if e.unsafe != "" {
		return stop("not run, because %s", e.unsafe)
	}
	add := func(rule string, lv model.Level, file, title, detail, fix string) {
		out.Findings = append(out.Findings, model.Finding{Rule: rule, Level: lv, File: file, Title: title, Detail: detail, Fix: fix})
	}
	doubt := model.Warn
	if g.Strict {
		doubt = model.Block
	}
	r, err := e.tested()
	if err != nil {
		return stop("%v", err)
	}
	files := e.files
	before, after := criteria.ByCriterion(r.before, g.Projects), criteria.ByCriterion(r.after, g.Projects)
	held := criteria.ByCriterion(r.original, g.Projects)

	// 1. Promises already on the base branch. They are checked with the tests as
	// they were before this change, so editing a test cannot hide a break.
	freed := map[string]string{}
	for _, a := range asked {
		for _, id := range a.Replaces {
			freed[id] = a.ID
		}
	}
	where, guard := c.promises(c.Base, g.Projects)
	_, guards := c.promises(c.Head, g.Projects)
	broke, unsure := 0, 0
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
		file, o := where[id], held[id]
		switch {
		case !o.OK() && (!o.Any() || o.Fail == 0 || missing.MatchString(o.Why)):
			p.State, unsure = model.Unsure, unsure+1
			d := "Its original test cannot find the code it was about."
			if l := r.lostIn(file); l != "" {
				d = "Its original test uses " + l + ", which is gone, and nothing clearly took its place."
			}
			add("promise-unsure", model.Open, file, "Cannot tell whether "+id+" still holds: "+p.Text, d,
				"Keep the old name as an alias, or do the rename in a pull request of its own.")
		case !o.OK():
			p.State, broke = model.Broken, broke+1
			d := "Its test passed before this change and fails after it"
			if r.carried[file] {
				d = "This change also edits the test that guards it. The original test fails on the new code"
				if b, _ := c.Repo.Show(c.Head, file); string(b) == guard[file] {
					d = "The original test fails on the new code"
				}
				if f := r.followed(file); f != "" {
					d += ", even after allowing for the rename (" + f + ")"
				}
			}
			if o.Why != "" {
				d += ": " + o.Why
			}
			d += "."
			if by, how := e.ruled(id); how != "" {
				add("ruling-broken", model.Block, file, "Breaks a ruling already made, "+id+": "+p.Text, how+" "+d,
					"Fix the code. If it was the wrong call, "+by+" or whoever owns it now makes a new ruling that replaces it.")
				break
			}
			if x := e.moved(guard[file]); x != "" {
				d += " For example, " + x
			} else if x := e.proof.about(guard[file]); x != "" {
				d += " For example, " + x
			}
			add("promise-broken", model.Block, file, "Breaks a promise already made, "+id+": "+p.Text, d,
				"Keep the promise. If the business has changed its mind, the new ticket has to say so: \"replaces "+id+"\".")
		case file != "" && !tagged(guards, id, g.Projects) || file == "" && !after[id].Any():
			p.State, broke = model.Broken, broke+1
			add("promise-dropped", model.Block, file, "Removes the only test that guards "+id+": "+p.Text, "The code still keeps the promise today, but nothing would notice if it stopped.", "Put the test back.")
		case r.carried[file] && guards[file] != guard[file] && !guarded(rename.Carry(file, guard[file], r.renamed, r.moved), guards, id, g.Projects):
			add("promise-retested", model.Warn, file, "Rewrites the test that guards "+id+": "+p.Text, "The promise holds today. From now on it would be checked by the new wording.", "Check that the new test still asks for as much as the old one.")
		}
		out.Kept = append(out.Kept, p)
	}
	out.Findings = append(out.Findings, e.overruled()...)
	for _, f := range e.proof.findings("tickets") {
		out.Findings = append(out.Findings, f)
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
	if len(named.Keys) == 0 && g.Needed {
		add("no-ticket", model.Block, "", "This pull request names no ticket", "", "Put the ticket in the branch name or title, for example "+g.Projects[0]+"-123.")
	}
	for _, k := range named.Keys {
		if t := c.Tickets[k]; t != nil && len(t.Criteria) == 0 {
			add("no-criteria", doubt, "", k+" has no acceptance criteria", "There is nothing to hold this change against.", "Add an \"Acceptance criteria\" list to the ticket.")
		}
	}
	var written []criteria.Criterion // as opposed to ruled on, where the ruling is its own test
	for _, a := range asked {
		if !ruling.Is(a.ID) {
			written = append(written, a)
			continue
		}
		o, cl := after[a.ID], model.Claim{ID: a.ID, Text: a.Text, State: model.Shown}
		switch {
		case o.Fail > 0:
			cl.State = model.Broken
			add("ruling-broken", model.Block, "", "Does not do what was ruled, "+a.ID+": "+a.Text, strings.TrimSpace("Its test fails. "+o.Why), "Fix the code. If the ruling was wrong, a person makes a new one that replaces it.")
		case !o.OK():
			cl.State = model.Absent
			add("ruling-untested", model.Block, "", "Nothing runs the test for "+a.ID+": "+a.Text, "The project's test command does not pick it up.", "Run `seaworthy rulings` to write it, or give the ruling's file a \"tests\" folder that is picked up.")
		}
		out.Claims = append(out.Claims, cl)
	}
	if asked = written; len(asked) > 0 {
		over, back, home := map[string][]byte{}, []rename.Rename{}, map[string]string{}
		for _, x := range r.renamed { // so a new name alone does not make a test look new
			back = append(back, rename.Rename{Old: x.New, New: x.Old})
		}
		for old, now := range r.moved {
			home[now] = old
		}
		for _, f := range files {
			if testFile.MatchString(f) {
				if b, ok := c.Repo.Show(c.Head, f); ok {
					over[f] = []byte(rename.Carry(f, string(b), back, home))
				} else {
					over[f] = nil
				}
			}
		}
		cs, _ := c.on(c.Base, over) // the new tests, without the change; an error means they cannot even load
		without := criteria.ByCriterion(cs, g.Projects)
		code := c.changedText(files)
		hand := byHand(c.QA, c.Head)
		for _, a := range asked {
			o, cl := after[a.ID], model.Claim{ID: a.ID, Text: a.Text, State: model.Shown}
			name := fmt.Sprintf("Name a test \"[%s] %s\", or give \"criterion\": \"%s\" to a check in an Exhibit case.", a.ID, a.Text, a.ID)
			switch {
			case o.Fail > 0:
				cl.State = model.Broken
				add("criterion-fails", model.Block, "", a.ID+" is not met: "+a.Text, strings.TrimSpace("Its test fails. "+o.Why), "Fix the code. If the ticket is wrong, change the ticket.")
			case !o.OK() && e.tried[a.ID]:
				cl.State = model.Tried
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
		if a.State == model.Shown || a.State == model.ByHand || a.State == model.Tried {
			n++
		}
	}
	var say []string
	if len(out.Claims) > 0 {
		say = append(say, fmt.Sprintf("%d of %s shown", n, plural(len(out.Claims), "criterion")))
	}
	if len(out.Kept) > 0 {
		say = append(say, fmt.Sprintf("%d of %s kept", len(out.Kept)-broke-unsure, plural(len(out.Kept), "earlier promise")))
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

func keys[T any](m map[string]T) []string {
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

// promises finds a commit's tagged tests: criterion to file, and the text of
// every file that holds any.
func (c Context) promises(sha string, projects []string) (where, files map[string]string) {
	where, files = map[string]string{}, map[string]string{}
	list, _ := c.Repo.Git("ls-tree", "-r", "-z", "--name-only", sha)
	for _, f := range strings.Split(list, "\x00") {
		if !testFile.MatchString(f) {
			continue
		}
		b, ok := c.Repo.Show(sha, f)
		if !ok || len(b) > 1<<20 {
			continue
		}
		for _, id := range criteria.IDs(string(b), projects) {
			files[f] = string(b)
			if where[id] == "" {
				where[id] = f
			}
		}
	}
	return
}

func tagged(files map[string]string, id string, projects []string) bool {
	for _, t := range files {
		for _, x := range criteria.IDs(t, projects) {
			if x == id {
				return true
			}
		}
	}
	return false
}

var testStart = regexp.MustCompile(`^\s*(test|it|describe|specify)\b|^\s*(async\s+)?def\s+test|^func\s+Test|^\s*@(Test|pytest)`)

// passage is the text of the test tagged with id: from its first line to the next test.
func passage(text, id string, projects []string) string {
	var out []string
	in := false
	for _, l := range strings.Split(text, "\n") {
		mine := false
		for _, x := range criteria.IDs(l, projects) {
			mine = mine || x == id
		}
		if in && !mine && testStart.MatchString(l) {
			break
		}
		if in = in || mine; in {
			if l = strings.TrimSpace(l); l != "" {
				out = append(out, l)
			}
		}
	}
	return strings.Join(out, "\n")
}

// guarded reports whether a promise's test still reads as it did.
func guarded(was string, files map[string]string, id string, projects []string) bool {
	want := passage(was, id, projects)
	for _, t := range files {
		if passage(t, id, projects) == want {
			return true
		}
	}
	return false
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
