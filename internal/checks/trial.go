// SPDX-License-Identifier: MIT

package checks

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/kind"
	"github.com/20041540MichaelKelly/seaworthy/internal/model"
)

// ---- Trial: does it work when it is really run? ----
//
// A case says what was wrong, or missing, and how to measure it. Exhibit starts
// the old version and the new one, runs the same check on both, and decides.
// Once merged, a case is a promise like any other: later changes are run
// against it as it stands on the base branch.

const (
	mostKept  = 12
	keptRuns  = 2
	trialTime = 45 * time.Minute
)

var caseFile = regexp.MustCompile(`^(.*/)?\.exhibit/cases/[^/]+\.json$`)

// edge is a question that this kind of code usually gets wrong.
type edge struct{ ID, Risk, Kind, Where, Ask string }

type exhibitRun struct {
	Versions struct{ Before, After struct{ Commit string } }
	Case     struct {
		ID, Title string
		NotTested []struct{ What, Why string }
	}
	Edges   []edge
	Results []struct {
		Check struct {
			ID, Title, Role, Kind, Criterion, Run string
			Server                                bool
			Covers                                []string
		}
		Verdict struct {
			Status, Why string
			OK, Gap     bool
		}
	}
	Sweep *struct { // what it saw going round the rest of the app
		Plan  struct{ Meant []string }
		Left  int
		Views []struct {
			Path     string
			Changed  int
			Problems []struct{ Kind, When string }
		}
	}
	Conclusion struct {
		Verdict        string
		Blockers, Gaps []string
	}
}

func trial(e *evidence) model.Check {
	out := model.Check{}
	k := e.kind()
	if e.unsafe != "" {
		return failed("not run, because %s", e.unsafe)
	}
	auto := e.proof.findings("trial")
	opened := seen(e.proof)
	if nowhere(auto) {
		auto, opened = nil, false
		out.Blind = append(out.Blind, "what its pages look like: opened on its own, the home page answers 404, as it did before this change")
	}
	var left []model.Finding
	for _, f := range auto {
		if !strings.Contains(f.Title, "nothing opened the app in a browser") { // said below, if it is still true
			left = append(left, f)
			opened = true
		}
	}
	out.Findings = left

	var say []string
	tried := struct{ screen, server bool }{opened, false}
	if e.QA != "" {
		r, fs, err := e.brought()
		if err != nil {
			return failed("cannot use the QA run: %v", err)
		}
		if r != nil {
			say = append(say, e.settle(&out, *r, false, "", &tried.screen, &tried.server))
		} else {
			tried.screen, tried.server = true, true
			out.Findings = append(out.Findings, fs...)
			say = append(say, plural(len(fs), "finding")+" from using it")
		}
	}

	fresh, kept, touched := e.cases()
	lost, round := 0, false
	for _, f := range touched {
		out.Findings = append(out.Findings, model.Finding{Rule: "case-edited", Level: model.Warn, File: f, Title: "It edits or removes a case that keeps an earlier fix fixed",
			Detail: "The case was run here as it was before this change. From now on the new version would be used, if there is one.", Fix: "Check that it still asks for as much."})
	}
	for _, f := range fresh {
		r, dir, err := e.exhibit(f, e.Head, false)
		if err != nil {
			out.Findings = append(out.Findings, model.Finding{Rule: "case-unread", Level: model.Open, File: f, Title: "Its case could not be tried", Detail: upper(err.Error()) + ".", Fix: "Run `exhibit prove " + f + "` on your own machine to see why."})
			continue
		}
		say = append(say, e.settle(&out, r, false, f, &tried.screen, &tried.server))
		round = round || r.Sweep != nil
		if dir != "" {
			out.Evidence = append(out.Evidence, dir)
		}
	}
	// Nobody has to ask for this one: if it is known how to start the app, go round all of it.
	if app := e.app(kept); k.Runs() && !round && app != nil {
		r, dir, err := e.lookRound(app)
		if err != nil {
			out.Findings = append(out.Findings, model.Finding{Rule: "not-started", Level: model.Warn, File: appFile, Title: "The app could not be started to look round it", Detail: upper(err.Error()) + ".",
				Fix: "Put the command that starts it in " + appFile + ". It has to listen on $PORT."})
		} else {
			say = append(say, e.settle(&out, r, false, "", &tried.screen, &tried.server))
			if dir != "" {
				out.Evidence = append(out.Evidence, dir)
			}
		}
	}
	if k.Runs() && len(kept) > 0 {
		if n := len(kept) - mostKept; n > 0 {
			out.Blind = append(out.Blind, plural(n, "more case")+" from earlier fixes")
			kept = kept[:mostKept]
		}
		hold := 0
		for _, f := range kept {
			r, dir, err := e.exhibit(f, e.Base, true)
			if err != nil {
				out.Findings = append(out.Findings, model.Finding{Rule: "case-unread", Level: model.Open, File: f, Title: "Cannot tell whether an earlier fix still holds", Detail: upper(err.Error()) + ".", Fix: "Run `exhibit prove " + f + "` on your own machine to see why."})
				continue
			}
			n := len(out.Findings)
			e.settle(&out, r, true, f, nil, nil)
			if len(out.Findings) == n {
				hold++
			} else if dir != "" {
				out.Evidence = append(out.Evidence, dir)
			}
		}
		lost = len(kept) - hold
		switch {
		case lost == 0 && hold == 1:
			say = append(say, "1 earlier fix still holds")
		case lost == 0:
			say = append(say, fmt.Sprintf("all %d earlier fixes still hold", hold))
		default:
			say = append(say, fmt.Sprintf("%d of %d earlier fixes no longer shown to hold", lost, len(kept)))
		}
	}

	// What this kind of change has to show, and has not.
	screen, server := len(k.Files[kind.Screen]) > 0 && !tried.screen, (len(k.Files[kind.Server])+len(k.Files[kind.Data]) > 0) && !tried.server
	if (screen || server) && lost == 0 { // one that broke something has been tried, and has enough to answer
		if f, owed := e.owed(k, screen, server); owed {
			out.Findings = append(out.Findings, f)
			say = append(say, "nobody has tried it running")
		}
	}
	say = drop(say)
	switch {
	case len(say) > 0:
		out.Summary = strings.Join(say, "; ")
	case len(out.Findings) > 0:
		out.Summary = plural(len(out.Findings), "finding")
	case opened:
		out.Summary = "opened in a browser, nothing wrong"
	default:
		out.Status, out.Summary = model.Skipped, "nothing in it needs trying while it runs"
	}
	return out
}

