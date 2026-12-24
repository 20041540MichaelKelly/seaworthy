// SPDX-License-Identifier: MIT

package checks

import (
	"path"
	"regexp"
	"strings"

	"github.com/20041540MichaelKelly/seaworthy/internal/effects"
	"github.com/20041540MichaelKelly/seaworthy/internal/kind"
	"github.com/20041540MichaelKelly/seaworthy/internal/model"
	"github.com/20041540MichaelKelly/seaworthy/internal/policy"
)

// kind works out what sort of change this is, once. Code that nothing about it
// can place, such as a pricing helper, is placed by what uses it.
func (e *evidence) kind() kind.Kind {
	if e.sort != nil {
		return *e.sort
	}
	k := kind.Kind{Files: map[string][]string{}, Reach: map[string]string{}}
	e.sort = &k
	for _, f := range e.files {
		b, ok := e.Repo.Show(e.Head, f)
		if !ok {
			b, _ = e.Repo.Show(e.Base, f)
		}
		if f == policy.File || strings.Contains("/"+f, "/.exhibit/") { // how it is checked, not what it does
			k.Files[kind.Tests] = append(k.Files[kind.Tests], f)
			continue
		}
		a := kind.File(f, string(b), testFile.MatchString(f))
		k.Files[a] = append(k.Files[a], f)
	}
	if len(k.Files[kind.Shared]) == 0 {
		return k
	}
	c, _, err := e.change()
	if err != nil {
		return k
	}
	users, _ := c.New.Reach(k.Files[kind.Shared])
	for _, f := range users {
		if !effects.Code(f) || testFile.MatchString(f) {
			continue
		}
		if a := kind.File(f, c.New.Read(f), false); (a == kind.Screen || a == kind.Server) && k.Reach[a] == "" {
			k.Reach[a] = f
		}
	}
	return k
}

var workflow = regexp.MustCompile(`^\.github/workflows/`)

// unchecked lists deployment files that no check here understands, and says
// how to show they work. A command check that held in this trial and ran the
// right tool counts.
func unchecked(e *evidence) (out []string) {
	for _, f := range e.kind().Files[kind.Deploy] {
		if workflow.MatchString(f) { // the security check reads these
			continue
		}
		try := "docker build"
		switch {
		case strings.HasSuffix(f, ".tf") || strings.HasSuffix(f, ".tfvars") || strings.HasSuffix(f, ".hcl"):
			try = "terraform validate"
		case strings.Contains("/"+f, "/charts/") || strings.Contains("/"+f, "/helm/") || path.Base(f) == "Chart.yaml" || strings.HasPrefix(path.Base(f), "values"):
			try = "helm template"
		case strings.Contains(path.Base(f), "compose"):
			try = "docker compose config"
		case !strings.Contains(strings.ToLower(path.Base(f)), "dockerfile"):
			try = ""
		}
		if try != "" && strings.Contains(e.commands, try) {
			continue
		}
		s := f + ": nothing here checks this kind of file"
		if try != "" {
			s += ". A case with a command check, such as `" + try + "`, would"
		}
		out = append(out, s)
	}
	return
}

// undeployed speaks up when a change alters how things are deployed and nobody
// has switched the check for that on. Kubernetes files hold a change back, like
// anything else that could not be settled.
func undeployed(e *evidence) (model.Check, bool) {
	k := e.kind()
	c := model.Check{Name: "cluster", Mode: e.Policy.Checks["cluster"], Status: model.Skipped, Summary: "changes how it is deployed", Blind: unchecked(e)}
	if c.Mode == "" {
		c.Mode = "block"
	}
	if n := len(k.Files[kind.Cluster]); n > 0 {
		c.Status, c.Final = model.Unknown, true
		c.Summary = "changes " + plural(n, "Kubernetes file") + ", and nobody has said which versions to check; set kubernetes in seaworthy.json"
	}
	return c, c.Status == model.Unknown || len(c.Blind) > 0
}
