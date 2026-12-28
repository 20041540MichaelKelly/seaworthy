// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/20041540MichaelKelly/seaworthy/internal/checks"
	"github.com/20041540MichaelKelly/seaworthy/internal/github"
	"github.com/20041540MichaelKelly/seaworthy/internal/planner"
	"github.com/20041540MichaelKelly/seaworthy/internal/render"
)

// scanCmd looks up every package the base branch has locked. Pull requests
// are only asked about what they bring in, so this is what notices a problem
// published after a package was merged. It also looks for ways into the app
// that do not ask who is calling, which it does by reading and not by trying.
func scanCmd(args []string) (int, error) {
	fs, c := flags("scan"), common{}
	c.add(fs)
	name := fs.String("name", "", "repository name to show")
	out := fs.String("out", "", "also write scan.json and scan.md to this directory")
	issue := fs.Bool("issue", false, "keep one GitHub issue up to date with the result")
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
	r, err := checks.Scan(s.Repo, s.BaseSHA, s.Policy, nil, s.Now)
	if err != nil {
		return 2, err
	}
	if err := checks.Doors(s.Repo, r, s.Policy, s.Now); err != nil {
		return 2, err
	}
	r.Repo, r.Branch = *name, c.base
	render.ScanText(os.Stdout, r, colour())
	md := render.ScanMarkdown(r)
	if *out != "" {
		if err := os.MkdirAll(*out, 0o755); err != nil {
			return 2, err
		}
		if err := writeJSON(filepath.Join(*out, "scan.json"), r); err != nil {
			return 2, err
		}
		if err := os.WriteFile(filepath.Join(*out, "scan.md"), []byte(md), 0o644); err != nil {
			return 2, err
		}
	}
	if err := summary(md); err != nil {
		return 2, err
	}
	bad, rest := r.Count()
	if *issue {
		g, err := github.FromEnv("")
		if err != nil {
			return 2, err
		}
		if err := g.Issue(render.ScanTitle(r), md, bad+rest+r.Open() == 0); err != nil {
			return 2, fmt.Errorf("the scan finished, but its issue could not be updated: %w", err)
		}
	}
	if bad > 0 {
		return 1, nil
	}
	return 0, nil
}
