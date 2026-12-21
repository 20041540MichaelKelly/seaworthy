// Package gates runs each tool on one pull request and translates its report
// into findings. No adapter turns "could not run" into a pass.
package gates

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/criteria"
	"github.com/20041540MichaelKelly/seaworthy/internal/gitx"
	"github.com/20041540MichaelKelly/seaworthy/internal/model"
	"github.com/20041540MichaelKelly/seaworthy/internal/policy"
	"github.com/20041540MichaelKelly/seaworthy/internal/tools"
)

// Context is everything a gate needs to judge one pull request.
type Context struct {
	Repo   gitx.Repo // scratch clone
	Base   string    // commit the branch left the base at
	Head   string
	Policy *policy.Policy
	QA     string // Edgehound run directory or findings.md, if there is one
	Now    time.Time

	About   string        // branch name and title, to find its ticket
	Tickets criteria.Book // nil when none were supplied
	Modules string        // node_modules to borrow
}

var own = regexp.MustCompile(`^(seaworthy\.json|\.customs\.yml|\.github/workflows/seaworthy[^/]*)$`)

// Judge runs every per-PR gate the policy asks for.
func Judge(c Context) []model.Gate {
	files, err := c.Repo.Changed(c.Base, c.Head)
	if err != nil {
		return []model.Gate{{Name: "policy", Mode: "block", Status: model.Unknown, Summary: err.Error()}}
	}
	out := []model.Gate{guard(files)}
	for _, name := range policy.Gates {
		g := c.Policy.Gates[name]
		if name == "clash" || g.Mode == "off" {
			continue // Clash judges pairs, in the plan
		}
		t := time.Now()
		var r model.Gate
		switch name {
		case "customs":
			r = customs(c, g)
		case "watertight":
			r = watertight(c)
		case "shipshape":
			r = shipshape(c, g, files)
		case "edgehound":
			r = edgehound(c)
		case "criteria":
			r = judgeCriteria(c, g)
		}
		r.Name, r.Mode, r.Seconds = name, g.Mode, time.Since(t).Seconds()
		for i := range r.Findings {
			r.Findings[i].Gate = name
		}
		c.Policy.Waive(r.Findings, c.Now)
		r.Decide()
		if n := waived(r.Findings); n > 0 {
			r.Summary += fmt.Sprintf(" (%d waived)", n)
		}
		out = append(out, r)
	}
	return out
}

func waived(fs []model.Finding) (n int) {
	for _, f := range fs {
		if f.Waived != "" {
			n++
		}
	}
	return
}

// guard stops a pull request from editing the rules it is judged by.
func guard(files []string) model.Gate {
	g := model.Gate{Name: "policy", Mode: "block", Status: model.Pass, Summary: "judged by the base branch's rules"}
	for _, f := range files {
		if own.MatchString(f) {
			g.Findings = append(g.Findings, model.Finding{Gate: "policy", Rule: "edits-gate", Level: model.Block, File: f, Line: 1,
				Title: "This pull request edits the rules that judge it",
				Fix:   "Move the change to its own pull request and have an admin merge it."})
			g.Summary = "edits the gate itself"
		}
	}
	g.Decide()
	return g
}

func failed(format string, a ...any) model.Gate {
	return model.Gate{Status: model.Unknown, Summary: fmt.Sprintf(format, a...)}
}

func tail(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		s = s[i+1:]
	}
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}

// run executes a tool and decodes the JSON it prints.
func run(tool, dir string, limit time.Duration, into any, args ...string) (gitx.Result, error) {
	cmd, err := tools.Command(tool)
	if err != nil {
		return gitx.Result{}, err
	}
	res, err := gitx.Run(dir, limit, nil, cmd[0], append(cmd[1:], args...)...)
	if err != nil {
		return res, err
	}
	if res.TimedOut {
		return res, fmt.Errorf("%s did not finish within %s", tool, limit)
	}
	if into != nil {
		if err := json.Unmarshal([]byte(res.Out), into); err != nil {
			why := tail(res.Err)
			if why == "" {
				why = "it printed no report"
			}
			return res, fmt.Errorf("%s stopped with code %d: %s", tool, res.Code, why)
		}
	}
	return res, nil
}

