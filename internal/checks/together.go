// SPDX-License-Identifier: MIT

package checks

import (
	"fmt"
	"strings"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/criteria"
	"github.com/20041540MichaelKelly/seaworthy/internal/gitx"
	"github.com/20041540MichaelKelly/seaworthy/internal/model"
)

type pair struct {
	Left, Right, Status string
	WithBase            bool
	Unchecked           []string
	Findings            []struct {
		Layer, Severity, Kind, Title, Where, Detail string
		Witnesses                                   []struct{ Input, Base, Left, Right, Merge, Want string }
	}
}

// ---- Together: does it fit with the rest? ----

// Together compares every pair of branches and returns what each pair does to
// the other, how many pairs were compared, and problems with the base branch.
func Together(repo gitx.Repo, base string, names []string, nodeModules string, projects []string) ([]model.Conflict, int, error) {
	if len(names) < 2 {
		return nil, 0, nil
	}
	args := []string{"-repo", ".", "-base", base, "-format", "json"}
	if nodeModules != "" {
		args = append(args, "-node-modules", nodeModules)
	}
	args = append(args, names...)
	var r struct{ Pairs []pair }
	res, err := run("clash", repo.Dir, 2*time.Hour, nil, &r, args...)
	if err != nil {
		return nil, 0, err
	}
	if res.Code > 1 {
		return nil, 0, fmt.Errorf("clash stopped with code %d: %s", res.Code, tail(res.Err))
	}
	var out []model.Conflict
	seen := map[string]bool{}
	for _, p := range r.Pairs {
		if !p.WithBase {
			seen[p.Left+"\x00"+p.Right] = true
		}
		if c := translate(p, projects); c != nil {
			out = append(out, *c)
		}
	}
	// A pair missing from the report was not compared. Say so rather than assume.
	for i, a := range names {
		for _, b := range names[i+1:] {
			if !seen[a+"\x00"+b] && !seen[b+"\x00"+a] {
				return nil, 0, fmt.Errorf("clash did not report on %s with %s", a, b)
			}
		}
	}
	return out, len(seen), nil
}

func translate(p pair, projects []string) *model.Conflict {
	c := &model.Conflict{A: p.Left, B: p.Right, Kind: p.Status}
	switch p.Status {
	case "clean", "independent":
		return nil
	case "git-conflict", "build-conflict", "migration-conflict", "test-conflict", "behavior-conflict":
		c.Hard = true
	case "needs-review":
	case "unchecked":
		c.Title = "not fully compared: " + strings.Join(p.Unchecked, "; ")
		return c
	default: // a status this version does not know is treated as a conflict
		c.Hard = true
	}
	if len(p.Findings) == 0 {
		c.Title = strings.ReplaceAll(p.Status, "-", " ")
		return c
	}
	// Prefer a finding with a worked example: it explains, where a failing test
	// only shows. It must be as serious as the worst one.
	f := p.Findings[0]
	for _, x := range p.Findings {
		if x.Severity == p.Findings[0].Severity && x.Layer != "git" && len(x.Witnesses) > 0 {
			f = x
			break
		}
	}
	c.Title, c.Detail = strings.TrimSpace(f.Title), strings.TrimSpace(f.Detail)
	if f.Layer == "tests" && f.Where != "" {
		c.Title = "with both in, this test fails: " + strings.Trim(f.Where, "\"“” ")
		if ids := criteria.IDs(f.Where, projects); len(ids) > 0 {
			c.Title = "with both in, " + ids[0] + " stops being true: " + strings.Trim(said(f.Where), "\"“” ")
		}
	} else if f.Where != "" {
		c.Detail = strings.TrimSpace(f.Where + "\n" + c.Detail)
	}
	if len(f.Witnesses) > 0 {
		w := f.Witnesses[0]
		c.Detail += "\n" + example(w.Input, w.Base, w.Left, w.Right, w.Merge)
	}
	c.Detail = strings.TrimSpace(c.Detail)
	return c
}

// example words one input: what it gives today, with each branch, and with both.
func example(in, base, left, right, both string) string {
	alone := "with either one alone " + left
	if left != right {
		alone = "with one " + left + ", with the other " + right
	}
	if in != "" {
		in = "For " + in + ": "
	}
	return fmt.Sprintf("%stoday %s, %s, with both %s", in, base, alone, both)
}
