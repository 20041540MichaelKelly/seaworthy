// SPDX-License-Identifier: MIT

// Package render turns a plan into text, Markdown and a self-contained page.
package render

import (
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/20041540MichaelKelly/seaworthy/internal/model"
)

type paint struct{ on bool }

func (p paint) c(code, s string) string {
	if !p.on {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

var mark = map[model.Status]string{model.Pass: "pass", model.Warned: "look", model.Blocked: "STOP", model.Unknown: "????", model.Skipped: "-", model.Waiting: "wait"}
var hue = map[model.Status]string{model.Pass: "32", model.Warned: "33", model.Blocked: "1;31", model.Unknown: "35", model.Skipped: "2", model.Waiting: "33"}

// Headline is the plan in one sentence.
func Headline(p *model.Plan) string {
	n, t := len(p.In(model.Merge)), len(p.PRs)
	switch {
	case t == 0:
		return "No open pull requests."
	case n == 0:
		return fmt.Sprintf("None of the %d open pull requests can merge yet.", t)
	case n == t && n == 1:
		return "The only open pull request can merge now."
	case n == 1:
		return fmt.Sprintf("1 of %d pull requests can merge now.", t)
	}
	return fmt.Sprintf("%d of %d pull requests can merge now, in this order.", n, t)
}

// Proof says how far the plan was tested.
func Proof(p *model.Plan) string {
	n := len(p.In(model.Merge))
	if n == 0 {
		return ""
	}
	if !p.Verified {
		return "The merges were tried, but no tests were run on the result."
	}
	t := fmt.Sprintf("Tested: merged one after another onto %s, running %s after each. Every step passed.", p.Base, strings.Join(p.Verify, " and "))
	if p.Pairs > 1 {
		t += fmt.Sprintf(" Before that, %d pairs were compared.", p.Pairs)
	}
	return t
}

func label(p *model.PR) string {
	if p.Number > 0 {
		return fmt.Sprintf("#%d %s", p.Number, p.Name)
	}
	return p.Name
}

func pad(s string, n int) string {
	if l := len([]rune(s)); l < n {
		return s + strings.Repeat(" ", n-l)
	}
	return s
}

// Text writes the plan for a terminal.
func Text(w io.Writer, p *model.Plan, colour bool) {
	k := paint{colour}
	wide := 0
	for i := range p.PRs {
		wide = max(wide, len([]rune(label(&p.PRs[i]))))
	}
	names := Columns(p)
	fmt.Fprintf(w, "\n  %s", pad("", wide))
	for _, n := range names {
		fmt.Fprintf(w, "  %s", k.c("2", pad(n, 9)))
	}
	fmt.Fprintln(w)
	for i := range p.PRs {
		pr := &p.PRs[i]
		fmt.Fprintf(w, "  %s", pad(label(pr), wide))
		for _, n := range names {
			st := Cell(p, pr, n).Status
			fmt.Fprintf(w, "  %s", k.c(hue[st], pad(mark[st], 9)))
		}
		fmt.Fprintln(w)
	}
	fmt.Fprintf(w, "\n%s\n", k.c("1", Headline(p)))
	for _, s := range p.In(model.Merge) {
		pr := p.PR(s.Name)
		fmt.Fprintf(w, "  %s %s  %s\n", k.c("1;32", fmt.Sprintf("%2d", s.Order)), pad(label(pr), wide), pr.Title)
		if _, not, ok := strings.Cut(s.Proof, "; not checked"); ok {
			fmt.Fprintf(w, "     %s\n", k.c("33", "not checked"+not))
		}
	}
	if t := Proof(p); t != "" {
		fmt.Fprintln(w, "  "+k.c("2", t))
	}
	if h := p.In(model.Hold); len(h) > 0 {
		fmt.Fprintf(w, "\n%s\n", k.c("1", "Must wait"))
		for _, s := range h {
			fmt.Fprintf(w, "  %s  %s\n", k.c("33", pad(label(p.PR(s.Name)), wide)), waits(p, s))
		}
	}
	if f := p.In(model.Fix); len(f) > 0 {
		fmt.Fprintf(w, "\n%s\n", k.c("1", "Needs a fix"))
		for _, s := range f {
			fmt.Fprintf(w, "  %s  %s\n", k.c("31", pad(label(p.PR(s.Name)), wide)), s.Reason)
		}
	}
	if len(p.Tickets) > 0 {
		fmt.Fprintf(w, "\n%s\n", k.c("1", "What the tickets would get"))
		for _, t := range p.Tickets {
			fmt.Fprintf(w, "  %s  %s\n", t.Key, t.Title)
			for _, l := range t.Lines {
				m := k.c("31", "[ ]")
				if l.Done {
					m = k.c("32", "[x]")
				}
				by := ""
				if l.PR != "" {
					by = " (" + l.PR + ")"
				}
				fmt.Fprintf(w, "    %s %s  %s\n         %s\n", m, l.ID, l.Text, k.c("2", l.State+by))
			}
		}
	}
	var soft []model.Conflict
	for _, c := range p.Conflicts {
		if !c.Hard {
			soft = append(soft, c)
		}
	}
	if len(soft) > 0 {
		fmt.Fprintf(w, "\n%s\n", k.c("1", "For a person to confirm"))
		for _, c := range soft {
			fmt.Fprintf(w, "  %s with %s: %s\n", c.A, c.B, c.Title)
		}
	}
	for _, n := range p.Notes {
		fmt.Fprintf(w, "\n%s %s\n", k.c("35", "Note:"), n)
	}
	fmt.Fprintln(w)
}

// Next is the most useful thing to do with a plan, or nothing if there is none.
func Next(p *model.Plan) string {
	m, f := p.In(model.Merge), p.In(model.Fix)
	fix := ""
	if len(f) > 0 { // the one with least to put right
		best, few := f[0].Name, 1<<30
		for _, s := range f {
			if pr := p.PR(s.Name); pr != nil {
				if n := len(pr.Problems(model.Block)) + len(pr.Problems(model.Open)); n > 0 && n < few {
					best, few = s.Name, n
				}
			}
		}
		fix = "`seaworthy brief " + best + "` writes the task for the one closest to ready"
	}
	switch {
	case len(m) > 0 && fix != "":
		return "merge " + label(p.PR(m[0].Name)) + ". Then " + fix + "."
	case len(m) > 0:
		return "merge " + label(p.PR(m[0].Name)) + "."
	case fix != "":
		return fix + "."
	}
	return ""
}

// Columns lists the checks that ran on any pull request, in order.
func Columns(p *model.Plan) []string {
	var out []string
	for _, q := range model.Questions {
		on := q.Name == "together" && len(p.PRs) > 1
		for i := range p.PRs {
			on = on || p.PRs[i].Check(q.Name) != nil
		}
		if on {
			out = append(out, q.Name)
		}
	}
	return out
}

// Cell is one check on one pull request. "Together" is settled by the plan
// itself, once every pull request has been judged alone.
func Cell(p *model.Plan, pr *model.PR, name string) model.Check {
	if name == "together" {
		c := model.Check{Name: name, Status: model.Skipped, Summary: "not compared until it is sound on its own"}
		if s := p.Slot(pr.Name); s != nil && pr.Ready() {
			switch {
			case s.Place == model.Merge:
				c.Status, c.Summary = model.Pass, s.Proof
			case s.Place == model.Hold:
				c.Status, c.Summary = model.Waiting, waits(p, *s)
			default:
				c.Status, c.Summary = model.Blocked, s.Reason
			}
		}
		return c
	}
	if c := pr.Check(name); c != nil {
		return *c
	}
	return model.Check{Name: name, Status: model.Skipped, Summary: "off"}
}

func waits(p *model.Plan, s model.Slot) string {
	if s.WaitFor == "" {
		return s.Reason
	}
	n := s.WaitFor
	if o := p.PR(n); o != nil {
		n = label(o)
	}
	return "waits for " + n + ": " + s.Reason
}

// OneText writes a single pull request's result for a terminal.
func OneText(w io.Writer, p *model.PR, colour bool) {
	k := paint{colour}
	fmt.Fprintln(w)
	for _, g := range p.Checks {
		fmt.Fprintf(w, "  %s  %s %s\n", k.c(hue[g.Status], pad(mark[g.Status], 4)), pad(g.Name, 11), g.Summary)
	}
	for _, lv := range []model.Level{model.Block, model.Open, model.Warn} {
		fs := p.Problems(lv)
		if len(fs) == 0 {
			continue
		}
		fmt.Fprintf(w, "\n%s\n", k.c("1", map[model.Level]string{model.Block: "Must be fixed", model.Open: "Not proven", model.Warn: "For a person to look at"}[lv]))
		for _, f := range fs {
			fmt.Fprintf(w, "  %s %s\n", k.c("2", f.Check), f.Title)
			if f.File != "" {
				fmt.Fprintf(w, "      at   %s\n", at(f))
			}
			if f.Detail != "" {
				fmt.Fprintf(w, "      why  %s\n", strings.ReplaceAll(f.Detail, "\n", " "))
			}
			if f.Fix != "" {
				fmt.Fprintf(w, "      fix  %s\n", strings.ReplaceAll(f.Fix, "\n", " "))
			}
		}
	}
	blind(w, k, blinds(p))
	if c := p.Check("trial"); c != nil {
		for _, d := range c.Evidence {
			fmt.Fprintf(w, "\nEvidence: %s\n", filepath.Join(d, "report.html"))
		}
	}
	fmt.Fprintf(w, "\n%s\n", k.c("1", Verdict(p)))
	if p.Quick {
		fmt.Fprintln(w, k.c("2", "This was the quick look, which runs nothing. Leave out --quick to have its tests run and judged too."))
	}
	if p.Again {
		fmt.Fprintln(w, k.c("2", "Unchanged since an earlier run today, so only security was asked again. --fresh runs everything."))
	}
}

func blind(w io.Writer, k paint, bs []string) {
	if len(bs) == 0 {
		return
	}
	fmt.Fprintf(w, "\n%s\n", k.c("1", "Not checked"))
	for _, b := range bs {
		fmt.Fprintf(w, "  %s\n", b)
	}
}

// Effects writes one change's side effects on their own.
func Effects(w io.Writer, title string, c *model.Check, colour bool) {
	k := paint{colour}
	fmt.Fprintf(w, "\n%s\n  %s  %s\n", k.c("1", title), k.c(hue[c.Status], pad(mark[c.Status], 4)), c.Summary)
	for _, f := range c.Findings {
		fmt.Fprintf(w, "\n  %s\n      at   %s\n      why  %s\n", f.Title, at(f), f.Detail)
	}
	blind(w, k, c.Blind)
	fmt.Fprintln(w)
}

// Verdict is one pull request's result in one sentence.
func Verdict(p *model.PR) string {
	if n := len(p.Problems(model.Warn)); p.Quick && p.Verdict == model.Pass {
		return "Nothing wrong at first sight."
	} else if p.Quick && p.Verdict == model.Warned {
		if n == 1 {
			return "1 thing to look at, at first sight."
		}
		return fmt.Sprintf("%d things to look at, at first sight.", n)
	}
	switch p.Verdict {
	case model.Pass:
		return "Ready on its own."
	case model.Warned:
		return "Ready on its own, with something for a person to look at."
	case model.Blocked:
		n := len(p.Problems(model.Block))
		if n == 1 {
			return "Blocked: 1 thing must be fixed."
		}
		return fmt.Sprintf("Blocked: %d things must be fixed.", n)
	}
	if n := len(p.Problems(model.Open)); n > 0 {
		return "Not proven: something could not be settled either way."
	}
	for _, f := range p.Problems(model.Warn) {
		if f.Rule == "failed-before" {
			return "Not proven: tests that were already failing stand in the way."
		}
	}
	return "Not proven: a check could not finish."
}

func at(f model.Finding) string {
	if f.Line > 0 {
		return fmt.Sprintf("%s:%d", f.File, f.Line)
	}
	return f.File
}

// Annotate has GitHub show each finding on the line it is about, next to the
// change itself. It shows ten of each kind and drops the rest. What a quick
// look has shown there already can be left out.
func Annotate(w io.Writer, p *model.PR, looked bool) {
	early := map[string]bool{"rules": true, "security": true, "review": true}
	val := strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A")
	key := strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A", ":", "%3A", ",", "%2C")
	for _, lv := range []model.Level{model.Block, model.Open, model.Warn} {
		kind := map[model.Level]string{model.Block: "error", model.Open: "warning", model.Warn: "warning"}[lv]
		n := 0
		for _, f := range p.Problems(lv) {
			if f.File == "" || n == 10 || looked && early[f.Check] {
				continue
			}
			n++
			fmt.Fprintf(w, "::%s file=%s,line=%d,title=%s::%s\n", kind, key.Replace(f.File), max(1, f.Line), key.Replace("Seaworthy: "+f.Title), val.Replace(strings.TrimSpace(f.Detail+"\n"+f.Fix)))
		}
	}
}
