// SPDX-License-Identifier: MIT

package checks

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/criteria"
	"github.com/20041540MichaelKelly/seaworthy/internal/model"
	"github.com/20041540MichaelKelly/seaworthy/internal/policy"
)

const oneCase = `{"id":"pay","title":"The bar covers the button","before":{"ref":"old"},"after":{"ref":"new"},"runs":9,"link":["node_modules"],
"serve":{"command":"npm start"},"criteria":[{"id":"ADS-1.1","text":"The button can be pressed"}],
"checks":[{"id":"phone","title":"The button is clear","role":"fix","kind":"page","path":"/","criterion":"ADS-1.1","intermittent":true,"runs":12,"symptom":[{"that":"covered","of":"#pay","is":true}],"expect":[{"that":"covered","of":"#pay","is":false}]}]}`

// onTrial stands in for Exhibit. It keeps the case it was given and answers
// with the results it is told to.
func onTrial(t *testing.T, results, edges string) (given string) {
	given = t.TempDir()
	os.WriteFile(filepath.Join(given, "results"), []byte(results), 0o644)
	os.WriteFile(filepath.Join(given, "edges"), []byte(edges), 0o644)
	os.WriteFile(filepath.Join(given, "round"), []byte(`{"case":{"id":"look-round"},"results":[],"sweep":{"views":[]}}`), 0o644)
	stub(t, "EXHIBIT", `d='`+given+`'
case "$1" in
edges) cat "$d/edges" ;;
verify) [ ! -f "$2/edited" ] || { echo "results.json was changed after the run"; exit 1; } ;;
prove) what=case answer=results; case "$2" in */look-round.json) what=round answer=round ;; esac
  echo "$*" >> "$d/args"; cp "$2" "$d/$what-$(ls "$d" | wc -l)"
  while [ $# -gt 0 ]; do [ "$1" = --out ] && out=$2; shift; done
  mkdir -p "$out/evidence" && cp "$d/$answer" "$out/results.json" && echo page > "$out/report.html" ;;
esac`)
	return given
}

func result(role, kind, status string, ok bool) string {
	b, _ := json.Marshal(map[string]any{"case": map[string]any{"title": "The bar covers the button", "notTested": []any{map[string]string{"what": "Safari", "why": "no Mac"}}},
		"edges":   []any{map[string]string{"id": "E-1", "risk": "high", "where": "s.mjs:1", "ask": "Do it twice."}, map[string]string{"id": "E-2", "risk": "high", "where": "s.mjs:2", "ask": "Sign out."}},
		"results": []any{map[string]any{"check": map[string]any{"id": "phone", "title": "The button is clear", "role": role, "kind": kind, "criterion": "ADS-1.1", "covers": []string{"E-1"}}, "verdict": map[string]any{"status": status, "ok": ok, "why": "Because."}}}})
	return string(b)
}

func tryOut(t *testing.T, base, change map[string]string, edit ...func(*Context)) map[string]model.Check {
	t.Helper()
	stub(t, "CUSTOMS", `echo '{"findings":[]}'`)
	stub(t, "WATERTIGHT", `while [ $# -gt 0 ]; do [ "$1" = --out ] && out=$2; shift; done; echo '{"verdict":"pass","gates":[]}' > "$out/report.json"`)
	r, sha := history(t, base, change)
	c := Context{Repo: r, Base: sha[0], Head: sha[1], Policy: policy.Default(), Now: time.Now(), Known: list{}}
	for _, e := range edit {
		e(&c)
	}
	out := map[string]model.Check{}
	for _, x := range Judge(c) {
		out[x.Name] = x
	}
	return out
}

const web = "import { createServer } from 'node:http';\ncreateServer(() => {}).listen(1);\n"

