// SPDX-License-Identifier: MIT

package checks

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/model"
)

// ---- Cluster: will it run there, after the next upgrade too? ----

type k8s struct {
	Verdict  string
	Summary  struct{ Scanned, SkippedTemplated int }
	Findings []struct {
		Status, Label, Rule, Kind, Name, File, Detail, Replacement, APIVersion string
		Line                                                                   int
	}
}

func cluster(e *evidence) model.Check {
	c, g := e.Context, e.Policy.Kubernetes
	paths := g.Paths
	if len(paths) == 0 {
		paths = []string{"."}
	}
	touched := false
	for _, f := range e.files {
		if ext := filepath.Ext(f); ext != ".yaml" && ext != ".yml" && ext != ".json" {
			continue
		}
		for _, p := range paths {
			p = strings.Trim(filepath.Clean(p), "/")
			touched = touched || p == "." || f == p || strings.HasPrefix(f, p+"/")
		}
	}
	if !touched {
		return model.Check{Status: model.Skipped, Summary: "no Kubernetes manifests changed", Blind: unchecked(e)}
	}
	scan := func(sha string) (k8s, error) {
		var r k8s
		wt, done, err := c.Repo.Worktree(sha)
		if err != nil {
			return r, err
		}
		defer done()
		args := []string{"--current", g.From, "--target", g.To, "--format", "json"}
		n := 0
		for _, p := range paths {
			if _, err := os.Stat(filepath.Join(wt.Dir, p)); err == nil {
				args, n = append(args, p), n+1
			}
		}
		if n == 0 {
			return r, nil
		}
		res, err := run("shipshape", wt.Dir, 2*time.Minute, nil, &r, args...)
		if err == nil && res.Code > 1 {
			err = fmt.Errorf("shipshape stopped with code %d: %s", res.Code, tail(res.Err))
		}
		return r, err
	}
	before, err := scan(c.Base)
	if err != nil {
		return failed("on the base branch: %v", err)
	}
	after, err := scan(c.Head)
	if err != nil {
		return failed("%v", err)
	}
	// Only what this pull request adds counts against it. Counting, not just
	// matching, keeps a second copy of an old problem visible.
	old := map[string]int{}
	for _, f := range before.Findings {
		old[f.Rule+"\x00"+f.Kind+"\x00"+f.Name+"\x00"+f.File]++
	}
	out, had := model.Check{Blind: unchecked(e)}, 0
	for _, f := range after.Findings {
		k := f.Rule + "\x00" + f.Kind + "\x00" + f.Name + "\x00" + f.File
		if old[k] > 0 {
			old[k]--
			had++
			continue
		}
		lv, fix, what := model.Warn, "", f.APIVersion
		if x, ok := strings.CutPrefix(f.Rule, "field/"); ok {
			what = strings.ReplaceAll(x, "-", " ")
		}
		if f.Status == "blocker" {
			lv = model.Block
		}
		if f.Replacement != "" {
			fix = "Move to " + f.Replacement + "."
		}
		out.Findings = append(out.Findings, model.Finding{Rule: f.Rule, Level: lv, File: f.File, Line: f.Line,
			Title: fmt.Sprintf("%s %s: %s %s", f.Kind, f.Name, what, lower(f.Label)), Detail: f.Detail, Fix: fix})
	}
	if after.Summary.SkippedTemplated > 0 {
		out.Findings = append(out.Findings, model.Finding{Rule: "templated", Level: model.Warn, Title: plural(after.Summary.SkippedTemplated, "templated file") + " not checked",
			Fix: "Render the chart and point kubernetes.paths at the output."})
	}
	out.Summary = fmt.Sprintf("%s checked for Kubernetes %s to %s", plural(after.Summary.Scanned, "resource"), g.From, g.To)
	if had > 0 {
		out.Summary += fmt.Sprintf("; %s already on the base branch", plural(had, "problem"))
	}
	return out
}
