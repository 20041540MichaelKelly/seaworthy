// SPDX-License-Identifier: MIT

package checks

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/criteria"
	"github.com/20041540MichaelKelly/seaworthy/internal/memo"
	"github.com/20041540MichaelKelly/seaworthy/internal/model"
	"github.com/20041540MichaelKelly/seaworthy/internal/policy"
)

// counting replaces Watertight with one that counts its runs, and answers v.
func counting(t *testing.T, v string) func() int {
	f := filepath.Join(t.TempDir(), "runs")
	stub(t, "WATERTIGHT", `echo x >> '`+f+`'; while [ $# -gt 0 ]; do [ "$1" = --out ] && out=$2; shift; done; echo '`+v+`' > "$out/report.json"`)
	return func() int { b, _ := os.ReadFile(f); return strings.Count(string(b), "x") }
}

const fine = `{"verdict":"pass","gates":[{"id":"tests","title":"Tests","status":"pass","summary":"ok"}]}`

func TestWhatHasNotChangedIsNotRunAgain(t *testing.T) {
	stub(t, "CUSTOMS", `echo '{"findings":[]}'`)
	runs := counting(t, fine)
	r, sha := history(t, map[string]string{"a.txt": "1"}, map[string]string{"a.txt": "2"}, map[string]string{"a.txt": "3"})
	pol := policy.Default()
	pol.Detect(func(string) ([]byte, bool) { return nil, false }) // from here on its hash does not follow what was detected
	c := Context{Repo: r, Base: sha[0], Head: sha[1], Policy: pol, Now: time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC), Known: list{}, Memo: memo.At(t.TempDir(), "m")}
	first, again := Again(c)
	if again || runs() != 1 {
		t.Fatalf("again %v after %d runs", again, runs())
	}
	second, again := Again(c)
	if !again || runs() != 1 {
		t.Fatalf("again %v after %d runs", again, runs())
	}
	for i := range first {
		first[i].Seconds, second[i].Seconds = 0, 0
	}
	if a, b := fmt.Sprintf("%+v", first), fmt.Sprintf("%+v", second); a != b {
		t.Errorf("a different answer:\n%s\n%s", a, b)
	}
	// Anything an answer depends on makes it a new question.
	n := runs()
	for what, change := range map[string]func(*Context){
		"another commit":  func(c *Context) { c.Head = sha[2] },
		"another base":    func(c *Context) { c.Base = sha[1]; c.Head = sha[2] },
		"another policy":  func(c *Context) { p := policy.Default(); p.Minutes = 7; c.Policy = p },
		"another command": func(c *Context) { p := *c.Policy; p.Verify = []string{"make test"}; c.Policy = &p },
		"another day":     func(c *Context) { c.Now = c.Now.Add(24 * time.Hour) },
		"another ticket":  func(c *Context) { c.Tickets = criteria.Book{"X-1": {Key: "X-1"}} },
		"new packages":    func(c *Context) { c.Modules = t.TempDir() },
		"a run by hand":   func(c *Context) { c.QA = t.TempDir() },
		"--fresh":         func(c *Context) { c.Memo = c.Memo.Fresh() },
	} {
		x := c
		change(&x)
		if _, again := Again(x); again || runs() != n+1 {
			t.Errorf("%s: an old answer was used", what)
		}
		n = runs()
	}
}

func TestSecurityIsAlwaysAskedAgain(t *testing.T) {
	stub(t, "CUSTOMS", `echo '{"findings":[]}'`)
	runs := counting(t, fine)
	r, sha := history(t, map[string]string{"a.txt": "1"}, map[string]string{"a.txt": "2"})
	c := Context{Repo: r, Base: sha[0], Head: sha[1], Policy: policy.Default(), Now: time.Now(), Known: list{}, Memo: memo.At(t.TempDir(), "m")}
	Again(c)
	// Between two looks at the same commit, one of its packages is found to be malware.
	stub(t, "CUSTOMS", `echo '{"findings":[{"rule":"CUS204","severity":"block","title":"malware"}]}'; exit 1`)
	cs, again := Again(c)
	if again || runs() != 1 {
		t.Errorf("again %v, %d runs: its code was run, or old answers stood beside a new danger", again, runs())
	}
	for _, x := range cs {
		if x.Name == "security" && x.Status != model.Blocked || x.Name == "tests" && x.Status != model.Unknown {
			t.Errorf("%s: %s %s", x.Name, x.Status, x.Summary)
		}
	}
}