func TestWhatEachKindOfChangeHasToShow(t *testing.T) {
	edges := `[{"id":"E-1","risk":"high","kind":"twice","where":"server.mjs:2","ask":"Do it twice at once."}]`
	for _, c := range []struct {
		name             string
		change           map[string]string
		edges, results   string
		kind, want, says string
	}{
		{"server, risky", map[string]string{"server.mjs": web}, edges, "", "backend", "warn not-tried", "Do it twice at once."},
		{"server, nothing risky", map[string]string{"server.mjs": web}, "[]", "", "backend", "skip", ""},
		{"screen", map[string]string{"public/a.css": "a{}"}, "[]", "", "frontend", "warn not-tried", "public/a.css"},
		{"both", map[string]string{"public/a.css": "a{}", "server.mjs": web}, edges, "", "full stack", "warn not-tried", "Do it twice"},
		{"helper a page uses", map[string]string{"src/tax.js": "export const tax = 2;\n"}, "[]", "", "frontend", "skip", ""},
		{"documents", map[string]string{"README.md": "x"}, edges, "", "documents only", "skip", ""},
		{"screen, tried by request only", map[string]string{"public/a.css": "a{}", ".exhibit/cases/pay.json": oneCase}, "[]", result("fix", "http", "proven", true), "frontend", "warn unanswered not-tried", ""},
		{"both, tried in a browser", map[string]string{"public/a.css": "a{}", "server.mjs": web, ".exhibit/cases/pay.json": oneCase}, "[]", result("fix", "page", "proven", true), "full stack", "warn unanswered", "Sign out."},
	} {
		t.Run(c.name, func(t *testing.T) {
			onTrial(t, c.results, c.edges)
			cs := tryOut(t, map[string]string{"src/tax.js": "export const tax = 1;\n", "src/Bill.jsx": "import { tax } from './tax.js';\nexport const Bill = () => <b>{tax}</b>;\n"}, c.change)
			x := cs["trial"]
			if cs["rules"].Kind != c.kind || got(cs, "trial") != c.want || !strings.Contains(text(x), c.says) {
				t.Errorf("%s, %q (want %s, %q)\n%s", cs["rules"].Kind, got(cs, "trial"), c.kind, c.want, text(x))
			}
			for _, always := range []string{"security", "tests", "effects"} { // whatever the kind
				if _, ran := cs[always]; !ran {
					t.Errorf("%s was left out", always)
				}
			}
		})
	}
}

func TestATrialDecidesAndCountsForTheTicket(t *testing.T) {
	book := criteria.Book{"ADS-1": {Key: "ADS-1", Criteria: []criteria.Criterion{{ID: "ADS-1.1", Text: "The button can be pressed"}}}}
	for status, c := range map[string]struct {
		ok           bool
		trial, state string
	}{
		"proven":         {true, "warn unanswered", model.Tried},
		"not fixed":      {false, "block trial-not-fixed unanswered", model.Absent},
		"not reproduced": {false, "unknown trial-not-reproduced unanswered", model.Absent},
	} {
		t.Run(status, func(t *testing.T) {
			given, keep := onTrial(t, result("fix", "page", status, c.ok), "[]"), t.TempDir()
			cs := tryOut(t, map[string]string{"package.json": `{"scripts":{"test":"echo '<testsuites><testcase name=\"x\"/></testsuites>'"}}`}, map[string]string{"public/a.css": "a{}", ".exhibit/cases/pay.json": oneCase, ".exhibit/cases/crowd.mjs": "1"}, func(x *Context) {
				x.About, x.Tickets, x.Evidence = "ADS-1", book, keep
				x.Policy.Tickets = &policy.Tickets{Projects: []string{"ADS"}}
				x.Policy.Results = &policy.Results{Run: `echo '<testsuites><testcase name="x"/></testsuites>'`}
			})
			if g := got(cs, "trial"); g != c.trial {
				t.Errorf("%q, want %q", g, c.trial)
			}
			if cl := cs["tickets"].Claims; len(cl) != 1 || cl[0].State != c.state {
				t.Errorf("%+v, want %s", cs["tickets"], c.state)
			}
			if b := cs["trial"].Blind; len(b) != 1 || b[0] != "Safari: no Mac" {
				t.Errorf("not tested: %v", b)
			}
			if _, err := os.Stat(filepath.Join(keep, "pay", "report.html")); err != nil {
				t.Error("the evidence was not kept")
			}
			args, _ := os.ReadFile(filepath.Join(given, "args"))
			if strings.Contains(string(args), "--before old") || !strings.Contains(string(args), "--before ") {
				t.Errorf("let the case choose what to compare: %s", args)
			}
		})
	}
}

