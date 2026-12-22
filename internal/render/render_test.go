// SPDX-License-Identifier: MIT

package render

import (
	"bytes"
	"strings"
	"testing"

	"github.com/20041540MichaelKelly/seaworthy/internal/model"
)

func plan() *model.Plan {
	evil := "<script>alert(1)</script> @everyone | [x](http://evil)"
	check := func(s model.Status, fs ...model.Finding) []model.Check {
		return []model.Check{{Name: "security", Mode: "block", Status: s, Summary: evil, Findings: fs}}
	}
	p := &model.Plan{Schema: 2, Repo: "club", Base: "main", BaseSHA: "0123456789", Verify: []string{"npm test"}, Verified: true,
		PRs: []model.PR{
			{Name: "a", Number: 1, Title: evil, Head: "abcdef123", Verdict: model.Pass, Checks: check(model.Pass), URL: "javascript:alert(1)"},
			{Name: "b", Number: 2, Title: "B", Head: "bbcdef123", Verdict: model.Pass, Checks: check(model.Pass)},
			{Name: "c", Number: 3, Title: "C", Head: "cbcdef123", Verdict: model.Blocked, Checks: check(model.Blocked, model.Finding{Check: "security", Rule: "R", Level: model.Block, File: "x`y", Line: 2, Title: evil})},
		},
		Conflicts: []model.Conflict{{A: "a", B: "b", Hard: true, Title: "applied twice"}},
		Slots:     []model.Slot{{Name: "a", Place: model.Merge, Order: 1, Proof: "merged"}, {Name: "b", Place: model.Hold, WaitFor: "a", Reason: "applied twice"}, {Name: "c", Place: model.Fix, Reason: evil}},
	}
	return p
}

func TestNothingFromAPullRequestIsLive(t *testing.T) {
	p := plan()
	var b bytes.Buffer
	if err := Board(&b, []*model.Plan{p, p}); err != nil {
		t.Fatal(err)
	}
	if s := b.String(); strings.Contains(s, "<script>") || strings.Contains(s, `href="javascript`) {
		t.Error("the board runs text from a pull request")
	}
	for name, s := range map[string]string{"plan": Markdown(p), "a": Comment(p, "a"), "b": Comment(p, "b"), "c": Comment(p, "c"), "one": One(&p.PRs[2])} {
		for _, bad := range []string{"<script>", "@everyone", "[x]("} {
			if strings.Contains(s, bad) {
				t.Errorf("%s lets %q through:\n%s", name, bad, s)
			}
		}
	}
}

func TestCommentSaysWhatToDo(t *testing.T) {
	p := plan()
	for name, want := range map[string]string{"a": "Can merge now", "b": "Wait for #1", "c": "Needs a fix"} {
		if s := Comment(p, name); !strings.Contains(s, want) {
			t.Errorf("%s: no %q in\n%s", name, want, s)
		}
	}
}

func TestScanIssueIsSafeAndSteady(t *testing.T) {
	s := &model.Scan{Branch: "main", Packages: map[string]int{"npm": 3}, Files: [][]string{{"a.json"}, {"b`.json"}},
		Findings: []model.Finding{{Rule: "CVE-1", Level: model.Block, Title: "<script> @everyone", Detail: "x"}, {Rule: "CVE-2](http://evil)", Level: model.Warn, Title: "y"}}}
	md := ScanMarkdown(s)
	for _, bad := range []string{"<script>", "@everyone", "2](http://evil)"} {
		if strings.Contains(md, bad) {
			t.Errorf("lets %q through:\n%s", bad, md)
		}
	}
	if want := "1 known vulnerability to fix in the packages in use, and 1 less serious"; ScanTitle(s) != want {
		t.Error(ScanTitle(s))
	}
}
