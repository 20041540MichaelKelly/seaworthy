// SPDX-License-Identifier: MIT

package render

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/20041540MichaelKelly/seaworthy/internal/model"
)

func TestPlain(t *testing.T) {
	for _, c := range []struct {
		f    model.Finding
		want string
	}{
		{model.Finding{Rule: "promise-broken", Title: "Breaks a promise already made, ADS-12.1: Children's shows never carry betting ads", Detail: "This change also edits the test that guards it. The original test fails."},
			"This would no longer be true: “Children's shows never carry betting ads”. It also rewrote the test that would have caught it, so every test was green."},
		{model.Finding{Rule: "ruling-broken", Title: "Breaks a ruling already made, RULING-1.1: The count covers the last 24 hours"},
			"It goes against a decision that was already made: “The count covers the last 24 hours”."},
		{model.Finding{Rule: "criterion-absent", Title: "Nothing shows ADS-63.3: Captions stay on screen the whole time"},
			"Nothing shows that this part of what was asked for works: “Captions stay on screen the whole time”."},
		{model.Finding{Rule: "criterion-figure", Title: "ADS-60.1 says 800 ms. Neither the changed code nor its tests do"},
			"What was asked for says 800 ms. What was made says something else."},
		{model.Finding{Check: "security", Rule: "CVE-2021-44906", Title: "minimist 1.2.5 has a known vulnerability, rated critical"},
			"It brings in a building block with a known security hole, rated critical."},
		{model.Finding{Check: "cluster", Rule: "field/volume-gitrepo", Title: "Deployment ad-server: volume gitrepo breaks at v1.36"},
			"It would stop working when the servers move to version 1.36."},
		{model.Finding{Check: "trial", Rule: "F-001", Title: "Shop overlay - a TV remote cannot press the button"},
			"It was tried on a screen, and it did not work: “Shop overlay - a TV remote cannot press the button”."},
		{model.Finding{Rule: "side-effect", Detail: `invoiceCpm(2000, true) gave "$20.00" and now gives "$25.00".`},
			"It changes something else as well, which nobody asked for. One result was $20.00 and is now $25.00."},
		{model.Finding{Rule: "side-effect", Detail: "canServe(3) gave true and now gives false."},
			"It changes something else as well, which nobody asked for."},
		{model.Finding{Check: "review", Rule: "a-new-one"}, "Something in it does not look right."},
		{model.Finding{}, "Something in it is not right."},
	} {
		if got := Plain(c.f); got != c.want {
			t.Errorf("%s:\n  got  %s\n  want %s", c.f.Rule, got, c.want)
		}
	}
}

// Every kind of problem the review can raise has words of its own, and none of
// them needs somebody who reads code.
func TestEveryKindOfProblemHasPlainWords(t *testing.T) {
	small := map[string]bool{ // nothing that a person who does not read code has to hear of
		"to-do": true, "written-twice": true, "old-path": true, "first-only": true, "half-escaped": true, "zero-is-missing": true,
		"empty-is-true": true, "no-next": true, "bare-commas": true, "two-versions": true,
	}
	files, _ := filepath.Glob("../review/*.go")
	n := 0
	for _, p := range files {
		b, err := os.ReadFile(p)
		if err != nil || strings.HasSuffix(p, "_test.go") {
			continue
		}
		for _, m := range regexp.MustCompile(`(?:say|also)\("([a-z-]+)"|(?m:^\s+\{"([a-z]+(?:-[a-z]+)+)", )`).FindAllStringSubmatch(string(b), -1) {
			rule := m[1] + m[2]
			if n++; words[rule] == "" && !small[rule] {
				t.Errorf("%s: say in plain words what %q would mean", filepath.Base(p), rule)
			}
		}
	}
	if n < 40 {
		t.Errorf("found only %d kinds of problem to look at", n)
	}
	for rule, s := range words {
		if bad := regexp.MustCompile("(?i)\\b(function|API|SQL|HTML|commit|repository|pull request|endpoint|token|null|dependency|package)\\b|`").FindString(s); bad != "" {
			t.Errorf("%s: %q is not a plain word", rule, bad)
		}
	}
}

func TestSummary(t *testing.T) {
	p := plan()
	p.Seconds = 163.6
	p.PRs[2].Checks[0].Findings[0] = model.Finding{Check: "tickets", Rule: "promise-broken", Level: model.Block, Title: "Breaks a promise already made, ADS-12.1: <b>never</b>"}
	p.Conflicts[0].Detail = "Expected values to be strictly equal (expected $25.00, got $31.25)"
	p.Slots[1].Reason = "with both in, ADS-41.2 stops being true: the invoice shows the live sport price"
	var b bytes.Buffer
	if err := Summary(&b, []*model.Plan{p}); err != nil {
		t.Fatal(err)
	}
	s := b.String()
	for _, want := range []string{"1 of 3 changes was stopped before going out.", "1 is safe to go now. 1 is waiting for another change.", "2 minutes and 44 seconds",
		"This would no longer be true: “&lt;b&gt;never&lt;/b&gt;”.", "this would no longer be true: “The invoice shows the live sport price”. It would say $31.25 where it should say $25.00."} {
		if !strings.Contains(s, want) {
			t.Errorf("the page does not say %q", want)
		}
	}
	if strings.Contains(s, "<b>never") || strings.Contains(s, "<script>") {
		t.Error("the page runs text from a pull request")
	}
	if got := Comment(p, "c"); !strings.Contains(got, "**In plain words:** This would no longer be true:") || strings.Contains(got, "<b>never") {
		t.Errorf("the comment: %s", got)
	}
	for _, c := range []struct {
		all, out, held, stopped int
		want                    string
	}{
		{0, 0, 0, 0, "No changes are waiting. "}, {3, 3, 0, 0, "3 changes are safe to go. "}, {1, 1, 0, 0, "1 change is safe to go. "},
		{4, 2, 2, 0, "Nothing had to be stopped. 2 are safe to go now. 2 are waiting for another change."}, {2, 0, 0, 2, "2 of 2 changes were stopped before going out. None is safe to go yet."},
	} {
		if h, s := counted(c.all, c.out, c.held, c.stopped); h+" "+s != c.want {
			t.Errorf("%+v: %q %q", c, h, s)
		}
	}
}