func TestAnEarlierFixStaysFixed(t *testing.T) {
	base := map[string]string{"public/a.css": "a{}", ".exhibit/cases/pay.json": oneCase}
	soft := strings.Replace(oneCase, `"is":false`, `"is":true`, 1)
	given := onTrial(t, result("guard", "page", "got worse", false), "[]")
	cs := tryOut(t, base, map[string]string{"public/a.css": "b{}", ".exhibit/cases/pay.json": soft})
	if g := got(cs, "trial"); g != "block case-edited earlier-fix" {
		t.Fatalf("%q\n%s", g, text(cs["trial"]))
	}
	b, _ := filepath.Glob(filepath.Join(given, "case-*"))
	if len(b) != 1 {
		t.Fatalf("%d cases were run", len(b))
	}
	ran, _ := os.ReadFile(b[0])
	for _, not := range []string{`"ref"`, `"intermittent"`, `"criterion"`, `"covered","of":"#pay","that"`, `"runs":9`, "node_modules"} {
		if strings.Contains(string(ran), not) {
			t.Errorf("%s was left in %s", not, ran)
		}
	}
	if !strings.Contains(string(ran), `"role":"guard"`) || !strings.Contains(string(ran), `"is":false`) {
		t.Errorf("not the base branch's version, as a guard: %s", ran)
	}
	// Something that cannot affect how it runs does not start the app.
	given = onTrial(t, result("guard", "page", "holds", true), "[]")
	cs = tryOut(t, base, map[string]string{"README.md": "x"})
	if _, err := os.Stat(filepath.Join(given, "args")); err == nil || cs["trial"].Status != model.Skipped {
		t.Errorf("ran for a document: %s", text(cs["trial"]))
	}
}

const swept = `{"case":{"id":"look-round","title":"x"},"edges":[],"results":[{"check":{"id":"seaworthy-rerun","role":"fix","kind":"command"},"verdict":{"status":"proven","ok":true}}],
"sweep":{"plan":{"meant":["/meant"]},"left":2,"views":[{"path":"/","changed":9,"problems":[{"kind":"page","when":"gone"}]},{"path":"/meant","changed":9,"problems":[]},{"path":"/gone","changed":0,"problems":[{"kind":"page","when":"both"}]}]},
"conclusion":{"blockers":["New problem on / at 320 px: button \"Pay\" cannot be pressed."],"gaps":["New problem on / at 320 px: text is cut off.","1 problem on the pages was there before this change."]}}`

