// SPDX-License-Identifier: MIT

package rename

import (
	"strings"
	"testing"
)

const old = `export function mayRun(category, show) {
  return !(REFUSED[show] ?? []).includes(category);
}
export function other(a) { return a + 1; }
`

const oldTest = `import { mayRun } from './eligible.ts';
test("mayRun keeps betting out", () => assert.equal(mayRun('betting', 'children'), false));
`

func find(after string, tests map[string]string, callers func(string) []File) ([]Rename, []string) {
	return Find(Sources{Changed: []File{{Path: "src/eligible.ts", OldPath: "src/eligible.ts", Before: old, After: after}}, Tests: tests, Callers: callers})
}

func TestFind(t *testing.T) {
	tests := map[string]string{"src/eligible.test.ts": oldTest}
	swapIn := func(s string) string { return strings.ReplaceAll(s, "mayRun", "isAllowed") }
	for name, c := range map[string]struct {
		after, want string
		lost        bool
		callers     func(string) []File
	}{
		"plain rename":             {after: swapIn(old), want: "isAllowed"},
		"renamed and body changed": {after: strings.Replace(swapIn(old), "!(REFUSED[show] ?? []).includes(category)", "show === 'x' || !(REFUSED[show] ?? []).includes(category)", 1), want: "isAllowed", lost: false},
		"nothing renamed":          {after: old},
		"alias kept":               {after: swapIn(old) + "export { isAllowed as mayRun };\n"},
		"gone":                     {after: "export function other(a) { return a + 1; }\n", lost: true},
		"two equal candidates":     {after: swapIn(old) + strings.ReplaceAll(strings.SplitAfter(old, "}\n")[0], "mayRun", "canShow"), lost: true},
		"something else entirely":  {after: "export function tax(n) { let t = 0; for (const x of n) { t += x * 0.23; } return t; }\nexport function other(a) { return a + 1; }\n", lost: true},
		"decoy: real code calls something else": {after: swapIn(old) + "export function pick(c) { return true; }\n", lost: true,
			callers: func(string) []File {
				return []File{{Path: "src/serve.ts", Before: "mayRun(a, b)", After: "pick(a)"}}
			}},
		"callers follow": {after: swapIn(old), want: "isAllowed", callers: func(string) []File {
			return []File{{Path: "src/serve.ts", Before: "mayRun(a, b)", After: "isAllowed(a, b)"}, {Path: "src/gone.ts", Before: "mayRun(a, b)"}}
		}},
	} {
		sure, lost := find(c.after, tests, c.callers)
		got := ""
		if len(sure) > 0 {
			got = sure[0].New
		}
		if got != c.want || (len(lost) > 0) != c.lost {
			t.Errorf("%s: %+v, lost %v", name, sure, lost)
		}
	}
	if sure, lost := find(swapIn(old), map[string]string{"a.test.ts": "nothing"}, nil); len(sure)+len(lost) > 0 {
		t.Error("tracked a name no test uses")
	}
}

func TestOtherLanguages(t *testing.T) {
	for _, c := range [][3]string{
		{"a.py", "def may_run(a, b):\n    return a != 'betting'\n", "may_run"},
		{"a.go", "func MayRun(a, b string) bool {\n\treturn a != \"betting\"\n}\n", "MayRun"},
	} {
		s, _ := Find(Sources{Changed: []File{{Path: c[0], OldPath: c[0], Before: c[1], After: strings.ReplaceAll(c[1], c[2], "allowed")}}, Tests: map[string]string{"t": c[2] + "(1)"}})
		if len(s) != 1 || s[0].New != "allowed" {
			t.Errorf("%s: %+v", c[0], s)
		}
	}
}

func TestCarryNeverChangesWhatIsChecked(t *testing.T) {
	r := []Rename{{Old: "mayRun", New: "isAllowed"}}
	got := Carry("src/eligible.test.ts", oldTest+"// don't touch mayRunner\nconst s = `mayRun`; x.mayRun();\n", r, nil)
	for _, want := range []string{"import { isAllowed }", `"mayRun keeps betting out"`, "isAllowed('betting', 'children'), false", "mayRunner", "`mayRun`", "x.isAllowed()"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
	py := Carry("test_a.py", "\"\"\"may_run's doc\"\"\"\nmay_run('may_run')\n", []Rename{{Old: "may_run", New: "ok"}}, nil)
	if py != "\"\"\"may_run's doc\"\"\"\nok('may_run')\n" {
		t.Errorf("%q", py)
	}
}

func TestCarryFollowsMovedFiles(t *testing.T) {
	m := map[string]string{"src/lib/eligible.ts": "src/rules/allowed.ts", "app/old.py": "app/new.py"}
	for _, c := range [][3]string{
		{"src/lib/a.test.ts", "from './eligible.ts'", "from '../rules/allowed.ts'"},
		{"src/lib/a.test.ts", `from "./eligible"`, `from "../rules/allowed"`},
		{"test/a.test.ts", "from '../src/lib/eligible.ts'", "from '../src/rules/allowed.ts'"},
		{"src/lib/a.test.ts", "from './eligible-list.ts'", "from './eligible-list.ts'"},
		{"tests/test_a.py", "from app.old import x", "from app.new import x"},
		{"tests/test_a.py", "from old import x", "from new import x"},
	} {
		if got := Carry(c[0], c[1], nil, m); got != c[2] {
			t.Errorf("%s: %s became %s, want %s", c[0], c[1], got, c[2])
		}
	}
}
