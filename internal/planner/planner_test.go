// SPDX-License-Identifier: MIT

package planner

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/criteria"
	"github.com/20041540MichaelKelly/seaworthy/internal/memo"
	"github.com/20041540MichaelKelly/seaworthy/internal/model"
	"github.com/20041540MichaelKelly/seaworthy/internal/policy"
	"github.com/20041540MichaelKelly/seaworthy/internal/vuln"
)

// The tools are replaced by small scripts, so these tests cover Seaworthy's
// own decisions, not the tools themselves.
type repo struct {
	t    *testing.T
	dir  string
	tick int
}

func newRepo(t *testing.T, pol string) *repo {
	r := &repo{t: t, dir: t.TempDir()}
	r.git("init", "-q", "-b", "main")
	r.write("seaworthy.json", pol)
	r.write("run.sh", "exit 0\n")
	r.commit("start")
	bin := t.TempDir()
	stub := func(env, body string) {
		p := filepath.Join(bin, env)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("SEAWORTHY_"+env, p)
	}
	// Blocks when the tree holds a file called bad.
	stub("CUSTOMS", `if [ -e bad ]; then echo '{"findings":[{"rule":"CUS102","severity":"block","file":"bad","line":1,"title":"made-up package"}]}'; exit 1; fi
echo '{"findings":[]}'`)
	stub("WATERTIGHT", `while [ $# -gt 0 ]; do [ "$1" = --out ] && out=$2; shift; done
echo '{"verdict":"pass","gates":[{"id":"tests","title":"Tests","status":"pass","summary":"ok"}]}' > "$out/report.json"`)
	// Any two branches whose names share a first letter conflict.
	stub("CLASH", `while [ "${1#-}" != "$1" ]; do shift 2; done
echo '{"pairs":['; sep=
while [ $# -gt 1 ]; do a=$1; shift; for b in "$@"; do s=independent
[ "$(printf %.1s "$a")" = "$(printf %.1s "$b")" ] && s=test-conflict
printf '%s{"left":"%s","right":"%s","status":"%s","findings":[]}' "$sep" "$a" "$b" $s; sep=,; done; done; echo ']}'`)
	return r
}

func (r *repo) git(a ...string) string {
	r.t.Helper()
	c := exec.Command("git", append([]string{"-C", r.dir, "-c", "user.name=T", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, a...)...)
	at := time.Date(2026, 1, 1, r.tick, 0, 0, 0, time.UTC).Format(time.RFC3339)
	c.Env = append(os.Environ(), "GIT_AUTHOR_DATE="+at, "GIT_COMMITTER_DATE="+at)
	b, err := c.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %s", a, b)
	}
	return strings.TrimSpace(string(b))
}

func (r *repo) write(p, s string) {
	p = filepath.Join(r.dir, p)
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *repo) commit(m string) { r.tick++; r.git("add", "-A"); r.git("commit", "-qm", m) }

func (r *repo) branch(from, name string, files ...string) {
	r.git("checkout", "-q", from)
	r.git("checkout", "-qb", name)
	for _, f := range files {
		r.write(f, "x\n")
	}
	r.commit(name)
	r.git("checkout", "-q", "main")
}

func (r *repo) plan(edit ...func(*Options)) *model.Plan {
	r.t.Helper()
	o := Options{Dir: r.dir, Base: "main", Workers: 2, Name: "x"}
	for _, e := range edit {
		e(&o)
	}
	s, done, err := Open(o)
	if err != nil {
		r.t.Fatal(err)
	}
	defer done()
	p, err := s.Plan()
	if err != nil {
		r.t.Fatal(err)
	}
	return p
}

func (r *repo) expect(p *model.Plan, name string, place model.Place, reason string) {
	r.t.Helper()
	s := p.Slot(name)
	if s == nil || s.Place != place || !strings.Contains(s.Reason+" "+s.WaitFor, reason) {
		r.t.Errorf("%s: got %+v, want %s because of %q", name, s, place, reason)
	}
}

const basic = `{"verify":["sh run.sh"]}`