func plural(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %ss", n, one)
}

// ---- Customs: what is this change bringing in? ----

func customs(c Context, g policy.Gate) model.Gate {
	wt, done, err := c.Repo.Worktree(c.Head)
	if err != nil {
		return failed("%v", err)
	}
	defer done()
	// Customs reads its settings from the tree it scans. Give it the base branch's.
	cfg := filepath.Join(wt.Dir, ".customs.yml")
	os.Remove(cfg)
	if b, ok := c.Repo.Show(c.Base, ".customs.yml"); ok {
		if err := os.WriteFile(cfg, b, 0o644); err != nil {
			return failed("%v", err)
		}
	}
	var r struct {
		Summary  struct{ Added, Upgraded, SourceFiles int }
		Findings []struct {
			Rule, Severity, File, Title, Detail, Fix string
			Line                                     int
			Allowed                                  bool
		}
	}
	res, err := run("customs", wt.Dir, 6*time.Minute, &r, append([]string{"scan", "--base", c.Base, "--format", "json"}, g.Args...)...)
	if err != nil {
		return failed("%v", err)
	}
	if res.Code > 1 {
		return failed("customs stopped with code %d: %s", res.Code, tail(res.Err))
	}
	out := model.Gate{}
	for _, f := range r.Findings {
		lv := model.Level(f.Severity)
		if f.Allowed {
			lv = model.Info
		}
		out.Findings = append(out.Findings, model.Finding{Rule: f.Rule, Level: lv, File: f.File, Line: f.Line, Title: f.Title, Detail: f.Detail, Fix: f.Fix})
	}
	out.Summary = fmt.Sprintf("%s and %s checked", plural(r.Summary.Added+r.Summary.Upgraded, "package change"), plural(r.Summary.SourceFiles, "source file"))
	return out
}

// ---- Watertight: does the evidence for it hold up? ----

func watertight(c Context) model.Gate {
	dir, err := os.MkdirTemp(filepath.Dir(c.Repo.Dir), "proof-")
	if err != nil {
		return failed("%v", err)
	}
	defer os.RemoveAll(dir)
	res, err := run("watertight", c.Repo.Dir, 45*time.Minute, nil, "run", "--base", c.Base, "--head", c.Head, "--out", dir)
	if err != nil {
		return failed("%v", err)
	}
	type item struct {
		Path, What, Fix, Before, After string
		Line                           int
	}
	var r struct {
		Verdict string
		Gates   []struct {
			ID, Title, Status, Summary string
			Failures, Warnings         []item
		}
	}
	b, err := os.ReadFile(filepath.Join(dir, "report.json"))
	if err != nil || json.Unmarshal(b, &r) != nil {
		return failed("watertight stopped with code %d: %s", res.Code, tail(res.Err))
	}
	out := model.Gate{}
	var bad, open, good []string
	for _, g := range r.Gates {
		switch g.Status {
		case "fail":
			bad = append(bad, strings.ToLower(g.Title))
			if len(g.Failures) == 0 {
				g.Failures = []item{{What: g.Title + ": " + g.Summary}}
			}
		case "unknown":
			open = append(open, strings.ToLower(g.Title)+" ("+g.Summary+")")
		case "pass", "warn":
			good = append(good, g.ID)
		}
		add := func(items []item, lv model.Level) {
			for _, f := range items {
				d := ""
				if f.Before != "" {
					d = "Changing `" + f.Before + "` to `" + f.After + "` breaks no test."
				}
				out.Findings = append(out.Findings, model.Finding{Rule: g.ID, Level: lv, File: f.Path, Line: f.Line, Title: strings.TrimSuffix(f.What, "."), Detail: d, Fix: f.Fix})
			}
		}
		if g.Status == "fail" {
			add(g.Failures, model.Block)
		}
		add(g.Warnings, model.Warn)
	}
	switch {
	case r.Verdict == "inconclusive":
		out.Status, out.Summary = model.Unknown, "could not finish: "+strings.Join(open, ", ")
		if len(open) == 0 {
			out.Summary = "nothing in this change could be checked"
		}
	case r.Verdict == "fail":
		out.Summary = "failed: " + strings.Join(bad, ", ")
	case r.Verdict == "pass":
		out.Summary = fmt.Sprintf("%s held up", plural(len(good), "check"))
	default:
		return failed("watertight gave no verdict")
	}
	return out
}

