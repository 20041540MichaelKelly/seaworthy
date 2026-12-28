// SPDX-License-Identifier: MIT

package checks

import (
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/criteria"
	"github.com/20041540MichaelKelly/seaworthy/internal/model"
	"github.com/20041540MichaelKelly/seaworthy/internal/policy"
)

const redTest = `package ads

import "testing"

func TestRedForWeeks(t *testing.T) { t.Fatal("nobody fixed this") }
`

func TestWhatWasAlreadyFailingIsNotBlamedOnTheChange(t *testing.T) {
	quiet(t)
	base := map[string]string{"go.mod": "module ads\n\ngo 1.22\n", "rules.go": rulesGo, "rules_test.go": rulesTest, "red_test.go": redTest}
	x := judge(t, base, map[string]string{"rules.go": strings.Replace(rulesGo, `"house ad"`, `"our ad"`, 1)})["tests"]
	if x.Status != model.Unknown || len(x.Findings) != 1 || x.Findings[0].Rule != "failed-before" || x.Findings[0].Level != model.Warn {
		t.Errorf("an old failure: %s %+v", x.Status, x.Findings)
	}
	if !strings.Contains(x.Summary, "already failing") {
		t.Errorf("the summary does not say why nothing is proven: %s", x.Summary)
	}
	// A red suite is not a place to hide a new failure.
	x = judge(t, base, map[string]string{"rules.go": strings.Replace(rulesGo, `category == "betting")`, `true)`, 1), "rules_test.go": strings.Replace(rulesTest, `MayRun("betting", "sport")`, `MayRun("toys", "children")`, 1)})["tests"]
	if x.Status != model.Blocked || !strings.Contains(got(map[string]model.Check{"tests": x}, "tests"), "test-fails") {
		t.Errorf("a new failure beside an old one: %s %+v", x.Status, x.Findings)
	}
}

func TestADecisionThatNoLongerHoldsComesFirst(t *testing.T) {
	pr := model.PR{Checks: []model.Check{
		{Name: "tests", Mode: "block", Findings: []model.Finding{{Rule: "mutation", Level: model.Block, Title: "c"}, {Rule: "test-fails", Level: model.Block, Title: "b"}}},
		{Name: "tickets", Mode: "block", Findings: []model.Finding{{Rule: "promise-broken", Level: model.Block, Title: "a"}}}}}
	s := ""
	for _, f := range pr.Problems(model.Block) {
		s += f.Title
	}
	if s != "abc" {
		t.Errorf("in the order %s", s)
	}
}

func TestALibraryIsNotAServer(t *testing.T) {
	quiet(t)
	off := func(c *Context) {
		c.Policy.Checks = map[string]string{"trial": "off", "tests": "off", "effects": "off", "tickets": "off"}
	}
	base := map[string]string{"go.mod": "module ads\n", "rules.go": rulesGo, "examples/a/main.go": "package main\n\nfunc main() {}\n", "a.py": "import re\n"}
	change := map[string]string{"rules.go": rulesGo + "\n// x\n", "a.py": "import re, os\n"}
	if k := judge(t, base, change, off)["rules"].Kind; strings.Contains(k, "backend") {
		t.Errorf("a library is said to be a %s", k)
	}
	base["cmd/serve/main.go"] = "package main\n\nfunc main() {}\n"
	if k := judge(t, base, change, off)["rules"].Kind; !strings.Contains(k, "backend") {
		t.Errorf("a service is said to be a %s", k)
	}
}

func TestATestBehindALinterStillRuns(t *testing.T) {
	pkg := []byte(`{"scripts":{"test":"xo && ava && tsd"}}`)
	if got := apartFrom("npm test", pkg); got != "xo ; ava ; tsd" {
		t.Errorf("%q", got)
	}
	for cmd, p := range map[string]string{"npm test": `{"scripts":{"test":"ava"}}`, "make test": string(pkg), "npm run lint": string(pkg)} {
		if got := apartFrom(cmd, []byte(p)); got != "" {
			t.Errorf("%s: %q", cmd, got)
		}
	}
}

func TestAMissingPackageHereIsNotAFailingTest(t *testing.T) {
	quiet(t)
	stub(t, "WATERTIGHT", `while [ $# -gt 0 ]; do [ "$1" = --out ] && out=$2; shift; done; echo '{"verdict":"pass","gates":[{"id":"tests","title":"Tests pass","status":"pass"}]}' > "$out/report.json"`)
	base := map[string]string{"go.mod": "module ads\n\ngo 1.22\n", "rules.go": rulesGo, "red_test.go": redTest}
	if x := judge(t, base, map[string]string{"rules.go": rulesGo + "\nvar x = 1\n"})["tests"]; x.Status != model.Pass {
		t.Errorf("%s %+v", x.Status, x.Findings)
	}
}

// Three suites that want the same port, run side by side: two of them fail for
// it. Neither may be read as a test that broke, or as one that was broken before.
func TestSuitesThatWantTheSamePort(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	suite := func(want int) string {
		return fmt.Sprintf(`import test from 'node:test'; import assert from 'node:assert'; import net from 'node:net'; import { price } from './price.js';
test('it listens', async () => { const s = net.createServer(); await new Promise((ok, no) => s.once('error', no).listen(%d, '127.0.0.1', ok)); await new Promise((r) => setTimeout(r, 1200)); s.close(); });
test('price', () => assert.equal(price(1), %d));
`, port, want)
	}
	repo, sha := history(t,
		map[string]string{"package.json": `{"type":"module","scripts":{"test":"node --test"}}`, "price.js": "export const price = (n) => n * 100;\n", "price.test.js": suite(100)},
		map[string]string{"price.js": "export const price = (n) => n * 120;\n", "price.test.js": suite(120)})
	pol := policy.Default()
	pol.Detect(func(f string) ([]byte, bool) { return repo.Show(sha[0], f) })
	files, _ := repo.Changed(sha[0], sha[1])
	r, err := (&evidence{Context: Context{Repo: repo, Base: sha[0], Head: sha[1], Policy: pol, Now: time.Now()}, files: files}).tested()
	if err != nil {
		t.Fatal(err)
	}
	say := func(cs []criteria.Case) string {
		m := map[string]string{}
		for _, c := range cs {
			for _, n := range []string{"it listens", "price"} {
				if strings.HasSuffix(c.Name, n) {
					m[n] = c.State
				}
			}
		}
		return m["it listens"] + " " + m["price"]
	}
	if got := say(r.before) + ", " + say(r.after) + ", " + say(r.original); got != "pass pass, pass pass, pass fail" {
		t.Errorf("before, after, original: %s", got)
	}
}
