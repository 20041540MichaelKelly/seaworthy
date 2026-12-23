// SPDX-License-Identifier: MIT

package planner

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/20041540MichaelKelly/seaworthy/internal/model"
	"github.com/20041540MichaelKelly/seaworthy/internal/ruling"
)

// rule stores a ruling that f(args) gives an answer, and writes its test.
func (r *repo) rule(key, fn, args, gives, says, replaces string) {
	r.t.Helper()
	var a []json.RawMessage
	if err := json.Unmarshal([]byte(args), &a); err != nil {
		r.t.Fatal(err)
	}
	s := &ruling.Set{Key: key, Task: "Task for " + key, Place: ruling.Place{File: "src/" + fn + ".mjs", Function: fn}, Rulings: []ruling.Ruling{
		{N: 1, Question: "Q?", Says: says, Given: "an input", Args: a, Answer: ruling.Answer{Gives: json.RawMessage(gives)}, Shown: gives, By: "Mia", On: "2026-01-01", Replaces: replaces}}}
	if _, err := ruling.Save(r.dir, s); err != nil {
		r.t.Fatal(err)
	}
}

func (r *repo) edit(p, old, now string) {
	r.t.Helper()
	b, err := os.ReadFile(filepath.Join(r.dir, p))
	if err != nil || !strings.Contains(string(b), old) {
		r.t.Fatalf("%s has no %q (%v)", p, old, err)
	}
	r.write(p, strings.ReplaceAll(string(b), old, now))
}

func TestRulingsAreHeldTo(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("needs node")
	}
	r := newRepo(t, `{"checks":{"effects":"warn","trial":"off"}}`) // no tickets: rulings need none
	r.write("package.json", `{"type":"module","scripts":{"test":"node --test"}}`)
	r.write("src/cap.mjs", "export const cap = (n) => n < 3;\n")
	r.rule("RULING-1", "cap", `[3]`, `false`, "Three is the most", "")
	r.commit("base")
	test := "src/cap.ruling-1.test.mjs"
	ways := map[string]func(){
		"apart": func() { r.write("notes.md", "x") },
		"breaks, and edits the test": func() {
			r.edit("src/cap.mjs", "n < 3", "n <= 3")
			r.edit(test, "false)", "true)")
		},
		"changes the ruling": func() {
			r.edit("src/cap.mjs", "n < 3", "n <= 3")
			r.edit(test, "false)", "true)")
			r.edit(".precedent/RULING-1.json", `"gives": false`, `"gives": true`)
		},
		"drops it": func() {
			r.edit("src/cap.mjs", "n < 3", "n <= 3")
			os.Remove(filepath.Join(r.dir, test))
			os.RemoveAll(filepath.Join(r.dir, ".precedent"))
		},
		"enters a new one": func() {
			r.write("src/late.mjs", "export const late = (h) => h >= 22;\n")
			r.rule("RULING-2", "late", `[22]`, `true`, "Ten is already late", "")
		},
		"forgets what was ruled": func() {
			r.write("src/slow.mjs", "export const slow = (ms) => ms > 800;\n")
			r.rule("RULING-3", "slow", `[800]`, `true`, "800 is already slow", "")
		},
		"gives it another name": func() {
			r.edit("src/cap.mjs", "cap", "limit")
			r.edit(test, "{ cap }", "{ limit }")
			r.edit(test, "await cap(", "await limit(")
		},
		"hides a break behind a name": func() {
			r.edit("src/cap.mjs", "cap = (n) => n < 3", "limit = (n) => n <= 3")
			r.edit(test, "{ cap }", "{ limit }")
			r.edit(test, "await cap(", "await limit(")
			r.edit(test, "false)", "true)")
		},
		"is only a manner of speaking, ruling-7": func() { r.write("other.md", "x") },
		"kept, says a ruling that borrows the number": func() {
			r.edit("src/cap.mjs", "n < 3", "n <= 3")
			r.write("src/yes.mjs", "export const yes = () => true;\n")
			r.rule("RULING-5", "yes", `[]`, `true`, "Fine", "")
			r.edit(test, "false)", "true)")
			r.edit(".precedent/RULING-5.json", `"says": "Fine"`, `"says": "[RULING-1.1] Three is the most"`)
			r.edit("src/yes.ruling-5.test.mjs", "] Fine", "] [RULING-1.1] Three is the most")
		},
		"juries can decide again": func() {
			r.edit("src/cap.mjs", "n < 3", "n <= 3")
			r.rule("RULING-4", "cap", `[3]`, `true`, "Three is allowed", "RULING-1.1")
		},
	}
	var names []string
	for n := range ways {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		r.git("checkout", "-qb", strings.NewReplacer(" ", "-", ",", "").Replace(name))
		ways[name]()
		r.commit(name)
		r.git("checkout", "-q", "main")
	}
	p := r.plan()
	for _, w := range []struct {
		name, reason string
		place        model.Place
		rules        string // what the tickets check found
	}{
		{"apart", "", model.Merge, ""},
		{"breaks-and-edits-the-test", "Breaks a ruling already made, RULING-1.1: Three is the most", model.Fix, "ruling-broken"},
		{"changes-the-ruling", "Rewrites a ruling already made, RULING-1.1", model.Fix, "ruling-broken ruling-changed"},
		{"drops-it", "", model.Fix, "ruling-broken ruling-changed"},
		{"enters-a-new-one", "", model.Merge, ""},
		{"forgets-what-was-ruled", "Does not do what was ruled, RULING-3.1: 800 is already slow", model.Fix, "ruling-broken"},
		{"gives-it-another-name", "", model.Merge, "ruling-astray"},
		{"hides-a-break-behind-a-name", "RULING-1.1", model.Fix, "ruling-astray ruling-broken"},
		{"is-only-a-manner-of-speaking-ruling-7", "", model.Merge, ""},
		{"kept-says-a-ruling-that-borrows-the-number", "RULING-1.1", model.Fix, "ruling-broken ruling-unreadable"},
		{"juries-can-decide-again", "", model.Merge, "ruling-replaced"},
	} {
		pr := p.PR(w.name)
		if pr == nil {
			t.Fatal("no", w.name)
		}
		s := p.Slot(w.name)
		found := map[string]bool{}
		all := ""
		if c := pr.Check("tickets"); c != nil {
			for _, f := range c.Findings {
				found[f.Rule] = true
				all += f.Title + " | " + f.Detail + "\n"
			}
			all += c.Summary
		}
		want := strings.Fields(w.rules)
		ok := len(found) == len(want)
		for _, x := range want {
			ok = ok && found[x]
		}
		// Two of them edit the same line, so git holds one back. That is not a fault of either.
		if (s.Place == model.Fix) != (w.place == model.Fix) || !ok || !strings.Contains(all, w.reason) {
			t.Errorf("%s: %s (want %s), found %v (want %s), %s\n%s", w.name, s.Place, w.place, found, w.rules, s.Reason, all)
		}
	}
	lines := ""
	for _, k := range p.Tickets {
		for _, l := range k.Lines {
			lines += l.ID + " " + l.State + "\n"
		}
	}
	if !strings.Contains(lines, "RULING-2.1 shown by a test, and can merge now") {
		t.Errorf("the new ruling is not among the tickets:\n%s", lines)
	}
}