func TestWhatCouldNotBeSettledIsTriedAgain(t *testing.T) {
	stub(t, "CUSTOMS", `echo '{"findings":[]}'`)
	runs := counting(t, `{"verdict":"nonsense"}`)
	r, sha := history(t, map[string]string{"a.txt": "1"}, map[string]string{"a.txt": "2"})
	c := Context{Repo: r, Base: sha[0], Head: sha[1], Policy: policy.Default(), Now: time.Now(), Known: list{}, Memo: memo.At(t.TempDir(), "m")}
	Again(c)
	if _, again := Again(c); again || runs() != 2 {
		t.Errorf("again %v after %d runs", again, runs())
	}
}

func TestEvidenceComesBackWithTheAnswer(t *testing.T) {
	onTrial(t, result("fix", "page", "proven", true), "[]")
	m := memo.At(t.TempDir(), "m")
	keep := t.TempDir()
	var c Context
	tryOut(t, map[string]string{"a": "1"}, map[string]string{"public/a.css": "a{}", ".exhibit/cases/pay.json": oneCase}, func(x *Context) { x.Memo, x.Evidence = m, keep; c = *x })
	c.Evidence = t.TempDir() // asked for somewhere else this time
	cs, again := Again(c)
	if !again {
		t.Fatal("run again")
	}
	for _, x := range cs {
		if x.Name != "trial" {
			continue
		}
		if len(x.Evidence) != 1 || !strings.HasPrefix(x.Evidence[0], c.Evidence) {
			t.Fatalf("%v", x.Evidence)
		}
		if _, err := os.Stat(filepath.Join(x.Evidence[0], "report.html")); err != nil {
			t.Error("the page is missing")
		}
	}
}

func TestOnlyPairsThatMovedAreComparedAgain(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	// Compares every pair, or one branch with the rest. ab clash, whoever is watching.
	stub(t, "CLASH", `echo "$*" >> '`+log+`'; focus=
while [ "${1#-}" != "$1" ]; do [ "$1" = -focus ] && focus=$2; [ "$1" = -j ] && j=$2; shift 2; done
echo '{"pairs":['; sep=
while [ $# -gt 1 ]; do a=$1; shift; for b in "$@"; do
[ -n "$focus" ] && [ "$a" != "$focus" ] && [ "$b" != "$focus" ] && continue
s=independent; f='[]'
[ "$a$b" = ab ] && s=test-conflict && f='[{"layer":"tests","severity":"high","where":"t"}]'
[ "$a$b" = cd ] && [ "$j" != 1 ] && s=test-conflict && f='[{"layer":"tests","severity":"high","where":"port in use"}]'
printf '%s{"left":"%s","right":"%s","status":"%s","findings":%s}' "$sep" "$a" "$b" $s "$f"; sep=,; done; done; echo ']}'`)
	r, sha := history(t, map[string]string{"a": "1"}, map[string]string{"a": "2"}, map[string]string{"a": "3"})
	for _, n := range []string{"main2", "a", "b", "c", "d"} {
		r.Branch(n, sha[0])
	}
	r.Branch("a", sha[1])
	m := memo.At(t.TempDir(), "m")
	calls := func() int {
		b, _ := os.ReadFile(log)
		os.Remove(log)
		return strings.Count(string(b), "\n")
	}
	ask := func(at int, m *memo.Store, names ...string) string {
		cs, n, err := Together(r, "main2", names, "", nil, at, m)
		if err != nil {
			t.Fatal(err)
		}
		s := fmt.Sprint(n)
		for _, c := range cs {
			s += " " + c.A + c.B
		}
		return s
	}
	// Side by side, c and d look as if they clash. Alone they do not, so it was the crowd.
	if s := ask(4, m, "a", "b", "c", "d"); s != "6 ab" || calls() != 3 {
		t.Errorf("first: %s", s)
	}
	if s := ask(4, m, "a", "b", "c", "d"); s != "6 ab" || calls() != 0 {
		t.Errorf("nothing moved: %s", s)
	}
	r.Branch("c", sha[2])
	if s, n := ask(1, m, "a", "b", "c", "d"), calls(); s != "6 ab" || n != 1 {
		t.Errorf("c moved: %s in %d", s, n)
	}
	r.Branch("main2", sha[1])
	if s, n := ask(1, m, "a", "b", "c", "d"), calls(); s != "6 ab" || n != 1 {
		t.Errorf("the base moved: %s in %d", s, n)
	}
	if s, n := ask(1, nil, "a", "b"), calls(); s != "1 ab" || n != 1 {
		t.Errorf("nothing kept: %s in %d", s, n)
	}
}
