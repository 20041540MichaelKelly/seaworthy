// SPDX-License-Identifier: MIT

package checks

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/criteria"
	"github.com/20041540MichaelKelly/seaworthy/internal/model"
	"github.com/20041540MichaelKelly/seaworthy/internal/policy"
)

// A tiny test runner: every line of a test file is "name=text", and passes
// when code.txt holds that text.
const runner = `echo '<testsuites>'
for f in tests/*.test.js; do [ -e "$f" ] || continue; while IFS='=' read -r n v; do
if grep -q "$v" code.txt; then echo "<testcase name=\"$n\"/>"; else echo "<testcase name=\"$n\"><failure/></testcase>"; fi; done < "$f"; done
echo '</testsuites>'
`

func TestTickets(t *testing.T) {
	base := map[string]string{"run.sh": runner, "code.txt": "no betting\n", "tests/old.test.js": "[ADS-1.1] no betting ads=no betting\n"}
	book := func(lines ...string) criteria.Book {
		b, err := criteria.File{Tickets: []criteria.FileTicket{{Key: "ADS-2", Title: "T", Criteria: lines}}}.Book()
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	for _, c := range []struct {
		name    string
		change  map[string]string
		book    criteria.Book
		about   string
		status  model.Status
		rules   string
		mutate  func(*policy.Tickets)
		hand    string // criteria.md, with HEAD filled in
		claimed string // states of the claims
	}{
		{name: "shown", change: map[string]string{"code.txt": "no betting\nwait 800\n", "tests/new.test.js": "[ADS-2.1] wait after pause=wait 800\n"}, book: book("Wait 800 ms after a pause"), claimed: "shown"},
		{name: "nothing shows it", change: map[string]string{"code.txt": "no betting\nmore\n"}, book: book("Captions stay on"), status: model.Blocked, rules: "criterion-absent", claimed: "absent"},
		{name: "its test fails", change: map[string]string{"tests/new.test.js": "[ADS-2.1] captions=captions\n"}, book: book("Captions stay on"), status: model.Blocked, rules: "criterion-fails", claimed: "broken"},
		{name: "true before as well", change: map[string]string{"code.txt": "no betting\nmore\n", "tests/new.test.js": "[ADS-2.1] captions stay=betting\n"}, book: book("Captions stay on"), status: model.Warned, rules: "criterion-already", claimed: "doubt"},
		{name: "strict", change: map[string]string{"code.txt": "no betting\nmore\n", "tests/new.test.js": "[ADS-2.1] captions stay=betting\n"}, book: book("Captions stay on"), status: model.Blocked, rules: "criterion-already", claimed: "doubt", mutate: func(g *policy.Tickets) { g.Strict = true }},
		{name: "wrong figure", change: map[string]string{"code.txt": "no betting\nwait 8000\n", "tests/new.test.js": "'[ADS-2.1] wait 800 ms'=wait 8000\n"}, book: book("Wait 800 ms after a pause"), status: model.Warned, rules: "criterion-figure", claimed: "doubt"},
		{name: "unrelated test", change: map[string]string{"code.txt": "no betting\nx\n", "tests/new.test.js": "[ADS-2.1] adds prices=^x\n"}, book: book("Captions stay on"), status: model.Warned, rules: "criterion-other", claimed: "doubt"},
		{name: "promise broken and its test edited", change: map[string]string{"code.txt": "betting welcome\n", "tests/old.test.js": "[ADS-1.1] no betting ads=betting\n"}, about: "x", status: model.Blocked, rules: "promise-broken"},
		{name: "promise's test deleted", change: map[string]string{"tests/old.test.js": "something else=betting\n"}, about: "x", status: model.Blocked, rules: "promise-dropped"},
		{name: "the ticket replaces the promise", change: map[string]string{"code.txt": "betting welcome\n", "tests/old.test.js": "[ADS-2.1] betting ads allowed=welcome\n"}, book: book("Betting ads are allowed (replaces ADS-1.1)"), claimed: "shown"},
		{name: "ticket not supplied", change: map[string]string{"code.txt": "no betting\nmore\n"}, status: model.Unknown},
		{name: "not on the ticket", change: map[string]string{"code.txt": "no betting\nmore\n"}, book: book("Captions stay on"), about: "ADS-2.7", status: model.Blocked, rules: "not-on-ticket"},
		{name: "ticket with no criteria", change: map[string]string{"code.txt": "no betting\nmore\n"}, book: book(), status: model.Warned, rules: "no-criteria"},
		{name: "no ticket", change: map[string]string{"code.txt": "no betting\nmore\n"}, about: "tidy up"},
		{name: "a ticket is required", change: map[string]string{"code.txt": "no betting\nmore\n"}, about: "tidy up", status: model.Blocked, rules: "no-ticket", mutate: func(g *policy.Tickets) { g.Needed = true }},
		{name: "tried by hand", change: map[string]string{"code.txt": "no betting\nmore\n"}, book: book("Captions stay on"), hand: "Commit: HEAD\n- ADS-2.1: PASS on a real TV\n", claimed: "by hand"},
		{name: "tried by hand on another commit", change: map[string]string{"code.txt": "no betting\nmore\n"}, book: book("Captions stay on"), hand: "Commit: 0000000\n- ADS-2.1: PASS\n", status: model.Blocked, rules: "criterion-absent", claimed: "absent"},
		{name: "the runner reports nothing", change: map[string]string{"run.sh": "echo all good\n"}, book: book("Captions stay on"), status: model.Unknown},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, sha := history(t, base, c.change)
			g := &policy.Tickets{Projects: []string{"ADS"}}
			if c.mutate != nil {
				c.mutate(g)
			}
			x := Context{Repo: r, Base: sha[0], Head: sha[1], Policy: &policy.Policy{Minutes: 1, Tickets: g, Results: &policy.Results{Run: "sh run.sh"}, Checks: map[string]string{"tickets": "block"}}, Now: time.Now(), Tickets: c.book, About: c.about}
			if c.about == "" {
				x.About = "ADS-2"
			}
			if c.hand != "" {
				x.QA = t.TempDir()
				os.WriteFile(filepath.Join(x.QA, "criteria.md"), []byte(strings.ReplaceAll(c.hand, "HEAD", sha[1])), 0o644)
			}
			files, _ := r.Changed(sha[0], sha[1])
			got := tickets(&evidence{Context: x, files: files})
			got.Mode = "block"
			got.Decide()
			var rules, states []string
			for _, f := range got.Findings {
				rules = append(rules, f.Rule)
			}
			for _, s := range got.Claims {
				states = append(states, s.State)
			}
			want := c.status
			if want == "" {
				want = model.Pass
			}
			if got.Status != want || strings.Join(rules, " ") != c.rules || strings.Join(states, " ") != c.claimed {
				t.Errorf("status %s (want %s), rules %v (want %q), claims %v (want %q): %s", got.Status, want, rules, c.rules, states, c.claimed, got.Summary)
			}
		})
	}
}
