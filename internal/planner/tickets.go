// SPDX-License-Identifier: MIT

package planner

import (
	"sort"
	"strings"

	"github.com/20041540MichaelKelly/seaworthy/internal/criteria"
	"github.com/20041540MichaelKelly/seaworthy/internal/model"
)

// claimed adds a note wherever two pull requests say they deliver the same
// criterion. Often it is one person's work done twice.
func claimed(plan *model.Plan) {
	pair := map[string]bool{}
	for _, c := range plan.Conflicts {
		pair[c.A+"\x00"+c.B], pair[c.B+"\x00"+c.A] = true, true
	}
	by := map[string]string{}
	for i := range plan.PRs {
		p := &plan.PRs[i]
		g := p.Check("tickets")
		if g == nil {
			continue
		}
		for _, c := range g.Claims {
			first, ok := by[c.ID]
			if !ok {
				by[c.ID] = p.Name
			} else if !pair[first+"\x00"+p.Name] {
				pair[first+"\x00"+p.Name] = true
				plan.Conflicts = append(plan.Conflicts, model.Conflict{A: first, B: p.Name, Kind: "same-criterion", Title: "both say they deliver " + c.ID + " (" + c.Text + ")"})
			}
		}
	}
}

// tickets says, for every ticket named by an open pull request, what the plan
// would finish and what would still be open.
func (s *Session) tickets(plan *model.Plan) {
	open, kept, broken, unsure := map[string]string{}, map[string]bool{}, map[string]string{}, map[string]string{}
	state := map[string]model.Claim{}
	named := map[string]bool{}
	better := func(p string, c model.Claim) bool { // prefer the pull request that gets furthest
		old, ok := open[c.ID]
		return !ok || score(plan, p, c) > score(plan, old, state[c.ID])
	}
	for i := range plan.PRs {
		p := &plan.PRs[i]
		g := p.Check("tickets")
		if g == nil {
			continue
		}
		for _, c := range g.Claims {
			key, _, _ := strings.Cut(c.ID, ".")
			named[key] = true
			if better(p.Name, c) {
				open[c.ID], state[c.ID] = p.Name, c
			}
		}
		for _, c := range g.Kept {
			kept[c.ID] = true
			if c.State == model.Broken {
				key, _, _ := strings.Cut(c.ID, ".")
				named[key], broken[c.ID] = true, p.Name
			}
			if c.State == model.Unsure {
				key, _, _ := strings.Cut(c.ID, ".")
				named[key], unsure[c.ID] = true, p.Name
			}
		}
	}
	book := criteria.Book{}
	for _, b := range []criteria.Book{s.ruled, s.Tickets} {
		for k, t := range b {
			book[k] = t
		}
	}
	var order []string
	for k := range named {
		if book[k] != nil {
			order = append(order, k)
		}
	}
	sort.Slice(order, func(i, j int) bool {
		return len(order[i]) < len(order[j]) || len(order[i]) == len(order[j]) && order[i] < order[j]
	})
	for _, k := range order {
		t := book[k]
		out := model.Ticket{Key: k, Title: t.Title, URL: t.URL}
		for _, c := range t.Criteria {
			l := model.Line{ID: c.ID, Text: c.Text, PR: open[c.ID]}
			switch {
			case broken[c.ID] != "":
				l.PR, l.Done, l.State = broken[c.ID], true, "kept today; this pull request would break it"
			case unsure[c.ID] != "":
				l.PR, l.Done, l.State = unsure[c.ID], true, "kept today; nothing shows this pull request keeps it"
			case l.PR != "":
				l.Done, l.State = progress(plan, l.PR, state[c.ID])
			case kept[c.ID]:
				l.Done, l.State = true, "already on "+plan.Base
			default:
				l.State = "no open pull request delivers it"
			}
			out.Lines = append(out.Lines, l)
		}
		plan.Tickets = append(plan.Tickets, out)
	}
}

func score(plan *model.Plan, pr string, c model.Claim) int {
	n := map[string]int{model.Shown: 2, model.ByHand: 2, model.Tried: 2, model.Doubt: 1}[c.State]
	if s := plan.Slot(pr); s != nil && s.Place == model.Merge {
		n += 3
	}
	return n
}

func progress(plan *model.Plan, pr string, c model.Claim) (bool, string) {
	switch c.State {
	case model.Absent:
		return false, "nothing shows it yet"
	case model.Broken:
		return false, "its test fails"
	case model.Doubt:
		return false, "there is a test, but it does not settle it"
	}
	how := "shown by a test"
	if c.State == model.ByHand {
		how = "tried by hand"
	}
	if c.State == model.Tried {
		how = "shown by running old and new"
	}
	s := plan.Slot(pr)
	switch {
	case s == nil:
		return false, how
	case s.Place == model.Merge:
		return true, how + ", and can merge now"
	case s.WaitFor != "":
		return false, how + ", and waits for " + s.WaitFor
	}
	return false, how + ", but its pull request cannot merge yet"
}
