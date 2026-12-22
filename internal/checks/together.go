// SPDX-License-Identifier: MIT

package checks

import (
	"fmt"
	"strings"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/criteria"
	"github.com/20041540MichaelKelly/seaworthy/internal/gitx"
	"github.com/20041540MichaelKelly/seaworthy/internal/memo"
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
//
// Each pair is compared once: only pairs with a branch that has moved, or a
// base that has, are compared again. Several are compared at once, so a test
// that failed then is run again with nothing else going on before it counts:
// two copies of a suite can want the same port.
func Together(repo gitx.Repo, base string, names []string, nodeModules string, projects []string, at int, kept *memo.Store) ([]model.Conflict, int, error) {
	if len(names) < 2 {
		return nil, 0, nil
	}
	sha := map[string]string{}
	for _, n := range append([]string{base}, names...) {
		s, err := repo.SHA("refs/heads/" + n)
		if err != nil {
			return nil, 0, err
		}
		sha[n] = s
	}
	compare := func(at int, focus string, names ...string) ([]pair, error) {
		args := []string{"-repo", ".", "-base", base, "-format", "json", "-j", fmt.Sprint(max(1, at))}
		if nodeModules != "" {
			args = append(args, "-node-modules", nodeModules)
		}
		if focus != "" {
			args = append(args, "-focus", focus)
		}
		var r struct{ Pairs []pair }
		res, err := run("clash", repo.Dir, 2*time.Hour, nil, &r, append(args, names...)...)
		if err == nil && res.Code > 1 {
			err = fmt.Errorf("clash stopped with code %d: %s", res.Code, tail(res.Err))
		}
		return r.Pairs, err
	}
	// What is kept for a pair holds each branch's comparison with the base too.
	key := func(a, b string) string {
		return kept.Key("pair", sha[base], a, sha[a], b, sha[b], memo.Packages(nodeModules))
	}
	var pairs []pair
	todo := map[string][]string{} // who each branch has yet to be compared with
	left := 0
	for i, a := range names {
		for _, b := range names[i+1:] {
			var old []pair
			if kept.Get(key(a, b), &old) {
				pairs = append(pairs, old...)
				continue
			}
			todo[a], todo[b] = append(todo[a], b), append(todo[b], a)
			left++
		}
	}
	fresh := func(ps []pair, err error) error {
		if err != nil {
			return err
		}
		if at > 1 {
			for i, p := range ps {
				if !p.failed() || p.WithBase {
					continue
				}
				alone, err := compare(1, p.Left, p.Left, p.Right)
				if err != nil {
					return err
				}
				for _, q := range alone {
					if q.between(p.Left, p.Right) {
						ps[i] = q
					}
				}
			}
		}
		pairs = append(pairs, ps...)
		for i, p := range ps {
			if p.WithBase || p.Status == "unchecked" {
				continue
			}
			keep := []pair{ps[i]}
			for _, q := range ps {
				if q.WithBase && (q.has(p.Left) || q.has(p.Right)) {
					keep = append(keep, q)
				}
			}
			kept.Put(key(p.Left, p.Right), keep, nil)
			kept.Put(key(p.Right, p.Left), keep, nil)
		}
		return nil
	}
	if left == len(names)*(len(names)-1)/2 {
		if err := fresh(compare(at, "", names...)); err != nil {
			return nil, 0, err
		}
		left = 0
	}
	for left > 0 { // the branch with most left to compare goes first
		most := names[0]
		for _, n := range names {
			if len(todo[n]) > len(todo[most]) {
				most = n
			}
		}
		with := todo[most]
		if err := fresh(compare(at, most, append([]string{most}, with...)...)); err != nil {
			return nil, 0, err
		}
		left -= len(with)
		delete(todo, most)
		for _, n := range with {
			todo[n] = without(todo[n], most)
		}
	}

	var out []model.Conflict
	seen, based := map[string]bool{}, map[string]bool{}
	for _, p := range pairs {
		if p.WithBase { // it comes with every pair that has the branch in it
			if based[p.Left+"\x00"+p.Right] {
				continue
			}
			based[p.Left+"\x00"+p.Right] = true
		}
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

func without(xs []string, x string) (out []string) {
	for _, y := range xs {
		if y != x {
			out = append(out, y)
		}
	}
	return
}

func (p pair) has(n string) bool        { return p.Left == n || p.Right == n }
func (p pair) between(a, b string) bool { return !p.WithBase && p.has(a) && p.has(b) }

// failed reports whether a test run had a say in the result.
func (p pair) failed() bool {
	for _, f := range p.Findings {
		if f.Layer == "tests" || f.Layer == "build" {
			return true
		}
	}
	return false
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
