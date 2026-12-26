// SPDX-License-Identifier: MIT

package checks

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/gitx"
	"github.com/20041540MichaelKelly/seaworthy/internal/model"
	"github.com/20041540MichaelKelly/seaworthy/internal/policy"
	"github.com/20041540MichaelKelly/seaworthy/internal/vuln"
)

// ---- Security: is what it brings in safe? ----

// hostile findings mean that installing or running this change could itself do
// harm, so nothing after this check runs its code.
var hostile = map[string]string{
	"CUS204": "it brings in known malware", "malware": "it brings in known malware",
	"CUS206": "one of its packages may come from the wrong place",
	"CUS301": "it brings in a package that runs its own code when installed",
}

func unsafe(fs []model.Finding) string {
	for _, f := range fs {
		if why := hostile[f.Rule]; why != "" && f.Level == model.Block && f.Waived == "" {
			return why
		}
		for _, a := range f.Aka {
			if why := hostile[a]; why != "" && f.Waived == "" {
				return why
			}
		}
	}
	return ""
}

func security(e *evidence) model.Check {
	out, brought, err := packages(e.Context)
	if err != nil {
		return failed("%v", err)
	}
	if e.Policy.Vulnerabilities == "off" {
		return out
	}
	now, had, asked, err := changed(e.Context)
	if err != nil {
		brought = append(brought, "")
		out.Findings = append(out.Findings, model.Finding{Rule: "vulnerabilities-unread", Level: model.Open,
			Title: "Its packages could not be checked for known vulnerabilities", Detail: err.Error() + ".", Fix: "Run it again. If this machine has no internet, point SEAWORTHY_OSV_URL at a mirror."})
	}
	if out.Summary == "brings in no new packages" && len(asked) > 0 { // there is no lockfile, only package.json
		out.Summary = plural(len(asked), "package") + " added or upgraded"
	}
	// Customs looks vulnerabilities up too, without their severity. Its answer
	// is only needed for packages this check could not read a version for.
	var keep []model.Finding
	for i, f := range out.Findings {
		pkg := brought[i]
		if f.Rule == "CUS205" && asked[pkg] {
			continue
		}
		keep = append(keep, f)
	}
	malware := map[string]bool{}
	for i, f := range out.Findings {
		malware[brought[i]] = malware[brought[i]] || f.Rule == "CUS204"
	}
	out.Findings = keep
	was := map[string]bool{}
	for _, h := range had {
		was[h.Package.Ecosystem+h.Package.Name+h.ID] = true
	}
	is := map[string]bool{}
	fresh, stale := []vuln.Hit{}, 0
	for _, h := range now {
		k := h.Package.Ecosystem + h.Package.Name + h.ID
		is[k] = true
		switch {
		case was[k]: // it was there before this change
			stale++
		case h.Malware && malware[strings.ToLower(h.Package.Ecosystem)+":"+h.Package.Name+"@"+h.Package.Version]:
		default:
			fresh = append(fresh, h)
		}
	}
	for _, h := range had {
		if !is[h.Package.Ecosystem+h.Package.Name+h.ID] && (h.Malware || e.Policy.Blocks(h.Severity)) {
			out.Cures = append(out.Cures, h.ID+" in "+h.Package.Name)
		}
	}
	sort.Strings(out.Cures)
	sort.SliceStable(fresh, func(i, j int) bool { return vuln.Rank(fresh[i].Severity) > vuln.Rank(fresh[j].Severity) })
	for _, h := range fresh {
		out.Findings = append(out.Findings, known(h, e.Policy))
	}
	sort.SliceStable(out.Findings, func(i, j int) bool {
		return out.Findings[i].Level == model.Block && out.Findings[j].Level != model.Block
	})
	if len(fresh) > 0 {
		out.Summary += fmt.Sprintf(", %s brought in", many(len(fresh), "known vulnerability", "known vulnerabilities"))
	}
	if stale > 0 {
		out.Summary += fmt.Sprintf(", %d already here", stale)
	}
	if n := len(out.Cures); n > 0 {
		out.Summary += ", gets rid of " + out.Cures[0]
		if n > 1 {
			out.Summary += fmt.Sprintf(" and %d more", n-1)
		}
	}
	if n := len(out.Findings); n > 0 && len(fresh) == 0 && out.Findings[0].Level == model.Block {
		out.Summary = plural(n, "problem") + " with what it brings in"
	}
	return out
}

func many(n int, one, more string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, more)
}

// known words one vulnerability.
func known(h vuln.Hit, p *policy.Policy) model.Finding {
	f := model.Finding{Rule: h.ID, Aka: h.Others, Level: model.Warn, File: h.Package.File, Detail: h.Summary}
	id := h.Package.Name + " " + h.Package.Version
	switch {
	case h.Malware:
		f.Level, f.Aka = model.Block, append(f.Aka, "malware")
		f.Title, f.Fix = id+" is known malware", "Remove it, and change any password or key the machine that installed it could read."
		return f
	case h.Severity == "unknown":
		f.Title = id + " has a known vulnerability nobody has rated yet"
	default:
		f.Title = fmt.Sprintf("%s has a known %s vulnerability", id, h.Severity)
		if p.Blocks(h.Severity) {
			f.Level = model.Block
		}
	}
	if h.Severity == "low" || h.Severity == "medium" || h.Severity == "high" || h.Severity == "critical" {
		f.Title = fmt.Sprintf("%s has a known vulnerability, rated %s", id, h.Severity)
	}
	if f.Detail != "" {
		f.Detail = strings.TrimSuffix(f.Detail, ".") + "."
	}
	if h.Fixed != "" {
		f.Fix = "Move to " + h.Fixed + " or later."
	} else {
		f.Fix = "No fixed version is known. Use something else, or accept it for a time with a waiver for " + h.ID + "."
	}
	return f
}

