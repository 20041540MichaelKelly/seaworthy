// SPDX-License-Identifier: MIT

package checks

import (
	"strings"
	"testing"

	"github.com/20041540MichaelKelly/seaworthy/internal/model"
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