func drop(xs []string) (out []string) {
	for _, x := range xs {
		if x != "" {
			out = append(out, x)
		}
	}
	return
}

func upper(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + strings.TrimSuffix(s[1:], ".")
}

// cases sorts the case files: ones this change brings, ones already on the
// base branch, and any of those it edits or removes.
func (e *evidence) cases() (fresh, kept, touched []string) {
	was := map[string]bool{}
	list, _ := e.Repo.Git("ls-tree", "-r", "-z", "--name-only", e.Base)
	for _, f := range strings.Split(list, "\x00") {
		if caseFile.MatchString(f) {
			was[f] = true
			if b, _ := e.Repo.Show(e.Base, f); !retired(b) {
				kept = append(kept, f)
			}
		}
	}
	for _, f := range e.files {
		if !caseFile.MatchString(f) {
			continue
		}
		if was[f] {
			touched = append(touched, f)
		} else if _, ok := e.Repo.Show(e.Head, f); ok {
			fresh = append(fresh, f)
		}
	}
	return
}

// retired says whether someone has written down that a case no longer applies.
func retired(b []byte) bool {
	var c struct{ Retired any }
	json.Unmarshal(b, &c)
	return c.Retired != nil && c.Retired != false
}

const (
	appFile     = ".exhibit/app.json"
	lookRoundID = "look-round"
	proveFix    = "Write a case for it with Exhibit's prove-fix skill in Claude Code. It runs on the old and new versions, and is kept so that this stays right."
)

// shared is what every case may leave to app.json.
var shared = []string{"setup", "link", "serve", "redact", "browsers", "sweep"}

// near finds the app.json that a case in this folder uses: its own project's, or one above it.
func (e *evidence) near(sha, dir string) (map[string]any, error) {
	for ; ; dir = path.Dir(dir) {
		if b, ok := e.Repo.Show(sha, path.Join(dir, appFile)); ok {
			var a map[string]any
			if err := json.Unmarshal(b, &a); err != nil {
				return nil, fmt.Errorf("%s is not valid JSON: %w", path.Join(dir, appFile), err)
			}
			return a, nil
		}
		if dir == "." || dir == "/" {
			return nil, nil
		}
	}
}