// changed looks up the packages a change adds, and the ones it takes away.
func changed(c Context) (now, had []vuln.Hit, asked map[string]bool, err error) {
	touched := map[string]bool{}
	for _, f := range c.changedLocks() {
		touched[f] = true
	}
	asked = map[string]bool{}
	if len(touched) == 0 {
		return
	}
	before, err := Locked(c.Repo, c.Base)
	if err != nil {
		return
	}
	after, err := Locked(c.Repo, c.Head)
	if err != nil {
		return
	}
	names := func(a, b []vuln.Package) map[string]bool { // packages in a whose version is not in b
		in := map[string]bool{}
		for _, p := range b {
			in[p.Key()] = true
		}
		out := map[string]bool{}
		for _, p := range a {
			if !in[p.Key()] {
				out[p.Ecosystem+p.Name] = true
			}
		}
		return out
	}
	added, gone := names(after, before), names(before, after)
	pick := func(ps []vuln.Package) (out []vuln.Package) {
		for _, p := range vuln.Unique(ps) {
			if added[p.Ecosystem+p.Name] || gone[p.Ecosystem+p.Name] {
				out = append(out, p)
			}
		}
		return
	}
	src := c.Known
	if src == nil {
		src = vuln.FromEnv()
	}
	a, b := pick(after), pick(before)
	if len(a)+len(b) == 0 {
		return
	}
	if now, err = src.Lookup(a); err == nil {
		had, err = src.Lookup(b)
	}
	if err != nil {
		if len(added) == 0 { // it only takes packages away, so all this could have told is what that mends
			return nil, nil, asked, nil
		}
		return
	}
	for _, p := range a {
		asked[strings.ToLower(p.Ecosystem)+":"+p.Name+"@"+p.Version] = true
	}
	return
}

func (c Context) changedLocks() (out []string) {
	files, _ := c.Repo.Changed(c.Base, c.Head)
	for _, f := range files {
		if vuln.Is(f) || path.Base(f) == "package.json" {
			out = append(out, f)
		}
	}
	return
}

// Locked reads every package version a commit pins, direct and indirect.
func Locked(r gitx.Repo, sha string) ([]vuln.Package, error) {
	list, err := r.Git("ls-tree", "-r", "-z", "--name-only", sha)
	if err != nil {
		return nil, err
	}
	var out []vuln.Package
	locks, manifests := map[string]bool{}, []string{}
	for _, f := range strings.Split(list, "\x00") {
		if path.Base(f) == "package.json" && !strings.Contains("/"+f, "/node_modules/") {
			manifests = append(manifests, f)
		}
		if !vuln.Is(f) {
			continue
		}
		b, ok := r.Show(sha, f)
		if !ok {
			continue
		}
		ps, err := vuln.Read(f, b)
		if err != nil {
			return nil, fmt.Errorf("%s cannot be read: %w", f, err)
		}
		if strings.HasSuffix(f, "package-lock.json") || strings.HasSuffix(f, "pnpm-lock.yaml") || strings.HasSuffix(f, "yarn.lock") || strings.HasSuffix(f, "npm-shrinkwrap.json") {
			locks[path.Dir(f)] = true
		}
		out = append(out, ps...)
	}
	// Without a lockfile, the versions written in package.json are all there is.
	for _, f := range manifests {
		covered := false
		for d := path.Dir(f); ; d = path.Dir(d) {
			covered = covered || locks[d]
			if d == "." || d == "/" {
				break
			}
		}
		if b, ok := r.Show(sha, f); ok && !covered {
			out = append(out, vuln.Manifest(f, b)...)
		}
	}
	return out, nil
}

// packages asks Customs where everything this change brings in comes from. The
// second result names the package behind each finding.
func packages(c Context) (model.Check, []string, error) {
	var none model.Check
	wt, done, err := c.Repo.Worktree(c.Head)
	if err != nil {
		return none, nil, err
	}
	defer done()
	// Customs reads its settings from the tree it scans. Give it the base branch's.
	cfg := filepath.Join(wt.Dir, ".customs.yml")
	os.Remove(cfg)
	if b, ok := c.Repo.Show(c.Base, ".customs.yml"); ok {
		if err := os.WriteFile(cfg, b, 0o644); err != nil {
			return none, nil, err
		}
	}
	var r struct {
		Summary  struct{ Added, Upgraded, SourceFiles int }
		Findings []struct {
			Rule, Severity, Package, File, Title, Detail, Fix string
			Line                                              int
			Allowed                                           bool
		}
	}
	res, err := run("customs", wt.Dir, 6*time.Minute, nil, &r, "scan", "--base", c.Base, "--format", "json")
	if err != nil {
		return none, nil, err
	}
	if res.Code > 1 {
		return none, nil, fmt.Errorf("customs stopped with code %d: %s", res.Code, tail(res.Err))
	}
	out, from := model.Check{}, []string{}
	for _, f := range r.Findings {
		lv := model.Level(f.Severity)
		if f.Allowed {
			lv = model.Info
		}
		out.Findings = append(out.Findings, model.Finding{Rule: f.Rule, Level: lv, File: f.File, Line: f.Line, Title: f.Title, Detail: f.Detail, Fix: f.Fix})
		from = append(from, f.Package)
	}
	switch n := r.Summary.Added + r.Summary.Upgraded; n {
	case 0:
		out.Summary = "brings in no new packages"
	default:
		out.Summary = plural(n, "package") + " added or upgraded"
	}
	return out, from, nil
}
