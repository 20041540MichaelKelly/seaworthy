// SPDX-License-Identifier: MIT

package render

import (
	"fmt"
	"slices"
	"strings"

	"github.com/20041540MichaelKelly/seaworthy/internal/model"
)

var icon = map[model.Status]string{model.Pass: "✅", model.Warned: "⚠️", model.Blocked: "❌", model.Unknown: "❔", model.Skipped: "➖"}

var defuse = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "|", "\\|", "@", "@\u200b", "\r", "", "\n", " ", "[", "\\[", "]", "\\]")

// md makes text from a pull request safe to post: no mentions, HTML, links or
// broken tables.
func md(s string) string { return defuse.Replace(s) }

func code(s string) string {
	return "`" + strings.NewReplacer("`", "'", "\n", " ", "|", "\\|").Replace(s) + "`"
}

func upper(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// blinds is everything the checks could not see.
func blinds(pr *model.PR) (out []string) {
	for _, c := range pr.Checks {
		out = append(out, c.Blind...)
	}
	return
}

// ask is a check by the question it answers.
func ask(name string) string {
	for _, q := range model.Questions {
		if q.Name == name {
			return q.Ask
		}
	}
	return "Does it leave the rules alone?"
}

func ref(p *model.Plan, name string) string {
	if pr := p.PR(name); pr != nil && pr.Number > 0 {
		return fmt.Sprintf("#%d", pr.Number)
	}
	return code(name)
}

// Comment is what one pull request is told: its place in the plan and what to do.
func Comment(p *model.Plan, name string) string {
	pr, s := p.PR(name), p.Slot(name)
	if pr == nil || s == nil {
		return ""
	}
	var o strings.Builder
	switch s.Place {
	case model.Merge:
		if n := len(p.In(model.Merge)); n > 1 {
			fmt.Fprintf(&o, "## ✅ Can merge now, number %d of %d\n\n", s.Order, n)
		} else {
			o.WriteString("## ✅ Can merge now\n\n")
		}
		if s.Order > 1 {
			var before []string
			for _, x := range p.In(model.Merge) {
				if x.Order < s.Order {
					before = append(before, ref(p, x.Name))
				}
			}
			fmt.Fprintf(&o, "After %s. ", strings.Join(before, ", "))
		}
		fmt.Fprintf(&o, "Proof: %s.\n\n", md(s.Proof))
	case model.Hold:
		if s.WaitFor != "" {
			fmt.Fprintf(&o, "## ⏳ Wait for %s\n\n", ref(p, s.WaitFor))
			fmt.Fprintf(&o, "This pull request is fine on its own. With %s it is not: %s\n\n", ref(p, s.WaitFor), md(s.Reason))
			fmt.Fprintf(&o, "Once %s has merged, update this branch and it will be judged again.\n\n", ref(p, s.WaitFor))
		} else {
			fmt.Fprintf(&o, "## ⏳ Cannot merge yet\n\n%s.\n\n", md(strings.TrimSuffix(s.Reason, ".")))
		}
	default:
		if pr.Verdict == model.Unknown {
			o.WriteString("## ❔ Not proven\n\nSomething could not be settled either way, and that does not count as a pass.\n\n")
		} else {
			fmt.Fprintf(&o, "## ❌ Needs a fix\n\n")
			o.WriteString(plainly(pr))
			if pr.Ready() {
				fmt.Fprintf(&o, "%s\n\n", md(s.Reason))
			}
		}
	}
	checksMD(&o, pr)
	var with []string
	for _, c := range p.Conflicts {
		if c.A != name && c.B != name {
			continue
		}
		other := c.A
		if other == name {
			other = c.B
		}
		tag := "to confirm"
		if c.Hard {
			tag = "conflict"
		}
		with = append(with, fmt.Sprintf("- %s (%s): %s", ref(p, other), tag, md(c.Title)))
	}
	if len(with) > 0 {
		fmt.Fprintf(&o, "### With other open pull requests\n\n%s\n\n", strings.Join(with, "\n"))
	}
	fmt.Fprintf(&o, "<sub>%.7s judged against %s at %.7s. A pass means the evidence held, not that no bug exists.</sub>\n", pr.Head, md(p.Base), p.BaseSHA)
	return o.String()
}

func checksMD(o *strings.Builder, pr *model.PR) {
	o.WriteString("| | | |\n|---|---|---|\n")
	for _, g := range pr.Checks {
		if g.Name == "rules" && g.Status == model.Pass {
			fmt.Fprintf(o, "| | What kind of change is it? | %s |\n", md(upper(strings.TrimSuffix(g.Summary, ", judged by the base branch's rules"))))
			continue
		}
		fmt.Fprintf(o, "| %s | %s | %s |\n", icon[g.Status], ask(g.Name), md(g.Summary))
	}
	o.WriteString("\n")
	if bs := blinds(pr); len(bs) > 0 {
		fmt.Fprintf(o, "<details><summary>Not checked (%d)</summary>\n\n", len(bs))
		for _, b := range bs {
			fmt.Fprintf(o, "- %s\n", md(b))
		}
		o.WriteString("\n</details>\n\n")
	}
	if g := pr.Check("tickets"); g != nil && len(g.Claims)+len(g.Kept) > 0 {
		o.WriteString("### What the ticket asked for\n\n")
		for _, c := range g.Claims {
			box := " "
			if c.State == model.Shown || c.State == model.ByHand || c.State == model.Tried {
				box = "x"
			}
			fmt.Fprintf(o, "- [%s] **%s** %s (%s)\n", box, md(c.ID), md(c.Text), map[string]string{model.Shown: "shown by a test", model.ByHand: "tried by hand", model.Tried: "shown by running old and new side by side", model.Doubt: "not settled", model.Absent: "nothing shows it", model.Broken: "its test fails"}[c.State])
		}
		for _, c := range g.Kept {
			switch c.State {
			case model.Broken:
				fmt.Fprintf(o, "- **Breaks an earlier promise, %s:** %s\n", md(c.ID), md(c.Text))
			case model.Unsure:
				fmt.Fprintf(o, "- **Cannot tell if an earlier promise holds, %s:** %s\n", md(c.ID), md(c.Text))
			}
		}
		o.WriteString("\n")
	}
	for _, lv := range []model.Level{model.Block, model.Open, model.Warn} {
		fs := pr.Problems(lv)
		if len(fs) == 0 {
			continue
		}
		if lv == model.Block {
			o.WriteString("### Must be fixed\n\n")
		} else if lv == model.Open {
			o.WriteString("### Not proven\n\n")
		} else {
			fmt.Fprintf(o, "<details><summary>For a person to look at (%d)</summary>\n\n", len(fs))
		}
		for i, f := range fs {
			if i == 15 {
				fmt.Fprintf(o, "And %d more in the full report.\n", len(fs)-i)
				break
			}
			fmt.Fprintf(o, "%d. **%s**", i+1, md(f.Title))
			if f.File != "" {
				fmt.Fprintf(o, " in %s", code(at(f)))
			}
			fmt.Fprintf(o, " (%s)\n", f.Check)
			if f.Detail != "" {
				fmt.Fprintf(o, "   %s\n", md(f.Detail))
			}
			if f.Fix != "" {
				fmt.Fprintf(o, "   Fix: %s\n", md(f.Fix))
			}
		}
		if lv == model.Warn {
			o.WriteString("\n</details>\n")
		}
		o.WriteString("\n")
	}
}

// plainly says what would have happened, for whoever reads along and does not
// read code. Only for what has to be fixed: three of them at most.
func plainly(pr *model.PR) string {
	var out []string
	for _, f := range pr.Problems(model.Block) {
		if s := md(Plain(f)); !slices.Contains(out, s) && len(out) < 3 {
			out = append(out, s)
		}
	}
	switch len(out) {
	case 0:
		return ""
	case 1:
		return "**In plain words:** " + out[0] + "\n\n"
	}
	return "**In plain words**\n\n- " + strings.Join(out, "\n- ") + "\n\n"
}

// One is a single check as Markdown, for the job summary.
func One(pr *model.PR) string {
	var o strings.Builder
	fmt.Fprintf(&o, "## %s %s\n\n", icon[pr.Verdict], Verdict(pr))
	o.WriteString(plainly(pr))
	checksMD(&o, pr)
	return o.String()
}

// Markdown is the whole plan, for a job summary.
func Markdown(p *model.Plan) string {
	var o strings.Builder
	fmt.Fprintf(&o, "## %s\n\n", Headline(p))
	if t := Proof(p); t != "" {
		fmt.Fprintf(&o, "%s\n\n", md(t))
	}
	if len(p.PRs) > 0 {
		o.WriteString("| | Pull request | |\n|---|---|---|\n")
	}
	for _, s := range p.In(model.Merge) {
		fmt.Fprintf(&o, "| %d | %s %s | %s |\n", s.Order, ref(p, s.Name), md(p.PR(s.Name).Title), md(s.Proof))
	}
	for _, s := range p.In(model.Hold) {
		why := md(s.Reason)
		if s.WaitFor != "" {
			why = "waits for " + ref(p, s.WaitFor) + ": " + why
		}
		fmt.Fprintf(&o, "| ⏳ | %s %s | %s |\n", ref(p, s.Name), md(p.PR(s.Name).Title), why)
	}
	for _, s := range p.In(model.Fix) {
		fmt.Fprintf(&o, "| ❌ | %s %s | %s |\n", ref(p, s.Name), md(p.PR(s.Name).Title), md(s.Reason))
	}
	for _, t := range p.Tickets {
		fmt.Fprintf(&o, "\n**%s %s**\n\n", md(t.Key), md(t.Title))
		for _, l := range t.Lines {
			box, by := " ", ""
			if l.Done {
				box = "x"
			}
			if l.PR != "" {
				by = ", " + ref(p, l.PR)
			}
			fmt.Fprintf(&o, "- [%s] %s: %s (%s%s)\n", box, md(l.ID), md(l.Text), md(l.State), by)
		}
	}
	for _, n := range p.Notes {
		fmt.Fprintf(&o, "\n> %s\n", md(n))
	}
	return o.String()
}
