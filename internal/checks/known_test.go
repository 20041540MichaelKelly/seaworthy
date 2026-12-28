// SPDX-License-Identifier: MIT

package checks

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/model"
	"github.com/20041540MichaelKelly/seaworthy/internal/policy"
	"github.com/20041540MichaelKelly/seaworthy/internal/rename"
)

// A suite is run again only when that can still tell something.
func TestTheSuiteIsNotRunAgainForNothing(t *testing.T) {
	const price = "export const price = (n) => n * 100;\n"
	test := func(more string) string {
		return "import test from 'node:test'; import assert from 'node:assert'; import { appendFileSync } from 'node:fs'; import { price } from './price.js';\nappendFileSync(process.env.SEAWORTHY_TEST_LOG, 'x');\ntest('price', () => assert.equal(price(1), 100));\n" + more
	}
	base := map[string]string{"package.json": `{"type":"module","scripts":{"test":"node --test"}}`, "price.js": price, "price.test.js": test("")}
	added := map[string]string{"new.js": "export const two = () => 2;\n", "new.test.js": "import test from 'node:test'; import { two } from './new.js'; test('two', () => { two(); });\n"}
	edited := map[string]string{"price.js": price + "// more\n", "price.test.js": test("test('again', () => assert.equal(price(2), 200));\n")}
	for _, c := range []struct {
		name, tests, locked string
		change              map[string]string
		again               bool
	}{
		{"all pass, and no old test was touched", "pass", "none", added, false},
		{"all pass, and so do the edited ones as they were", "pass", "pass", edited, false},
		{"an edited one no longer passes as it was", "pass", "ask", edited, true},
		{"something fails", "fail", "unknown", added, true},
	} {
		quiet(t)
		stub(t, "WATERTIGHT", `while [ $# -gt 0 ]; do [ "$1" = --out ] && out=$2; shift; done; echo '{"verdict":"pass","gates":[{"id":"tests","title":"Tests pass","status":"`+c.tests+`"},{"id":"locked","title":"Original tests still pass","status":"`+c.locked+`"}]}' > "$out/report.json"`)
		log := filepath.Join(t.TempDir(), "log")
		t.Setenv("SEAWORTHY_TEST_LOG", log)
		repo, sha := history(t, base, c.change)
		pol := policy.Default()
		pol.Checks["effects"], pol.Checks["trial"] = "warn", "off"
		pol.Detect(func(f string) ([]byte, bool) { return repo.Show(sha[0], f) })
		files, err := repo.Changed(sha[0], sha[1])
		if err != nil {
			t.Fatal(err)
		}
		tests(&evidence{Context: Context{Repo: repo, Base: sha[0], Head: sha[1], Policy: pol, Now: time.Now(), Shared: &Shared{}}, files: files})
		if _, err := os.Stat(log); (err == nil) != c.again {
			t.Errorf("%s: run again %v, want %v", c.name, err == nil, c.again)
		}
	}
}

func TestAFailingCommandSaysWhy(t *testing.T) {
	for out, want := range map[string]string{
		"\x1b[31m FAIL \x1b[0m tests/a.test.ts > adds up\nAssertionError: expected 3 to be 4\n\n Tests  1 failed\n": "FAIL  tests/a.test.ts > adds up | AssertionError: expected 3 to be 4",
		"src/a.ts(3,1): error TS2304: Cannot find name 'x'.\n":                                                      "src/a.ts(3,1): error TS2304: Cannot find name 'x'.",
		"building\nit stopped\n": "it stopped",
		"":                       "",
	} {
		if got := telling(out); got != want {
			t.Errorf("%q\n got %q\nwant %q", out, got, want)
		}
	}
	p := proof{}
	p.Gates = append(p.Gates, struct {
		ID, Title, Status, Summary string
		Failures, Warnings, Asks   []proofItem
	}{ID: "commands", Status: "fail", Failures: []proofItem{{What: "`npm run -s lint` exited with code 1", Output: "a.js\n  1:1  error: no var\n"}}})
	if fs := p.findings("tests"); len(fs) != 1 || fs[0].Level != model.Block || fs[0].Detail != "1:1  error: no var" {
		t.Errorf("%+v", fs)
	}
}

func TestOnlyTheEditedTestsAreAskedWhenTheRestPass(t *testing.T) {
	e := &evidence{Context: Context{Policy: policy.Default()}, proof: &proof{}}
	e.Policy.Results = &policy.Results{Run: "npx --no-install vitest run --reporter=junit --outputFile=x.xml", File: "x.xml"}
	gate := func(status string) {
		e.proof.Gates = e.proof.Gates[:0]
		e.proof.Gates = append(e.proof.Gates, struct {
			ID, Title, Status, Summary string
			Failures, Warnings, Asks   []proofItem
		}{ID: "tests", Status: status})
	}
	gate("pass")
	two := map[string][]byte{"tests/b.test.ts": []byte("b"), "tests/a it's.test.ts": []byte("a")}
	p := e.narrow(runs{}, two)
	if p == nil || p.Results.Run != `npx --no-install vitest run --reporter=junit --outputFile=x.xml 'tests/a it'\''s.test.ts' 'tests/b.test.ts'` {
		t.Fatalf("%+v", p)
	}
	if e.Policy.Results.Run == p.Results.Run {
		t.Error("the policy itself was changed")
	}
	if e.narrow(runs{}, map[string][]byte{"tests/a.test.ts": []byte("a"), "tests/support/helper.ts": []byte("h")}) != nil {
		t.Error("any test might use an edited helper")
	}
	if e.narrow(runs{renamed: []rename.Rename{{Old: "a", New: "b"}}}, two) != nil {
		t.Error("a rename can break a test nobody edited")
	}
	gate("fail")
	if e.narrow(runs{}, two) != nil {
		t.Error("something fails, so all of them are asked")
	}
}
