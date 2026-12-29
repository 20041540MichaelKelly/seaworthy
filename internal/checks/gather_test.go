// SPDX-License-Identifier: MIT

package checks

import (
	"fmt"
	"strings"
	"testing"

	"github.com/20041540MichaelKelly/seaworthy/internal/criteria"
	"github.com/20041540MichaelKelly/seaworthy/internal/model"
)

func TestRewrittenTestsAreSaidOncePerFile(t *testing.T) {
	var ups []upset
	for i := range 12 {
		ups = append(ups, upset{name: fmt.Sprintf("test/a.test.ts test/a.test.ts case %d", i), why: "expected 1 to be 2"})
	}
	ups = append(ups, upset{name: "tests/test_b.py::test_one"}, upset{name: "TestThree"}, upset{name: "TestFour"}, upset{name: "TestFive"})
	got := rewritten(ups)
	if len(got) != 4 || got[0].File != "test/a.test.ts" || !strings.HasPrefix(got[0].Title, "This change rewrites 12 existing tests") || got[0].Detail != "Such as: case 0. expected 1 to be 2" {
		t.Fatalf("%+v", got)
	}
	if got[1].File != "tests/test_b.py" || !strings.HasSuffix(got[1].Title, ": test one") || !strings.HasSuffix(got[2].Title, ": TestThree") || !strings.HasPrefix(got[3].Title, "2 more existing tests") {
		t.Errorf("%+v", got[1:])
	}
}

func TestBreakagesAreGatheredByFunction(t *testing.T) {
	r, sha := history(t, map[string]string{"go.mod": "module x\n"}, map[string]string{"a.js": "const MAX = 200;\nfunction pay(x) {\n  if (x) return 1;\n  return 2;\n}\nfunction other() {\n  return 3;\n}\n"})
	hit := func(line int, what string) model.Finding {
		return model.Finding{Rule: "mutation", Level: model.Block, File: "a.js", Line: line, Title: "Tests still pass when this line is broken", Detail: "Changing `" + what + "` to `x` breaks no test."}
	}
	in := []model.Finding{{Rule: "integrity", Level: model.Block}, hit(1, "const MAX = 200;"), hit(4, "return 2;"), hit(3, "if (x) return 1;"), hit(7, "return 3;")}
	e := &evidence{Context: Context{Repo: r, Base: sha[0], Head: sha[1]}}
	p := &proof{}
	p.Gates = append(p.Gates, struct {
		ID, Title, Status, Summary string
		Failures, Warnings, Asks   []proofItem
	}{ID: "mutation", Summary: "3 of 7 deliberate breakages caught (43%, needs 80%)"})
	got := e.gathered(p, in)
	if len(got) != 3 || got[1].Title != "`pay` can be broken in 2 places without a test noticing" || !strings.HasPrefix(got[1].Detail, "Lines 3 and 4. For example: changing `return 2;`") || got[1].Level != model.Block || got[2].Title != in[4].Title {
		t.Fatalf("%+v", got)
	}
	// Leaving out the amount can be what makes it enough.
	p.Gates[0].Summary = "8 of 11 deliberate breakages caught (73%, needs 80%)"
	if got = e.gathered(p, in); got[1].Level != model.Warn || got[0].Level != model.Block {
		t.Errorf("%+v", got)
	}
	for _, x := range []struct {
		line string
		want bool
	}{{"export const MAX_ID = 200;", true}, {"const LIMIT = 4 * 1024;", true}, {"const total = 200;", false}, {"if (x > 200) {", false}} {
		if got := amount.MatchString("Changing `" + x.line + "` to `y` breaks no test."); got != x.want {
			t.Errorf("%s: %v", x.line, got)
		}
	}
}

func TestWhatIsNotThisChangesDoing(t *testing.T) {
	was := func(cmd string) model.Finding {
		return model.Finding{Rule: "commands", Level: model.Warn, Title: "`" + cmd + "` already fails without this change"}
	}
	fs, said := broken([]model.Finding{was("npx --no-install tsc --noEmit   (in apps/a)"), {Rule: "commands", Level: model.Block, Title: "`npm run lint` fails"}, was("npx --no-install tsc --noEmit   (in apps/b)"), was("npm run lint")})
	if len(fs) != 1 || said != "what these say about it, because they were failing already: `tsc --noEmit` in apps/a and apps/b; `npm run lint` in the top folder" {
		t.Errorf("%+v %q", fs, said)
	}

	claim := model.Finding{Rule: "failtopass", Level: model.Block, Title: "The new tests pass on the old code too, so they do not test this change: `e2e/a.spec.ts`, `e2e/b.spec.ts`"}
	ran := []criteria.Case{{Name: "test/x.test.ts adds"}}
	if got := unrun([]model.Finding{claim}, ran); len(got) != 1 || got[0].Level != model.Warn || got[0].Rule != "not-run" {
		t.Errorf("tests that never ran: %+v", got)
	}
	if got := unrun([]model.Finding{claim}, append(ran, criteria.Case{Name: "e2e/b.spec.ts opens"})); got[0].Level != model.Block {
		t.Errorf("one of them did run: %+v", got)
	}
	if got := unrun([]model.Finding{claim}, []criteria.Case{{Name: "adds"}}); got[0].Level != model.Block {
		t.Errorf("this runner does not name files: %+v", got)
	}

	lost, same := model.Finding{Title: "**Home page**: 404 from http://127.0.0.1:1/"}, model.Finding{Title: "UI code changed, but none of the screens checked look different"}
	if !nowhere([]model.Finding{lost, same}) || nowhere([]model.Finding{lost}) || nowhere([]model.Finding{same}) || nowhere([]model.Finding{lost, same, {Title: "**Cart**: button covered"}}) || nowhere(nil) {
		t.Error("a home page that is not there")
	}
}
