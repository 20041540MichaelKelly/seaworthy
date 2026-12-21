// Package render turns a plan into text, Markdown and a self-contained page.
package render

import (
	"fmt"
	"io"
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

var mark = map[model.Status]string{model.Pass: "pass", model.Warned: "look", model.Blocked: "STOP", model.Unknown: "????", model.Skipped: "-"}
var hue = map[model.Status]string{model.Pass: "32", model.Warned: "33", model.Blocked: "1;31", model.Unknown: "35", model.Skipped: "2"}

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
		t += fmt.Sprintf(" Before that, Clash compared %d pairs.", p.Pairs)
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
	var names []string
	seen := map[string]bool{}
	for _, pr := range p.PRs {
		for _, g := range pr.Gates {
			if !seen[g.Name] && g.Name != "policy" {
				seen[g.Name] = true
				names = append(names, g.Name)
			}
		}
	}
	fmt.Fprintf(w, "\n  %s", pad("", wide))
	for _, n := range names {
		fmt.Fprintf(w, "  %s", k.c("2", pad(n, 10)))
	}
	fmt.Fprintln(w)
	for i := range p.PRs {
		pr := &p.PRs[i]
		fmt.Fprintf(w, "  %s", pad(label(pr), wide))
		for _, n := range names {
			st := model.Skipped
			for _, g := range pr.Gates {
				if g.Name == n {
					st = g.Status
				}
			}
			fmt.Fprintf(w, "  %s", k.c(hue[st], pad(mark[st], 10)))
		}
		fmt.Fprintln(w)
	}
	fmt.Fprintf(w, "\n%s\n", k.c("1", Headline(p)))
	for _, s := range p.In(model.Merge) {
		pr := p.PR(s.Name)
		fmt.Fprintf(w, "  %s %s  %s\n", k.c("1;32", fmt.Sprintf("%2d", s.Order)), pad(label(pr), wide), pr.Title)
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
	for _, g := range p.Gates {
		fmt.Fprintf(w, "  %s  %s %s\n", k.c(hue[g.Status], pad(mark[g.Status], 4)), pad(g.Name, 11), g.Summary)
	}
	for _, lv := range []model.Level{model.Block, model.Warn} {
		fs := p.Problems(lv)
		if len(fs) == 0 {
			continue
		}
		fmt.Fprintf(w, "\n%s\n", k.c("1", map[model.Level]string{model.Block: "Must be fixed", model.Warn: "For a person to look at"}[lv]))
		for _, f := range fs {
			fmt.Fprintf(w, "  %s %s\n", k.c("2", f.Gate), f.Title)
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
	fmt.Fprintf(w, "\n%s\n", k.c("1", Verdict(p)))
}

// Verdict is one pull request's result in one sentence.
func Verdict(p *model.PR) string {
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
	return "Not proven: a check could not finish."
}

func at(f model.Finding) string {
	if f.Line > 0 {
		return fmt.Sprintf("%s:%d", f.File, f.Line)
	}
	return f.File
}