// ---- Shipshape: will the cluster still run it? ----

type k8s struct {
	Verdict  string
	Summary  struct{ Scanned, SkippedTemplated int }
	Findings []struct {
		Status, Label, Rule, Kind, Name, File, Detail, Replacement, APIVersion string
		Line                                                                   int
	}
}

func shipshape(c Context, g policy.Gate, files []string) model.Gate {
	paths := g.Paths
	if len(paths) == 0 {
		paths = []string{"."}
	}
	touched := false
	for _, f := range files {
		if ext := filepath.Ext(f); ext != ".yaml" && ext != ".yml" && ext != ".json" {
			continue
		}
		for _, p := range paths {
			p = strings.Trim(filepath.Clean(p), "/")
			touched = touched || p == "." || f == p || strings.HasPrefix(f, p+"/")
		}
	}
	if !touched {
		return model.Gate{Status: model.Skipped, Summary: "no Kubernetes manifests changed"}
	}
	scan := func(sha string) (k8s, error) {
		var r k8s
		wt, done, err := c.Repo.Worktree(sha)
		if err != nil {
			return r, err
		}
		defer done()
		args := []string{"--current", g.Current, "--target", g.Target, "--format", "json"}
		n := 0
		for _, p := range paths {
			if _, err := os.Stat(filepath.Join(wt.Dir, p)); err == nil {
				args, n = append(args, p), n+1
			}
		}
		if n == 0 {
			return r, nil
		}
		res, err := run("shipshape", wt.Dir, 2*time.Minute, &r, args...)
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
	out, had := model.Gate{}, 0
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
			Fix: "Render the chart and point shipshape's paths at the output."})
	}
	out.Summary = fmt.Sprintf("%s checked for Kubernetes %s to %s", plural(after.Summary.Scanned, "resource"), g.Current, g.Target)
	if had > 0 {
		out.Summary += fmt.Sprintf("; %s already on the base branch", plural(had, "problem"))
	}
	return out
}

func lower(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}

// ---- Edgehound: what did exploratory QA find? ----

var (
	qaHead   = regexp.MustCompile(`(?m)^### (F-\w+):\s*(.+)$`)
	qaStatus = regexp.MustCompile(`Status:\s*(FAIL|SUSPICIOUS|SPEC-GAP|BLOCKED)`)
	qaSev    = regexp.MustCompile(`(?i)Severity[^:\n]*:\s*(S[1-4])`)
)

// edgehound reads the findings of an Edgehound run. The run itself needs
// Claude Code and a person, so its absence is stated rather than hidden.
func edgehound(c Context) model.Gate {
	if c.QA == "" {
		return model.Gate{Status: model.Skipped, Summary: "no QA run supplied; run /edgehound:review-pr in Claude Code"}
	}
	p := c.QA
	if st, err := os.Stat(p); err == nil && st.IsDir() {
		p = filepath.Join(p, "findings.md")
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return failed("cannot read the QA run: %v", err)
	}
	out, s := model.Gate{}, string(b)
	at := qaHead.FindAllStringSubmatchIndex(s, -1)
	for i, m := range at {
		end := len(s)
		if i+1 < len(at) {
			end = at[i+1][0]
		}
		body, status, sev := s[m[1]:end], "", ""
		if x := qaStatus.FindStringSubmatch(body); x != nil {
			status = x[1]
		}
		if x := qaSev.FindStringSubmatch(body); x != nil {
			sev = strings.ToUpper(x[1])
		}
		lv := model.Warn
		if status == "FAIL" && (sev == "S1" || sev == "S2") {
			lv = model.Block
		} else if status == "BLOCKED" {
			lv = model.Info
		}
		out.Findings = append(out.Findings, model.Finding{Rule: s[m[2]:m[3]], Level: lv, Title: strings.TrimSpace(s[m[4]:m[5]]), Detail: strings.TrimSpace(status + " " + sev)})
	}
	out.Summary = plural(len(at), "finding") + " from the QA run"
	return out
}
