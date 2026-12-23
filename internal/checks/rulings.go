// SPDX-License-Identifier: MIT

package checks

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/20041540MichaelKelly/seaworthy/internal/criteria"
	"github.com/20041540MichaelKelly/seaworthy/internal/gitx"
	"github.com/20041540MichaelKelly/seaworthy/internal/model"
	"github.com/20041540MichaelKelly/seaworthy/internal/ruling"
)

// ---- What a person decided when the task did not say ----

// Ruled reads the rulings at a commit as tickets, and lists the ones that were
// not there, or were not the same, at the base.
func Ruled(repo gitx.Repo, base, head string) (book criteria.Book, added []string) {
	sets, _ := ruling.Load(ruling.Commit{Repo: repo, SHA: head})
	book = criteria.Book{}
	for _, s := range sets {
		book[s.Key] = s.Ticket()
		if base == "" {
			continue
		}
		p := ruling.Dir + "/" + s.Key + ".json"
		was, _ := repo.Show(base, p)
		if now, _ := repo.Show(head, p); !bytes.Equal(was, now) {
			added = append(added, s.Key)
		}
	}
	return
}

// ruledTests writes the rulings' tests afresh from the rulings, so an edited
// test has no say. Where a ruling still points at an old name, the test that
// is there is left alone: a rename will have kept that one up to date.
func ruledTests(repo gitx.Repo, sha string) map[string][]byte {
	t := ruling.Commit{Repo: repo, SHA: sha}
	sets, _ := ruling.Load(t)
	stale := map[string]bool{}
	for _, s := range sets {
		for _, r := range s.Rulings {
			if p := s.At(r); !ruling.There(t, p) {
				stale[s.TestFile(p)] = true
			}
		}
	}
	out := map[string][]byte{}
	for f, text := range ruling.Tests(t, sets) {
		if !stale[f] {
			out[f] = []byte(text)
		}
	}
	return out
}

// ruled says who decided one of the base branch's rulings, and what.
func (e *evidence) ruled(id string) (by, how string) {
	if !ruling.Is(id) {
		return "", ""
	}
	sets, _ := ruling.Load(ruling.Commit{Repo: e.Repo, SHA: e.Base})
	for _, s := range sets {
		for _, r := range s.Rulings {
			if s.ID(r) == id {
				return r.By, fmt.Sprintf("%s ruled on %s: %s, %s.", r.By, r.On, r.Given, r.Shown)
			}
		}
	}
	return "", ""
}

// overruled finds rulings this change edits, drops, loses track of or replaces.
func (e *evidence) overruled() (out []model.Finding) {
	was, _ := ruling.Load(ruling.Commit{Repo: e.Repo, SHA: e.Base})
	head := ruling.Commit{Repo: e.Repo, SHA: e.Head}
	now, bad := ruling.Load(head)
	for _, err := range bad {
		out = append(out, model.Finding{Rule: "ruling-unreadable", Level: model.Block, Title: "A ruling cannot be read", Detail: err.Error(), Fix: "Put the file back as it was."})
	}
	type one struct {
		s *ruling.Set
		r ruling.Ruling
	}
	have, ended := map[string]one{}, ruling.Ended(now)
	for _, s := range now {
		for _, r := range s.Rulings {
			have[s.ID(r)] = one{s, r}
		}
	}
	core := func(r ruling.Ruling) string { // what was decided, not where the code lives
		b, _ := json.Marshal([]any{r.Says, r.Given, r.Args, r.Answer})
		return string(b)
	}
	for _, s := range was {
		file := ruling.Dir + "/" + s.Key + ".json"
		for _, r := range s.Rulings {
			id := s.ID(r)
			x, ok := have[id]
			switch by := ended[id]; {
			case ok && core(x.r) != core(r) || !ok && len(bad) == 0:
				out = append(out, model.Finding{Rule: "ruling-changed", Level: model.Block, File: file, Title: "Rewrites a ruling already made, " + id + ": " + r.Says,
					Detail: fmt.Sprintf("%s ruled on %s: %s, %s.", r.By, r.On, r.Given, r.Shown), Fix: "Put it back. To decide it again, a person makes a new ruling that replaces it, so both stay on record."})
			case by != "" && ruling.Ended(was)[id] == "":
				n := have[by]
				out = append(out, model.Finding{Rule: "ruling-replaced", Level: model.Warn, File: ruling.Dir + "/" + n.s.Key + ".json", Title: "Overturns " + id + ", " + r.Says,
					Detail: fmt.Sprintf("%s now rules: %s. %s: %s.", n.r.By, n.r.Says, n.r.Given, n.r.Shown), Fix: "Check with " + r.By + ", who ruled the other way on " + r.On + "."})
			}
		}
	}
	told := map[string]bool{}
	for _, s := range now {
		for _, r := range s.Rulings {
			p := s.At(r)
			if k := s.Key + p.File + p.Function; ended[s.ID(r)] == "" && !told[k] && !ruling.There(head, p) {
				told[k] = true
				out = append(out, model.Finding{Rule: "ruling-astray", Level: model.Warn, File: ruling.Dir + "/" + s.Key + ".json", Title: fmt.Sprintf("%s is about `%s`, which is not in %s", s.Key, p.Function, p.File),
					Detail: "Its test still runs, but the ruling no longer says where the code is.", Fix: "Give the new name or place in the ruling's file, then run `seaworthy rulings`."})
			}
		}
	}
	return
}
