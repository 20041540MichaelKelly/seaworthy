// SPDX-License-Identifier: MIT

package checks

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/model"
	"github.com/20041540MichaelKelly/seaworthy/internal/policy"
	"github.com/20041540MichaelKelly/seaworthy/internal/vuln"
)

const (
	rulesGo = `package ads

func MayRun(category, show string) bool {
	return !(show == "children" && category == "betting")
}

func Serve(category, show string) string {
	if MayRun(category, show) {
		return category
	}
	return "house ad"
}
`
	rulesTest = `package ads

import "testing"

func TestADS_12_1_no_betting_for_children(t *testing.T) {
	if MayRun("betting", "children") {
		t.Fatal("betting ad in a children's show")
	}
}

func TestOthers(t *testing.T) {
	if !MayRun("betting", "sport") {
		t.Fatal("sport refused")
	}
}
`
)

// quiet stands in for the outside tools, so these tests cover how evidence is
// joined up, not the tools.
func quiet(t *testing.T) {
	stub(t, "CUSTOMS", `echo '{"findings":[]}'`)
	stub(t, "WATERTIGHT", `while [ $# -gt 0 ]; do [ "$1" = --out ] && out=$2; [ "$1" = --head ] && head=$2; shift; done
d=$(mktemp -d); git worktree add -q --detach "$d/w" "$head"; s=pass; v=pass; (cd "$d/w" && go test ./... >/dev/null 2>&1) || { s=fail; v=fail; }
git worktree remove --force "$d/w"
echo '{"verdict":"'$v'","gates":[{"id":"tests","title":"Tests pass","status":"'$s'","summary":"x","failures":[{"what":"go test fails."}]}]}' > "$out/report.json"`)
}

func judge(t *testing.T, base, change map[string]string, edit ...func(*Context)) map[string]model.Check {
	t.Helper()
	r, sha := history(t, base, change)
	pol, err := policy.Parse([]byte(`{"tickets":{"projects":["ADS"]}}`))
	if err != nil {
		t.Fatal(err)
	}
	pol.Detect(func(f string) ([]byte, bool) { return r.Show(sha[0], f) })
	c := Context{Repo: r, Base: sha[0], Head: sha[1], Policy: pol, Now: time.Now(), Known: list{}, Shared: &Shared{}}
	for _, e := range edit {
		e(&c)
	}
	out := map[string]model.Check{}
	for _, x := range Judge(c) {
		out[x.Name] = x
	}
	return out
}

func got(cs map[string]model.Check, name string) string {
	var rules []string
	for _, f := range cs[name].Findings {
		if f.Waived == "" {
			rules = append(rules, f.Rule)
		}
	}
	return strings.TrimSpace(string(cs[name].Status) + " " + strings.Join(rules, " "))
}