// app is how to start the app, from app.json or else from a case that does.
func (e *evidence) app(kept []string) map[string]any {
	from := func(c map[string]any) map[string]any {
		if c["serve"] == nil || c["sweep"] == false {
			return nil
		}
		a := map[string]any{}
		for _, k := range shared {
			if c[k] != nil {
				a[k] = c[k]
			}
		}
		return a
	}
	if a, _ := e.near(e.Head, "."); a != nil {
		return from(a)
	}
	for _, f := range kept {
		var c map[string]any
		if b, _ := e.Repo.Show(e.Base, f); json.Unmarshal(b, &c) == nil {
			if a := from(c); a != nil {
				return a
			}
		}
	}
	return nil
}

// lookRound opens every page of the app, on the old version and the new.
func (e *evidence) lookRound(c map[string]any) (exhibitRun, string, error) {
	c["id"], c["title"] = lookRoundID, "What this change did to the rest of the app"
	if c["sweep"] == nil {
		c["sweep"] = true
	}
	lasting(c)
	b, err := json.Marshal(c)
	if err != nil {
		return exhibitRun{}, "", err
	}
	return e.prove(lookRoundID+".json", map[string][]byte{lookRoundID + ".json": b}, c, "--runs", "1")
}

// exhibit runs one case on both versions. For an earlier fix, every check
// becomes a guard: it was proven once, and only has to be no worse.
func (e *evidence) exhibit(file, sha string, earlier bool) (r exhibitRun, dir string, err error) {
	// A case can come with scripts, so everything beside it comes along.
	at := path.Dir(file)
	list, err := e.Repo.Git("ls-tree", "-r", "-z", "--name-only", sha, "--", at+"/")
	if err != nil {
		return
	}
	over := map[string][]byte{}
	for _, f := range strings.Split(list, "\x00") {
		if b, ok := e.Repo.Show(sha, f); ok && f != "" {
			over[strings.TrimPrefix(f, at+"/")] = b
		}
	}
	name := path.Base(file)
	var c map[string]any
	if err = json.Unmarshal(over[name], &c); err != nil {
		return r, "", fmt.Errorf("it is not valid JSON: %w", err)
	}
	for _, v := range []string{"before", "after"} {
		if m, _ := c[v].(map[string]any); m["url"] != nil {
			return r, "", fmt.Errorf("it compares two deployed sites, and a check of a pull request must not send requests to those")
		}
		delete(c, v)
	}
	app, err := e.near(sha, at)
	if err != nil {
		return
	}
	for _, k := range shared {
		if c[k] == nil && app[k] != nil {
			c[k] = app[k]
		}
	}
	if !earlier {
		return e.prove(name, over, c)
	}
	lasting(c)
	c["sweep"] = false // the whole app is looked round once, not once for each case
	return e.prove(name, over, c, "--runs", fmt.Sprint(keptRuns))
}

// prove gives a case to Exhibit, with the files that sit beside it.
func (e *evidence) prove(name string, over map[string][]byte, c map[string]any, more ...string) (r exhibitRun, dir string, err error) {
	tmp, err := os.MkdirTemp(filepath.Dir(e.Repo.Dir), "trial-")
	if err != nil {
		return
	}
	defer os.RemoveAll(tmp)
	if err = e.setup(c, tmp); err != nil {
		return
	}
	args := append([]string{"prove", filepath.Join(tmp, name), "--before", e.Base, "--after", e.Head, "--out", filepath.Join(tmp, "out")}, more...)
	if over[name], err = json.Marshal(c); err != nil {
		return
	}
	if err = write(tmp, over); err != nil {
		return
	}
	if e.Shared != nil {
		e.Shared.trial.Lock()
		defer e.Shared.trial.Unlock()
	}
	res, err := run("exhibit", e.Repo.Dir, trialTime, nil, nil, args...)
	if err != nil {
		return
	}
	b, err := os.ReadFile(filepath.Join(tmp, "out", "results.json"))
	if err != nil || json.Unmarshal(b, &r) != nil {
		return r, "", fmt.Errorf("%s", strings.ReplaceAll(strings.TrimSpace(clip(res.Err, 500)), tmp+"/", ""))
	}
	if e.Evidence != "" {
		dir = filepath.Join(e.Evidence, strings.TrimSuffix(name, ".json"))
		os.RemoveAll(dir)
		err = copyDir(filepath.Join(tmp, "out"), dir)
	}
	return r, dir, err
}

func copyDir(from, to string) error {
	return filepath.WalkDir(from, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, p)
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(to, rel), 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(to, rel), b, 0o644)
	})
}