func TestTheAppIsLookedRoundWithoutACase(t *testing.T) {
	how := map[string]string{"public/a.css": "a{}", ".exhibit/app.json": `{"serve":{"command":"npm start"},"sweep":{"limit":4}}`}
	given := onTrial(t, "", "[]")
	os.WriteFile(filepath.Join(given, "round"), []byte(swept), 0o644)
	x := tryOut(t, how, map[string]string{"public/a.css": "b{}"})["trial"]
	if x.Status != model.Blocked || len(x.Findings) != 2 || x.Findings[0].Level != model.Block || x.Findings[1].Level != model.Warn ||
		x.Summary != "2 pages opened on the old and new versions, 1 looking different, 2 new problems" || len(x.Blind) != 2 || !strings.Contains(x.Blind[1], "Whether / was") {
		t.Errorf("%s\n%s\n%q", x.Summary, text(x), x.Blind)
	}
	ran, _ := filepath.Glob(filepath.Join(given, "round-*"))
	if b, _ := os.ReadFile(ran[0]); len(ran) != 1 || !strings.Contains(string(b), "npm start") || !strings.Contains(string(b), `"limit":4`) {
		t.Errorf("not started as app.json says: %s", b)
	}
	// It is not asked for twice, and a document does not start the app.
	for name, c := range map[string]struct {
		base, change map[string]string
		runs         int
	}{
		"its own case looks round":   {how, map[string]string{"public/a.css": "b{}", ".exhibit/cases/pay.json": oneCase}, 0},
		"a document":                 {how, map[string]string{"README.md": "x"}, 0},
		"switched off":               {map[string]string{"public/a.css": "a{}", ".exhibit/app.json": `{"serve":{"command":"x"},"sweep":false}`}, map[string]string{"public/a.css": "b{}"}, 0},
		"an earlier case says how":   {map[string]string{"public/a.css": "a{}", ".exhibit/cases/pay.json": oneCase}, map[string]string{"public/a.css": "b{}"}, 1},
		"an earlier case is retired": {map[string]string{"public/a.css": "a{}", ".exhibit/cases/pay.json": strings.Replace(oneCase, "{", `{"retired":"gone",`, 1)}, map[string]string{"public/a.css": "b{}"}, 0},
	} {
		given := onTrial(t, swept, "[]")
		tryOut(t, c.base, c.change)
		if ran, _ := filepath.Glob(filepath.Join(given, "round-*")); len(ran) != c.runs {
			t.Errorf("%s: %d runs, want %d", name, len(ran), c.runs)
		}
	}
}

func TestATrialIsKeptSafe(t *testing.T) {
	ran := func(given string) bool { _, err := os.Stat(filepath.Join(given, "args")); return err == nil }
	// A case may not point the checks at a live site.
	given := onTrial(t, result("fix", "http", "proven", true), "[]")
	live := strings.NewReplacer(`{"ref":"old"}`, `{"url":"https://a.example"}`, `{"ref":"new"}`, `{"url":"https://b.example"}`).Replace(oneCase)
	cs := tryOut(t, map[string]string{"a": "1"}, map[string]string{"server.mjs": web, ".exhibit/cases/pay.json": live})
	if g := got(cs, "trial"); ran(given) || !strings.HasPrefix(g, "unknown case-unread") {
		t.Errorf("live site: ran %v, %q", ran(given), g)
	}
	// Nor is anything run once the security check has said the code is hostile.
	given = onTrial(t, result("fix", "http", "proven", true), "[]")
	cs = tryOut(t, map[string]string{"a": "1"}, map[string]string{"server.mjs": web, ".exhibit/cases/pay.json": oneCase}, func(*Context) {
		stub(t, "CUSTOMS", `echo '{"findings":[{"rule":"CUS204","severity":"block","title":"malware"}]}'; exit 1`)
	})
	if ran(given) || cs["trial"].Status != model.Unknown {
		t.Errorf("hostile code: ran %v, %+v", ran(given), cs["trial"])
	}
	// A run from someone's own machine has to be about this commit, and unedited.
	for name, c := range map[string]struct {
		commit string
		edited bool
		want   model.Status
	}{"right": {"", false, model.Warned}, "another commit": {"abc1234", false, model.Unknown}, "edited": {"", true, model.Unknown}} {
		onTrial(t, "", "[]")
		cs = tryOut(t, map[string]string{"a": "1"}, map[string]string{"public/a.css": "a{}"}, func(x *Context) {
			x.QA = t.TempDir()
			if c.commit == "" {
				c.commit = x.Head
			}
			os.WriteFile(filepath.Join(x.QA, "results.json"), []byte(strings.Replace(result("fix", "page", "proven", true), "{", `{"versions":{"after":{"commit":"`+c.commit+`"}},`, 1)), 0o644)
			if c.edited {
				os.WriteFile(filepath.Join(x.QA, "edited"), nil, 0o644)
			}
		})
		if cs["trial"].Status != c.want {
			t.Errorf("%s: %s", name, text(cs["trial"]))
		}
	}
}