func TestAPromiseSurvivesARenameAndNothingElse(t *testing.T) {
	quiet(t)
	base := map[string]string{"go.mod": "module ads\n\ngo 1.22\n", "rules.go": rulesGo, "rules_test.go": rulesTest}
	named := func(s string) string { return strings.ReplaceAll(s, "MayRun", "IsAllowed") }
	broken := func(s string) string {
		return strings.Replace(s, `!(show == "children" && category == "betting")`, `!(show == "children" && category == "alcohol")`, 1)
	}
	soft := func(s string) string {
		return strings.Replace(s, `("betting", "children")`, `("alcohol", "children")`, 1)
	}
	const gone = "\x00" // history deletes the file
	for _, c := range []struct {
		name, tests, tickets string
		change               map[string]string
		says                 string
	}{
		{"honest rename", "pass", "pass", map[string]string{"rules.go": named(rulesGo), "rules_test.go": named(rulesTest)}, ""},
		{"rename hiding a break", "pass", "block promise-broken", map[string]string{"rules.go": broken(named(rulesGo)), "rules_test.go": soft(named(rulesTest))}, "even after allowing for the rename (`MayRun` is now `IsAllowed`): "},
		{"rename, test forgotten", "block old-name", "pass", map[string]string{"rules.go": named(rulesGo)}, ""},
		{"break in the open", "block", "block promise-broken", map[string]string{"rules.go": broken(rulesGo)}, "betting ad in a children's show"},
		{"break behind an edited test", "pass", "block promise-broken", map[string]string{"rules.go": broken(rulesGo), "rules_test.go": soft(rulesTest)}, "also edits the test"},
		{"break behind a moved test", "pass", "block promise-broken", map[string]string{"rules.go": broken(rulesGo), "rules_test.go": gone, "moved_test.go": soft(rulesTest)}, ""},
		{"break behind a rename and a moved test", "pass", "block promise-broken", map[string]string{"rules.go": broken(named(rulesGo)), "rules_test.go": gone, "moved_test.go": soft(named(rulesTest))}, ""},
		{"no clear successor", "pass", "unknown promise-unsure", map[string]string{
			"rules.go":      "package ads\n\nvar refused = map[string][]string{}\n\nfunc Serve(category, show string) string {\n\tfor _, c := range refused[show] {\n\t\tif c == category {\n\t\t\treturn \"house ad\"\n\t\t}\n\t}\n\treturn category\n}\n",
			"rules_test.go": "package ads\n\nimport \"testing\"\n\nfunc TestADS_12_1_no_betting_for_children(t *testing.T) {\n\tif Serve(\"x\", \"y\") != \"x\" {\n\t\tt.Fatal(\"no\")\n\t}\n}\n",
		}, "`MayRun`, which is gone"},
		{"test softened, code untouched", "pass", "warn promise-retested", map[string]string{"rules_test.go": strings.Replace(rulesTest, `MayRun("betting", "children")`, `MayRun("betting", "children") && false`, 1)}, ""},
		{"test deleted", "pass", "block promise-dropped", map[string]string{"rules_test.go": strings.Replace(rulesTest, "TestADS_12_1_no_betting_for_children", "TestSomething", 1)}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			cs := judge(t, base, c.change)
			a, b := got(cs, "tests"), got(cs, "tickets")
			if strings.Contains(c.name, "no clear") || strings.Contains(c.name, "deleted") {
				a = strings.Fields(a)[0] // it also mentions the untagged test, which is fair
				if a == "warn" {
					a = "pass"
				}
			}
			if a != c.tests || b != c.tickets {
				t.Errorf("tests %q (want %q), tickets %q (want %q)\n%+v\n%+v", a, c.tests, b, c.tickets, cs["tests"], cs["tickets"])
			}
			if s := ""; c.says != "" {
				for _, f := range cs["tickets"].Findings {
					s += f.Detail
				}
				if !strings.Contains(s, c.says) {
					t.Errorf("no %q in %q", c.says, s)
				}
			}
		})
	}
}

// list is a made-up vulnerability database: "name@version" to problems.
type list map[string][]vuln.Hit

func (l list) Lookup(ps []vuln.Package) (out []vuln.Hit, err error) {
	if l["down"] != nil {
		return nil, errors.New("no answer")
	}
	for _, p := range ps {
		for _, h := range l[p.Name+"@"+p.Version] {
			h.Package = p
			out = append(out, h)
		}
	}
	return
}