func clip(s string, n int) string {
	if len(s) > n {
		return strings.ToValidUTF8(s[:n], "") + "…"
	}
	return s
}

// lasting turns the proof of a fix into a check that it stays fixed.
func lasting(c map[string]any) {
	delete(c, "runs")
	delete(c, "criteria") // whether each has a check was settled when it was merged
	ks, _ := c["checks"].([]any)
	for i, x := range ks {
		k, ok := x.(map[string]any)
		if !ok {
			continue
		}
		for _, f := range []string{"symptom", "intermittent", "runs", "criterion"} {
			delete(k, f)
		}
		k["role"] = "guard"
		ks[i] = k
	}
	// Exhibit refuses a case that proves nothing, so one check says that this is a re-run.
	c["checks"] = append(ks, map[string]any{"id": "seaworthy-rerun", "title": "This is a re-run", "role": "fix", "kind": "command", "runs": 1,
		"run": `[ "${EXHIBIT_VERSION_DIR##*/}" = after ]`, "symptom": []any{map[string]any{"that": "exit", "is": 1}}, "expect": []any{map[string]any{"that": "exit", "is": 0}}})
}

// setup gives both versions their packages the way every other check gets them.
func (e *evidence) setup(c map[string]any, tmp string) error {
	links, _ := c["link"].([]any)
	var rest []any
	for _, l := range links {
		if l != "node_modules" {
			rest = append(rest, l)
		}
	}
	own, _ := c["setup"].(string)
	if own != "" && len(links) == len(rest) { // it installs for itself
		return nil
	}
	if delete(c, "link"); len(rest) > 0 {
		c["link"] = rest
	}
	if Self == nil {
		return nil
	}
	b, err := json.Marshal(Borrow{e.Modules, e.Policy.Prepare, e.Policy.Minutes, e.Policy.Auto})
	if err != nil {
		return err
	}
	f := filepath.Join(tmp, "seaworthy-setup.json")
	if err := os.WriteFile(f, b, 0o600); err != nil {
		return err
	}
	c["setup"] = "'" + strings.ReplaceAll(Self(), "'", `'\''`) + "' prepare '" + f + "'"
	if own != "" {
		c["setup"] = c["setup"].(string) + " && " + own
	}
	return nil
}

// Self is the path of this program, for a step that another tool runs.
var Self func() string

// Borrow is what `seaworthy prepare` needs to know.
type Borrow struct {
	Modules string
	Prepare []string
	Minutes int
	Auto    bool
}

