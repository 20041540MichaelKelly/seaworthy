// SPDX-License-Identifier: MIT

// Package brief turns a blocked pull request into a task someone, or a coding
// agent, can start on: what failed, the code that matters, and how to check.
package brief

import (
	"fmt"
	"strings"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/gitx"
	"github.com/20041540MichaelKelly/seaworthy/internal/model"
	"github.com/20041540MichaelKelly/seaworthy/internal/tools"
)

// Write builds the brief. Context comes from ctx-holder, which picks code
// without calling a model; without it the brief still works, minus the code.
func Write(dir string, p *model.Plan, name string, budget int) (string, error) {
	pr, slot := p.PR(name), p.Slot(name)
	if pr == nil || slot == nil {
		return "", fmt.Errorf("%s is not in this plan", name)
	}
	if slot.Place == model.Merge {
		return "", fmt.Errorf("%s can merge now; there is nothing to fix", name)
	}
	var o, ask strings.Builder
	fmt.Fprintf(&o, "# Get `%s` ready to merge\n\n%s\n\n", name, pr.Title)
	fmt.Fprintf(&ask, "%s. ", pr.Title)
	if bad := append(pr.Problems(model.Block), pr.Problems(model.Open)...); len(bad) > 0 {
		o.WriteString("## What to fix\n\n")
		for i, f := range bad {
			fmt.Fprintf(&o, "%d. %s", i+1, f.Title)
			if f.File != "" {
				fmt.Fprintf(&o, " (`%s", f.File)
				if f.Line > 0 {
					fmt.Fprintf(&o, ":%d", f.Line)
				}
				o.WriteString("`)")
			}
			o.WriteString("\n")
			for _, s := range []string{f.Detail, f.Fix} {
				if s != "" {
					fmt.Fprintf(&o, "   %s\n", strings.ReplaceAll(s, "\n", "\n   "))
				}
			}
			fmt.Fprintf(&ask, "%s %s. ", f.Title, f.File)
		}
		o.WriteString("\n")
	} else {
		o.WriteString("## Why it is waiting\n\n")
		if slot.WaitFor != "" {
			fmt.Fprintf(&o, "It is fine on its own, but `%s` goes first: ", slot.WaitFor)
		}
		fmt.Fprintf(&o, "%s.\n\n", strings.TrimSuffix(slot.Reason, "."))
		fmt.Fprintf(&ask, "%s. ", slot.Reason)
	}
	for _, c := range p.Conflicts {
		if c.Hard && (c.A == name || c.B == name) {
			other := c.A
			if other == name {
				other = c.B
			}
			if slot.WaitFor != other {
				fmt.Fprintf(&o, "It also conflicts with `%s`: %s\n\n", other, c.Title)
			}
			if c.Detail != "" {
				fmt.Fprintf(&o, "```\n%s\n```\n\n", strings.ReplaceAll(c.Detail, "```", "'''"))
			}
			fmt.Fprintf(&ask, "%s %s. ", c.Title, c.Detail)
		}
	}
	code, err := context(dir, pr.Head, ask.String(), budget)
	if err != nil {
		fmt.Fprintf(&o, "_No code included: %v._\n\n", err)
	} else {
		fmt.Fprintf(&o, "## The code that matters\n\n%s\n\n", strings.TrimSpace(code))
	}
	o.WriteString("## Done when\n\n")
	if slot.Place == model.Hold {
		if slot.WaitFor != "" {
			fmt.Fprintf(&o, "- `%s` has merged and this branch is up to date with `%s`.\n", slot.WaitFor, p.Base)
		}
		o.WriteString("- `seaworthy plan` lists this branch as able to merge.\n")
	} else {
		fmt.Fprintf(&o, "- `seaworthy check --base %s --head %s` exits 0.\n", p.Base, name)
	}
	o.WriteString("- No test was skipped, deleted or loosened to get there.\n")
	target := name
	if pr.Number > 0 {
		target = fmt.Sprintf("#%d", pr.Number)
	}
	o.WriteString("- If the fix changes what someone sees or what a server answers, there is a case for it in `.exhibit/cases/`: wrong on the old code, right on the new. `/exhibit:prove-fix` in Claude Code writes one.\n")
	fmt.Fprintf(&o, "\nTo look for other problems first, run `/edgehound:review-pr %s` in Claude Code.\n", target)
	return o.String(), nil
}

func context(dir, head, task string, budget int) (string, error) {
	cmd, err := tools.Ready("ctx-holder")
	if err != nil {
		return "", err
	}
	repo, done, err := gitx.Scratch(dir)
	if err != nil {
		return "", err
	}
	defer done()
	if _, err := repo.Git("checkout", "-q", "--detach", head); err != nil {
		return "", err
	}
	if len(task) > 2000 {
		task = task[:2000]
	}
	args := append(cmd[1:], "context", task, "--budget", fmt.Sprint(budget), "--this-repo")
	// Its database lives in the scratch folder, so the user's own is untouched.
	res, err := gitx.Run(repo.Dir, 2*time.Minute, []string{"CTX_HOLDER_DB=" + repo.Dir + "-ctx.db"}, cmd[0], args...)
	if err != nil {
		return "", err
	}
	if res.Code != 0 || strings.TrimSpace(res.Out) == "" {
		return "", fmt.Errorf("ctx-holder stopped with code %d", res.Code)
	}
	return res.Out, nil
}
