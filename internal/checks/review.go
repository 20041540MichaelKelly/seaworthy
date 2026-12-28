// SPDX-License-Identifier: MIT

package checks

import (
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/gitx"
	"github.com/20041540MichaelKelly/seaworthy/internal/model"
	"github.com/20041540MichaelKelly/seaworthy/internal/policy"
	"github.com/20041540MichaelKelly/seaworthy/internal/review"
)

// ---- Review: what would a careful reviewer spot? ----

// reviewed reads the change against the code around it. Nothing is run, so it
// is as quick on a change nobody trusts as on any other.
func reviewed(e *evidence) model.Check {
	rep, err := review.Look(e.Repo, e.Base, e.Head, e.Today)
	if err != nil {
		return failed("%v", err)
	}
	r := model.Check{Findings: rep.Findings, Blind: rep.Blind}
	switch n := len(rep.Findings) - notes(rep.Findings); {
	case rep.Files == 0 && n == 0:
		r.Status, r.Summary = model.Skipped, "no code of the product in it"
	case n == 0:
		r.Summary = "nothing out of place in " + plural(rep.Files, "file")
	default:
		r.Summary = plural(n, "thing") + " to look at in " + plural(rep.Files, "file")
	}
	return r
}

func notes(fs []model.Finding) (n int) {
	for _, f := range fs {
		if f.Level == model.Info {
			n++
		}
	}
	return
}

// Doors adds to a scan every way into the app that does not ask who is
// calling while most of the others do. A pull request is only asked about the
// ones it opens, so this is what notices the ones that were there already.
func Doors(r gitx.Repo, out *model.Scan, p *policy.Policy, now time.Time) error {
	if p.Mode("review") == "off" {
		return nil
	}
	fs, err := review.Doors(r, out.Commit)
	if err != nil {
		return err
	}
	for i := range fs {
		fs[i].Check = "review"
	}
	p.Waive(fs, now)
	out.Doors = fs
	return nil
}