func TestPlan(t *testing.T) {
	r := newRepo(t, basic)
	r.branch("main", "a1", "a1.txt")
	r.branch("main", "a2", "a2.txt")
	r.branch("main", "b1", "bad")
	r.branch("b1", "c1", "c1.txt") // stacked on the blocked one
	r.branch("main", "d1", "d1.txt")
	r.branch("d1", "e1", "e1.txt") // stacked on a good one
	before := r.git("for-each-ref") + r.git("worktree", "list") + r.git("status", "--porcelain")
	p := r.plan()
	r.expect(p, "a1", model.Merge, "")
	r.expect(p, "a2", model.Hold, "a1")
	r.expect(p, "b1", model.Fix, "made-up package")
	r.expect(p, "d1", model.Merge, "")
	r.expect(p, "e1", model.Merge, "")
	if p.Slot("c1").Place == model.Merge {
		t.Error("a branch built on a blocked one was cleared")
	}
	if !p.Verified || p.Slot("d1").Order > p.Slot("e1").Order {
		t.Errorf("verified %v, slots %+v", p.Verified, p.Slots)
	}
	if after := r.git("for-each-ref") + r.git("worktree", "list") + r.git("status", "--porcelain"); after != before {
		t.Errorf("the repository was touched:\n%s\n%s", before, after)
	}
}

// Judging in parallel once made git trip over its own worktree list.
func TestJudgingInParallelIsSteady(t *testing.T) {
	r := newRepo(t, basic)
	stub := filepath.Join(t.TempDir(), "w") // adds worktrees of its own, as Watertight does
	os.WriteFile(stub, []byte(`#!/bin/sh
while [ $# -gt 0 ]; do [ "$1" = --out ] && out=$2; shift; done
for i in 1 2 3; do git worktree add -q --detach "$out/w$i" HEAD || exit 3; git worktree remove --force "$out/w$i" || exit 3; done
echo '{"verdict":"pass","gates":[]}' > "$out/report.json"`), 0o755)
	t.Setenv("SEAWORTHY_WATERTIGHT", stub)
	for i := 0; i < 16; i++ {
		b := string(rune('a' + i))
		r.branch("main", b, b+".txt")
	}
	p := r.plan(func(o *Options) { o.Workers = 16 })
	if n := len(p.In(model.Merge)); n != 16 {
		for i := range p.PRs {
			if !p.PRs[i].Ready() {
				t.Log(p.PRs[i].Name, p.PRs[i].Checks)
			}
		}
		t.Errorf("%d of 16 judged ready", n)
	}
}

func TestThreeThatOnlyBreakTogether(t *testing.T) {
	r := newRepo(t, basic)
	r.write("run.sh", "[ $(ls *.txt 2>/dev/null | wc -l) -lt 3 ]\n")
	r.commit("limit")
	for _, b := range []string{"a", "b", "c"} {
		r.branch("main", b, b+".txt")
	}
	p := r.plan()
	r.expect(p, "a", model.Merge, "")
	r.expect(p, "b", model.Merge, "")
	r.expect(p, "c", model.Hold, "once the ones before it are in")
}

func TestDroppedOneFreesAnother(t *testing.T) {
	r := newRepo(t, basic)
	r.write("run.sh", "[ ! -e m1.txt ]\n") // m1 breaks the tests on its own
	r.commit("rule")
	r.branch("main", "m1", "m1.txt")
	r.branch("main", "m2", "m2.txt")
	p := r.plan()
	r.expect(p, "m1", model.Hold, "fails")
	r.expect(p, "m2", model.Merge, "")
}

func TestMergeConflictInGitIsHeld(t *testing.T) {
	r := newRepo(t, basic)
	r.branch("main", "a", "same")
	r.git("checkout", "-q", "main")
	r.git("checkout", "-qb", "b")
	r.write("same", "different\n")
	r.commit("b")
	r.git("checkout", "-q", "main")
	p := r.plan()
	r.expect(p, "b", model.Hold, "git cannot merge it")
}

