package render

import (
	"bytes"
	"strings"
	"testing"

	"github.com/20041540MichaelKelly/seaworthy/internal/model"
)

func plan() *model.Plan {
	evil := "<script>alert(1)</script> @everyone | [x](http://evil)"
	gate := func(s model.Status, fs ...model.Finding) []model.Gate {
		return []model.Gate{{Name: "customs", Mode: "block", Status: s, Summary: evil, Findings: fs}}
	}
	p := &model.Plan{Schema: 1, Repo: "club", Base: "main", BaseSHA: "0123456789", Verify: []string{"npm test"}, Verified: true,
		PRs: []model.PR{
			{Name: "a", Number: 1, Title: evil, Head: "abcdef123", Verdict: model.Pass, Gates: gate(model.Pass), URL: "javascript:alert(1)"},
			{Name: "b", Number: 2, Title: "B", Head: "bbcdef123", Verdict: model.Pass, Gates: gate(model.Pass)},
			{Name: "c", Number: 3, Title: "C", Head: "cbcdef123", Verdict: model.Blocked, Gates: gate(model.Blocked, model.Finding{Gate: "customs", Rule: "R", Level: model.Block, File: "x`y", Line: 2, Title: evil})},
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