// settle turns one run into findings, and says it in a few words.
func (e *evidence) settle(out *model.Check, r exhibitRun, earlier bool, file string, screen, server *bool) string {
	good, guards, reruns := 0, 0, 0
	var lost *model.Finding
	answered := map[string]bool{}
	for _, x := range r.Results {
		if x.Check.ID == "seaworthy-rerun" {
			reruns++
			continue
		}
		if x.Verdict.OK && x.Check.Kind == "command" {
			e.commands += x.Check.Run + "\n"
		}
		for _, c := range x.Check.Covers {
			answered[c] = true
		}
		if screen != nil && x.Check.Kind == "page" {
			*screen, *server = true, true // the page was served by the real thing
		} else if server != nil && (x.Check.Kind == "http" || x.Check.Server) {
			*server = true
		}
		v := x.Verdict
		if v.OK {
			if x.Check.Role == "fix" {
				good++
				if e.tried == nil {
					e.tried = map[string]bool{}
				}
				if x.Check.Criterion != "" {
					e.tried[x.Check.Criterion] = true
				}
			} else {
				guards++
			}
			if v.Gap && !earlier {
				out.Findings = append(out.Findings, model.Finding{Rule: "already-broken", Level: model.Warn, File: file, Title: "Wrong before this change and still wrong: " + x.Check.Title, Detail: v.Why})
			}
			continue
		}
		f := model.Finding{Rule: "trial-" + strings.ReplaceAll(v.Status, " ", "-"), Level: model.Open, File: file, Title: x.Check.Title + ": " + v.Status, Detail: v.Why}
		switch v.Status {
		case "not fixed", "got worse", "broken", "looks different":
			f.Level = model.Block
			f.Fix = "The evidence shows both versions side by side."
		case "not reproduced", "wrong reason":
			f.Fix = "Make the case fail on the old code for the reason it gives. Until then it proves nothing."
		}
		if earlier {
			f.Detail = x.Check.Title + ": " + lower(v.Why)
			if lost == nil {
				lost = &f
			} else {
				if lost.Detail += " " + f.Detail; f.Level == model.Block {
					lost.Level = model.Block
				}
			}
			continue
		}
		out.Findings = append(out.Findings, f)
	}
	if earlier {
		if lost != nil {
			lost.Rule, lost.Title = "earlier-fix", "An earlier fix no longer holds: "+r.Case.Title
			lost.Fix = "Keep it fixed. If it is meant to change, change its case in the same pull request, and say why."
			if lost.Level == model.Open {
				lost.Title, lost.Fix = "Cannot tell whether an earlier fix still holds: "+r.Case.Title, ""
			}
			out.Findings = append(out.Findings, *lost)
		}
		return ""
	}
	var open []edge
	for _, q := range r.Edges {
		if q.Risk == "high" && !answered[q.ID] {
			open = append(open, q)
		}
	}
	if len(open) > 0 && r.Case.ID == lookRoundID {
		*server = true // said here, so not again
		at, _, _ := strings.Cut(open[0].Where, ":")
		out.Findings = append(out.Findings, model.Finding{Rule: "not-tried", Level: model.Warn, File: at, Title: plural(len(open), "risky question") + " about this that nobody has answered",
			Detail: questions(open), Fix: proveFix})
	} else if len(open) > 0 {
		out.Findings = append(out.Findings, model.Finding{Rule: "unanswered", Level: model.Warn, File: file, Title: "Its case leaves " + plural(len(open), "risky question") + " unanswered",
			Detail: questions(open), Fix: "Add a check for each, or list it under notTested with the reason."})
	}
	for _, n := range r.Case.NotTested {
		out.Blind = append(out.Blind, n.What+": "+n.Why)
	}
	about := around(out, r, file, screen)
	bad := len(r.Results) - good - guards - reruns
	switch {
	case bad+good+guards == 0:
		return about
	case bad > 0:
		return with(fmt.Sprintf("%d of %s did not hold up", bad, plural(len(r.Results)-reruns, "check")), about)
	case guards == 0:
		return with(plural(good, "check")+" wrong on the old code and right on the new", about)
	}
	return with(fmt.Sprintf("%s wrong on the old code and right on the new, %s no worse", plural(good, "check"), plural(guards, "other")), about)
}

func with(a, b string) string {
	if b == "" {
		return a
	}
	return a + "; " + b
}

// around reports what went wrong on pages that no check was about. Problems
// that were there before are not this change's fault, so they are left out.
func around(out *model.Check, r exhibitRun, file string, screen *bool) string {
	if r.Sweep == nil {
		return ""
	}
	bad := 0
	add := func(lv model.Level, list []string) {
		for _, b := range list {
			if strings.HasPrefix(b, "New problem on ") {
				bad++
				out.Findings = append(out.Findings, model.Finding{Rule: "new-problem", Level: lv, File: file, Title: strings.TrimSuffix(b, "."), Detail: "The old version does not have it. Every page was opened on both, on a phone and a desktop."})
			}
		}
	}
	add(model.Block, r.Conclusion.Blockers)
	add(model.Warn, r.Conclusion.Gaps)
	opened, moved, meant := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, p := range r.Sweep.Plan.Meant {
		meant[p] = true
	}
	for _, v := range r.Sweep.Views {
		up := true
		for _, p := range v.Problems {
			up = up && (p.Kind != "page" || p.When == "gone")
		}
		if up {
			opened[v.Path] = true
		}
		if v.Changed > 0 && !meant[v.Path] {
			moved[v.Path] = true
		}
	}
	if len(opened) == 0 {
		return ""
	}
	if screen != nil {
		*screen = true
	}
	if r.Sweep.Left > 0 {
		out.Blind = append(out.Blind, plural(r.Sweep.Left, "more page")+" of the app")
	}
	s := plural(len(opened), "page") + " opened on the old and new versions"
	if len(moved) > 0 {
		var ps []string
		for p := range moved {
			ps = append(ps, p)
		}
		sort.Strings(ps)
		out.Blind = append(out.Blind, "Whether "+strings.Join(ps, ", ")+" was meant to look different. The pictures are with the evidence")
		s += fmt.Sprintf(", %d looking different", len(moved))
	}
	if bad == 0 {
		return s + ", nothing broken"
	}
	return s + ", " + plural(bad, "new problem")
}

