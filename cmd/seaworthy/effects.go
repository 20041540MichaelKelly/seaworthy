// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/20041540MichaelKelly/seaworthy/internal/checks"
	"github.com/20041540MichaelKelly/seaworthy/internal/gitx"
	"github.com/20041540MichaelKelly/seaworthy/internal/model"
	"github.com/20041540MichaelKelly/seaworthy/internal/planner"
	"github.com/20041540MichaelKelly/seaworthy/internal/render"
)

// effectsCmd asks one question on its own: what else did a change do? Given
// commits that have already been merged, it answers for each of them, which is
// how to find out whether it would have caught something.
func effectsCmd(args []string) (int, error) {
	fs, c := flags("effects"), common{}
	c.add(fs)
	head := fs.String("head", "HEAD", "branch to compare with where it left the base branch")
	out := fs.String("out", "", "also write effects.json to this directory")
	if err := fs.Parse(args); err != nil {
		return 2, err
	}
	o, err := c.options()
	if err != nil {
		return 2, err
	}
	s, done, err := planner.Open(o)
	if err != nil {
		return 2, err
	}
	defer done()
	src := gitx.Repo{Dir: c.dir}
	type job struct{ base, head, title string }
	var jobs []job
	for _, x := range fs.Args() {
		sha, err := src.Resolve(x)
		if err != nil {
			return 2, err
		}
		parent, err := src.Resolve(sha + "^") // for a merge, the branch it went into
		if err != nil {
			return 2, fmt.Errorf("%s has nothing before it to compare with", x)
		}
		title, _ := src.Git("log", "-1", "--format=%h %s", sha)
		jobs = append(jobs, job{parent, sha, strings.TrimSpace(title)})
	}
	if len(jobs) == 0 {
		sha, err := src.Resolve(*head)
		if err != nil {
			return 2, err
		}
		base, err := src.Git("merge-base", s.BaseSHA, sha)
		if err != nil {
			return 2, err
		}
		jobs = append(jobs, job{strings.TrimSpace(base), sha, *head})
	}
	type result struct {
		Commit string      `json:"commit"`
		Title  string      `json:"title"`
		Check  model.Check `json:"check"`
	}
	var all []result
	for _, j := range jobs {
		r, err := checks.Effects(s.Context(j.base, j.head))
		if err != nil {
			return 2, err
		}
		render.Effects(os.Stdout, j.title, &r, colour())
		all = append(all, result{j.head, j.title, r})
	}
	if len(all) > 1 {
		n, blind := 0, 0
		for _, r := range all {
			if len(r.Check.Findings) > 0 {
				n++
			}
			if r.Check.Status == model.Unknown {
				blind++
			}
		}
		fmt.Printf("%d of %d changes moved something they did not edit", n, len(all))
		if blind > 0 {
			fmt.Printf("; %d could not be followed", blind)
		}
		fmt.Println(".")
	}
	if *out != "" {
		if err := os.MkdirAll(*out, 0o755); err != nil {
			return 2, err
		}
		if err := writeJSON(filepath.Join(*out, "effects.json"), all); err != nil {
			return 2, err
		}
	}
	return 0, nil
}