func TestAConflictWithTheBaseComesBeforeTheTests(t *testing.T) {
	r := newRepo(t, basic)
	r.write("notes.md", "one\n")
	r.commit("notes")
	r.branch("main", "late", "notes.md")
	r.write("notes.md", "two\n")
	r.commit("main moves on")
	r.branch("main", "fine", "other.md")
	r.branch("late", "on-late", "more.md")
	p := r.plan()
	r.expect(p, "on-late", model.Hold, "late") // the conflict came with what it is built on
	r.expect(p, "late", model.Fix, "Conflicts with the base branch in notes.md")
	r.expect(p, "fine", model.Merge, "")
	if p.PR("late").Check("tests") != nil {
		t.Error("its tests were run, though settling the conflict changes the code")
	}
	if p.PR("fine").Check("tests") == nil {
		t.Error("the other one was not tested")
	}
}

func TestNothingIsClaimedWhenAToolIsMissing(t *testing.T) {
	r := newRepo(t, basic)
	r.branch("main", "a", "a.txt")
	r.branch("main", "b", "b.txt")
	t.Run("tests", func(t *testing.T) {
		t.Setenv("SEAWORTHY_WATERTIGHT", "/nowhere")
		p := r.plan()
		if p.PR("a").Verdict != model.Unknown || len(p.In(model.Merge)) != 0 {
			t.Errorf("missing tool counted as a pass: %+v", p.Slots)
		}
	})
	t.Run("together", func(t *testing.T) {
		t.Setenv("SEAWORTHY_CLASH", "/nowhere")
		if p := r.plan(); len(p.In(model.Merge)) != 0 || len(p.Notes) == 0 {
			t.Errorf("uncompared branches cleared: %+v", p.Slots)
		}
	})
}

func TestFailingBaseProvesNothing(t *testing.T) {
	r := newRepo(t, basic)
	r.write("run.sh", "exit 1\n")
	r.commit("broken")
	r.branch("main", "a", "a.txt")
	p := r.plan()
	r.expect(p, "a", model.Hold, "main is already failing")
	if p.Verified {
		t.Error("claimed to be verified")
	}
}

func TestPolicyComesFromTheBase(t *testing.T) {
	r := newRepo(t, basic)
	r.git("checkout", "-qb", "sneaky")
	r.write("seaworthy.json", `{"checks":{"security":"off"}}`)
	r.write("bad", "x")
	r.commit("sneaky")
	r.git("checkout", "-q", "main")
	p := r.plan()
	r.expect(p, "sneaky", model.Fix, "edits the rules")
	if n := len(p.PR("sneaky").Problems(model.Block)); n != 2 {
		t.Errorf("%d blocking problems, want 2: security must still be checked", n)
	}
}

func TestEarlierResults(t *testing.T) {
	r := newRepo(t, basic)
	r.branch("main", "a", "bad")
	sha, dir := r.git("rev-parse", "a"), t.TempDir()
	pol, _ := policy.Parse([]byte(basic))
	at := time.Now().UTC().Format(time.RFC3339)
	save := func(head, hash, status string) {
		b := `{"schema":2,"policy":"` + hash + `","at":"` + at + `","pr":{"head":"` + head + `","verdict":"pass","checks":[{"name":"security","mode":"block","status":"` + status + `"}]}}`
		os.WriteFile(filepath.Join(dir, sha+".json"), []byte(b), 0o644)
	}
	use := func(o *Options) { o.Results = dir }
	save(sha, pol.Hash(), "pass")
	r.expect(r.plan(use), "a", model.Merge, "")
	save(sha, "other", "pass") // judged under another policy
	r.expect(r.plan(use), "a", model.Fix, "made-up")
	save(strings.Repeat("0", 40), pol.Hash(), "pass") // some other commit
	r.expect(r.plan(use), "a", model.Fix, "made-up")
	save(sha, pol.Hash(), "block") // its own verdict is ignored
	if p := r.plan(use); p.Slot("a").Place != model.Fix {
		t.Error("trusted the stored verdict over the checks")
	}
	at = time.Now().Add(-25 * time.Hour).UTC().Format(time.RFC3339)
	save(sha, pol.Hash(), "pass") // vulnerabilities are published every day
	r.expect(r.plan(use), "a", model.Fix, "made-up")
}