func TestDeploymentIsNeverPassedOverInSilence(t *testing.T) {
	k8s := map[string]string{"k8s/web.yaml": "apiVersion: apps/v1\nkind: Deployment\n", "infra/main.tf": "x", ".github/workflows/ci.yml": "on: push"}
	c := tryOut(t, map[string]string{"a": "1"}, k8s)["cluster"]
	if c.Status != model.Unknown || !strings.Contains(c.Summary, "set kubernetes") || c.Mode != "block" || len(c.Blind) != 1 || !strings.Contains(c.Blind[0], "terraform validate") {
		t.Errorf("%+v", c)
	}
	if c, on := tryOut(t, map[string]string{"a": "1"}, k8s, func(x *Context) { x.Policy.Checks["cluster"] = "off" })["cluster"]; on {
		t.Errorf("switched off, and still asked: %+v", c)
	}
	// A case that ran the right tool settles it.
	b := strings.Replace(result("guard", "command", "holds", true), `"kind":"command"`, `"kind":"command","run":"terraform validate infra"`, 1)
	onTrial(t, b, "[]")
	c = tryOut(t, map[string]string{"a": "1"}, map[string]string{"infra/main.tf": "x", ".exhibit/cases/tf.json": oneCase})["cluster"]
	if len(c.Blind) != 0 {
		t.Errorf("tried, and still listed: %v", c.Blind)
	}
}

func TestSettingsAloneNeedNoTest(t *testing.T) {
	for f, want := range map[string]model.Status{".github/workflows/ci.yml": model.Pass, ".exhibit/app.json": model.Pass, "tools/deploy.sh": model.Unknown} {
		cs := tryOut(t, map[string]string{"a": "1"}, map[string]string{f: "{}"}, func(*Context) {
			stub(t, "WATERTIGHT", `while [ $# -gt 0 ]; do [ "$1" = --out ] && out=$2; shift; done; echo '{"verdict":"inconclusive","gates":[]}' > "$out/report.json"`)
		})
		if s := cs["tests"].Status; s != want {
			t.Errorf("%s: %s, want %s", f, s, want)
		}
	}
}

func TestSwitchingOnIsNotTamperingAndLooseningIs(t *testing.T) {
	const wf = ".github/workflows/seaworthy.yml"
	for name, c := range map[string]struct {
		base, change map[string]string
		want         string
	}{
		"switched on":              {nil, map[string]string{policy.File: `{"vulnerabilities":"high"}`, wf: "on: push"}, "warn switches-on"},
		"with a waiver":            {nil, map[string]string{policy.File: `{"waivers":[{"rule":"tests","by":"a","reason":"b","until":"2030-01-01"}]}`}, "block edits-rules"},
		"with a check off":         {nil, map[string]string{policy.File: `{"checks":{"tests":"off"}}`}, "block edits-rules"},
		"with its own test script": {nil, map[string]string{policy.File: `{"results":{"run":"true"}}`}, "block edits-rules"},
		"with package exceptions":  {nil, map[string]string{policy.File: `{}`, ".customs.yml": "x"}, "block edits-rules edits-rules"},
		"it was on already":        {map[string]string{wf: "on: push"}, map[string]string{policy.File: `{}`}, "block edits-rules"},
	} {
		base := map[string]string{"a": "1"}
		for k, v := range c.base {
			base[k] = v
		}
		if g := got(tryOut(t, base, c.change), "rules"); g != c.want {
			t.Errorf("%s: %q, want %q", name, g, c.want)
		}
	}
}