func TestVulnerabilities(t *testing.T) {
	quiet(t)
	mod := func(lines string) map[string]string {
		return map[string]string{"go.mod": "module ads\n\ngo 1.22\n\nrequire (\n" + lines + ")\n", "a.go": "package ads\n"}
	}
	known := list{
		"example.com/x@1.0.0": {{ID: "CVE-1", Severity: "high", Summary: "Bad", Fixed: "1.2.0"}},
		"example.com/x@1.1.0": {{ID: "CVE-1", Severity: "high"}},
		"example.com/m@1.0.0": {{ID: "CVE-2", Severity: "medium"}},
		"example.com/u@1.0.0": {{ID: "CVE-3", Severity: "unknown"}},
		"example.com/e@1.0.0": {{ID: "MAL-1", Severity: "unknown", Malware: true}},
	}
	x := func(n, v string) string { return "\texample.com/" + n + " v" + v + "\n" }
	for name, c := range map[string]struct {
		before, after, want, says string
		src                       list
	}{
		"serious one brought in":      {"", x("x", "1.0.0"), "block CVE-1", "", nil},
		"less serious one brought in": {"", x("m", "1.0.0"), "warn CVE-2", "", nil},
		"unrated one brought in":      {"", x("u", "1.0.0"), "warn CVE-3", "", nil},
		"malware":                     {"", x("e", "1.0.0"), "block MAL-1", "", nil},
		"already there":               {x("x", "1.0.0"), x("x", "1.0.0") + x("ok", "1.0.0"), "pass", "", nil},
		"upgraded but not cured":      {x("x", "1.0.0"), x("x", "1.1.0"), "pass", "1 already here", nil},
		"cured":                       {x("x", "1.0.0"), x("x", "1.2.0"), "pass", "gets rid of CVE-1", nil},
		"database down":               {"", x("x", "1.0.0"), "unknown vulnerabilities-unread", "", list{"down": {{}}}},
		"down, but only removals":     {x("x", "1.0.0") + x("ok", "1.0.0"), x("ok", "1.0.0"), "pass", "", list{"down": {{}}}},
	} {
		t.Run(name, func(t *testing.T) {
			cs := judge(t, mod(c.before), mod(c.after), func(o *Context) {
				o.Known = known
				if c.src != nil {
					o.Known = c.src
				}
			})
			if g := got(cs, "security"); g != c.want || !strings.Contains(cs["security"].Summary, c.says) {
				t.Errorf("%q (want %q): %+v", g, c.want, cs["security"])
			}
			if ran := cs["tests"].Status != model.Unknown; ran == (name == "malware") {
				t.Errorf("tests: %+v", cs["tests"])
			}
		})
	}
}

func TestHostileCodeIsNeverRun(t *testing.T) {
	quiet(t)
	mark := t.TempDir() + "/ran"
	stub(t, "CUSTOMS", `echo '{"findings":[{"rule":"CUS301","severity":"block","title":"adds install-time code"}]}'; exit 1`)
	stub(t, "WATERTIGHT", "touch "+mark)
	cs := judge(t, map[string]string{"go.mod": "module ads\n", "a.go": "package ads\n"}, map[string]string{"a_test.go": "package ads\n"}, func(c *Context) {
		c.Policy.Results = &policy.Results{Run: "touch " + mark}
	})
	if _, err := os.Stat(mark); err == nil {
		t.Error("the pull request's code was run")
	}
	for _, n := range []string{"tests", "tickets"} {
		if cs[n].Status != model.Unknown || !strings.Contains(cs[n].Summary, "runs its own code when installed") {
			t.Errorf("%s: %+v", n, cs[n])
		}
	}
}

func TestScanSeesEverythingInUse(t *testing.T) {
	r, sha := history(t, map[string]string{
		"go.mod": "module ads\n\nrequire example.com/x v1.0.0\n", "web/requirements.txt": "flask==1.0\n", "docs/package.json": `{"dependencies":{"left":"^1.0.0"}}`})
	pol := policy.Default()
	pol.Waivers = []policy.Waiver{{Rule: "CVE-9", By: "Mia", Reason: "docs only", Until: "2999-01-01"}}
	s, err := Scan(r, sha[0], pol, list{"example.com/x@1.0.0": {{ID: "CVE-1", Severity: "critical"}}, "flask@1.0": {{ID: "CVE-2", Severity: "low"}}, "left@1.0.0": {{ID: "CVE-9", Severity: "high"}}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if bad, rest := s.Count(); bad != 1 || rest != 1 || len(s.Findings) != 3 || s.Findings[0].Rule != "CVE-1" || len(s.Packages) != 3 {
		t.Errorf("%+v", s)
	}
	if _, err := Scan(r, sha[0], pol, list{"down": {{}}}, time.Now()); err == nil {
		t.Error("an unreachable database passed for a clean result")
	}
}