func TestCriteriaAcrossPullRequests(t *testing.T) {
	r := newRepo(t, `{"tickets":{"projects":["ADS"]},"results":{"run":"sh report.sh"},"verify":["sh run.sh"]}`)
	// A criterion's test passes when a file of that name exists; ADS-9.1 is the
	// promise that there are never more than two of them.
	r.write("report.sh", `echo '<testsuites>'
for f in ADS*.txt; do [ -e "$f" ] && echo "<testcase name=\"[${f%.txt}] thing works\"/>"; done
[ $(ls ADS*.txt 2>/dev/null | wc -l) -le 2 ] && echo '<testcase name="[ADS-9.1] never more than two"/>' || echo '<testcase name="[ADS-9.1] never more than two"><failure/></testcase>'
echo '</testsuites>'
`)
	r.write("run.sh", "[ $(ls ADS*.txt 2>/dev/null | wc -l) -le 2 ]\n")
	r.commit("runner")
	r.branch("main", "a/ADS-1.1", "ADS-1.1.txt")
	r.branch("main", "b/ADS-1.2", "ADS-1.2.txt")
	r.branch("main", "c/ADS-2", "ADS-2.1.txt")
	r.branch("main", "d/ADS-1.1", "ADS-1.1.txt", "d.txt")
	book := func(extra string) criteria.Book {
		b, err := criteria.File{Tickets: []criteria.FileTicket{{Key: "ADS-1", Criteria: []string{"first thing", "second thing", "third thing"}}, {Key: "ADS-2", Criteria: []string{"other thing" + extra}}}}.Book()
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	with := func(extra string) func(*Options) { return func(o *Options) { o.Tickets = book(extra) } }
	p := r.plan(with(""))
	r.expect(p, "c/ADS-2", model.Hold, "ADS-9.1 stops being true: never more than two")
	if len(p.Conflicts) == 0 || p.Conflicts[len(p.Conflicts)-1].Kind != "same-criterion" {
		t.Errorf("two claims on ADS-1.1 went unnoticed: %+v", p.Conflicts)
	}
	if len(p.Tickets) != 2 || len(p.Tickets[0].Lines) != 3 {
		t.Fatalf("%+v", p.Tickets)
	}
	for i, want := range []string{"can merge now", "can merge now", "no open pull request"} {
		if l := p.Tickets[0].Lines[i]; !strings.Contains(l.State, want) || l.Done != (i < 2) {
			t.Errorf("%s: %+v", want, l)
		}
	}
	// A stored result stops counting once someone edits the ticket.
	dir := t.TempDir()
	pr := *p.PR("c/ADS-2")
	b, _ := json.Marshal(model.Report{Schema: 2, At: time.Now(), Policy: p.Policy, PR: pr})
	os.WriteFile(filepath.Join(dir, pr.Head+".json"), b, 0o644)
	for extra, reused := range map[string]bool{"": true, ", within 5 minutes": false} {
		s, done, err := Open(Options{Dir: r.dir, Base: "main", Results: dir, Tickets: book(extra)})
		if err != nil {
			t.Fatal(err)
		}
		q := model.PR{Name: pr.Name}
		if err := s.Describe(&q); err != nil {
			t.Fatal(err)
		}
		if got := s.earlier(&q); got != reused {
			t.Errorf("ticket%s: reused %v, want %v", extra, got, reused)
		}
		done()
	}
}

func TestCredentialsNeverReachPullRequestCode(t *testing.T) {
	r := newRepo(t, basic)
	t.Setenv("GITHUB_TOKEN", "abc")
	t.Setenv("MY_API_KEY", "abc")
	r.write("run.sh", `[ -z "$GITHUB_TOKEN$MY_API_KEY" ]`+"\n")
	r.commit("look")
	r.branch("main", "a", "a.txt")
	r.expect(r.plan(), "a", model.Merge, "")
}

func TestAskedToGoFirst(t *testing.T) {
	r := newRepo(t, basic)
	r.branch("main", "a1", "1.txt")
	r.branch("main", "a2", "2.txt")
	p := r.plan(func(o *Options) { o.First = []string{"a2"} })
	r.expect(p, "a2", model.Merge, "")
	r.expect(p, "a1", model.Hold, "a2")
}

type cure struct{}

func (cure) Lookup(ps []vuln.Package) (out []vuln.Hit, err error) {
	for _, p := range ps {
		if p.Name == "old" {
			out = append(out, vuln.Hit{Package: p, ID: "CVE-1", Severity: "critical"})
		}
	}
	return
}

func TestASecurityFixGoesFirst(t *testing.T) {
	r := newRepo(t, basic)
	r.write("requirements.txt", "old==1.0\n")
	r.commit("pin")
	r.branch("main", "a1", "1.txt")
	r.git("checkout", "-qb", "a2")
	r.write("requirements.txt", "new==1.0\n")
	r.commit("a2")
	r.git("checkout", "-q", "main")
	p := r.plan(func(o *Options) { o.Known = cure{} })
	r.expect(p, "a2", model.Merge, "")
	r.expect(p, "a1", model.Hold, "a2")
}

func TestOnlyWhatMovedIsJudgedAgain(t *testing.T) {
	r := newRepo(t, basic)
	r.branch("main", "a", "a.txt")
	r.branch("main", "b", "b.txt")
	m := memo.At(t.TempDir(), "m")
	keep := func(o *Options) { o.Memo = m }
	again := func(p *model.Plan) (out string) {
		for _, x := range p.PRs {
			if x.Again {
				out += x.Name
			}
		}
		return
	}
	first := r.plan(keep)
	if s := again(first); s != "" {
		t.Errorf("first time, and %s came from somewhere", s)
	}
	p := r.plan(keep)
	if s := again(p); s != "ab" || !strings.Contains(strings.Join(p.Notes, " "), "2 of 2 had not changed") {
		t.Errorf("nothing moved, but only %q was reused: %v", s, p.Notes)
	}
	for _, n := range []string{"a", "b"} {
		r.expect(p, n, model.Merge, "")
	}
	r.git("checkout", "-q", "b")
	r.write("bad", "x")
	r.commit("b goes bad")
	r.git("checkout", "-q", "main")
	p = r.plan(keep)
	if s := again(p); s != "a" {
		t.Errorf("b moved, and %q was reused", s)
	}
	r.expect(p, "b", model.Fix, "made-up")
}

// Two copies of a suite can want the same port. One that fails while others
// run is asked again on its own before it counts.
func TestAFailureInACrowdIsCheckedAlone(t *testing.T) {
	r := newRepo(t, basic)
	n := filepath.Join(t.TempDir(), "n")
	p := filepath.Join(t.TempDir(), "w")
	os.WriteFile(p, []byte(`#!/bin/sh
while [ $# -gt 0 ]; do [ "$1" = --out ] && out=$2; [ "$1" = --head ] && h=$2; shift; done
echo x >> "`+n+`-$h"
if [ $(wc -l < "`+n+`-$h") = 1 ]; then echo '{"verdict":"fail","gates":[{"id":"tests","title":"Tests","status":"fail","summary":"1 problem","failures":[{"what":"port in use"}]}]}' > "$out/report.json"
else echo '{"verdict":"pass","gates":[{"id":"tests","title":"Tests","status":"pass","summary":"ok"}]}' > "$out/report.json"; fi
`), 0o755)
	t.Setenv("SEAWORTHY_WATERTIGHT", p)
	r.branch("main", "a", "a.txt")
	r.expect(r.plan(), "a", model.Merge, "")
	os.RemoveAll(filepath.Dir(n))
	os.MkdirAll(filepath.Dir(n), 0o755)
	r.expect(r.plan(func(o *Options) { o.Workers = 1 }), "a", model.Fix, "port in use") // it was alone already
}