func questions(es []edge) string {
	var s []string
	for i, q := range es {
		if i == 3 {
			s = append(s, fmt.Sprintf("And %d more.", len(es)-i))
			break
		}
		s = append(s, q.Where+": "+q.Ask)
	}
	return strings.Join(s, " ")
}

// owed says what a change of this kind has not shown. On a server it speaks up
// only when there is a definite question to answer, not for every edit.
func (e *evidence) owed(k kind.Kind, screen, server bool) (model.Finding, bool) {
	var es []edge
	if server {
		ran, err := run("exhibit", e.Repo.Dir, time.Minute, nil, &es, "edges", "--before", e.Base, "--after", e.Head, "--json")
		if err != nil || ran.Code != 0 {
			es = nil
			if !screen {
				return model.Finding{Rule: "not-tried", Level: model.Warn, Title: "Nobody has tried this running", Detail: "It changes " + k.Say() + ". What could go wrong could not be listed.", Fix: proveFix}, true
			}
		}
	}
	var high []edge
	for _, q := range es {
		if q.Risk == "high" {
			high = append(high, q)
		}
	}
	if !screen && len(high) == 0 {
		return model.Finding{}, false
	}
	f := model.Finding{Rule: "not-tried", Level: model.Warn, Title: "This is a " + k.Name() + " change and nobody has tried it running",
		Fix: proveFix}
	var d []string
	if screen {
		fs := append([]string(nil), k.Files[kind.Screen]...)
		sort.Strings(fs)
		f.File = fs[0]
		d = append(d, "What people see changed, in "+strings.Join(fs[:min(3, len(fs))], ", ")+".")
	}
	if len(high) > 0 {
		d = append(d, questions(high))
	}
	f.Detail = strings.Join(d, " ")
	return f, true
}

// brought reads a run someone made on their own machine: Exhibit's evidence, or
// notes someone wrote up after exploring by hand.
func (e *evidence) brought() (*exhibitRun, []model.Finding, error) {
	if _, err := os.Stat(filepath.Join(e.QA, "results.json")); err != nil {
		fs, err := explored(e.QA)
		return nil, fs, err
	}
	// Evidence from elsewhere counts only if it is about these two versions and nobody has edited it.
	res, err := run("exhibit", e.Repo.Dir, time.Minute, nil, nil, "verify", e.QA)
	if err != nil {
		return nil, nil, err
	}
	if res.Code != 0 {
		return nil, nil, fmt.Errorf("it does not check out: %s", strings.Join(strings.Fields(clip(res.Out, 400)), " "))
	}
	var r exhibitRun
	b, err := os.ReadFile(filepath.Join(e.QA, "results.json"))
	if err == nil {
		err = json.Unmarshal(b, &r)
	}
	if err != nil {
		return nil, nil, err
	}
	if r.Versions.After.Commit != e.Head {
		return nil, nil, fmt.Errorf("it is about commit %s, not this one", clip(r.Versions.After.Commit, 7))
	}
	return &r, nil, nil
}

var (
	qaHead   = regexp.MustCompile(`(?m)^### (F-\w+):\s*(.+)$`)
	qaStatus = regexp.MustCompile(`Status:\s*(FAIL|SUSPICIOUS|SPEC-GAP|BLOCKED)`)
	qaSev    = regexp.MustCompile(`(?i)Severity[^:\n]*:\s*(S[1-4])`)
)

// explored reads what an exploratory run found.
func explored(p string) (out []model.Finding, err error) {
	if st, err := os.Stat(p); err == nil && st.IsDir() {
		p = filepath.Join(p, "findings.md")
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	s := string(b)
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
		out = append(out, model.Finding{Rule: s[m[2]:m[3]], Level: lv, Title: strings.TrimSpace(s[m[4]:m[5]]), Detail: "Found by using it. " + strings.TrimSpace(status+" "+sev) + "."})
	}
	return out, nil
}

// nowhere says whether the look at the home page got nothing but a 404, on
// the old version as well as the new. That says nothing about the change.
func nowhere(fs []model.Finding) bool {
	lost, same := 0, false
	for _, f := range fs {
		switch {
		case strings.HasPrefix(f.Title, "**Home page") && strings.Contains(f.Title, "**: 404 from "):
			lost++
		case strings.Contains(f.Title, "none of the screens checked look different"):
			same = true
		default:
			return false
		}
	}
	return lost > 0 && same
}

func seen(p *proof) bool {
	if p != nil {
		for _, g := range p.Gates {
			if belongs(g.ID) == "trial" && g.Status == "pass" {
				return true
			}
		}
	}
	return false
}
