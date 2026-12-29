// SPDX-License-Identifier: MIT

package render

import (
	_ "embed"
	"fmt"
	"html/template"
	"io"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/model"
)

// words says, for each kind of problem, what it would have meant once it was
// out. They are for somebody who does not read code, so they name no files.
var words = map[string]string{
	// what it does to a promise, or to what was asked for
	"criterion-fails":   "Part of what was asked for does not work",
	"criterion-other":   "Part of what was asked for is only shown by a test about something else",
	"criterion-vague":   "Part of what was asked for cannot be tested the way it is written",
	"criterion-already": "Its test passed before the change was made, so it does not show that the change works",
	"promise-dropped":   "It drops the test that kept an earlier promise",
	"promise-retested":  "It rewrites the test that keeps an earlier promise",
	"promise-unsure":    "Nobody can tell yet whether it still keeps an earlier promise",
	"ruling-untested":   "Nobody can tell yet whether it follows a decision that was already made",
	"ruling-changed":    "It changes a decision that somebody else made",
	"ruling-replaced":   "It replaces a decision that was already made",
	"edits-rules":       "It changes the rules that it is judged by",

	// what comes in with it
	"CUS101": "It uses a building block that it never says it needs",
	"CUS102": "It relies on a building block that does not exist. AI tools make such names up, and criminals register them to get their own code in",
	"CUS201": "It brings in a building block that came out so recently that nobody has had time to notice if it is harmful",
	"CUS202": "It brings in a building block that hardly anybody uses and nobody vouches for",
	"CUS204": "It brings in something that is known to be harmful",
	"CUS206": "It could fetch a stranger's code in place of the company's own",
	"CUS207": "It relies on a building block that cannot be found any more",
	"CUS301": "It brings in something that starts running on people's machines the moment it is installed",
	"CUS302": "Something it brings in now does something else the moment it is installed",
	"CUS401": "A tool that builds the product could be swapped for another without anybody noticing",
	"CUS402": "A stranger could get at the company's keys by sending in a change",
	"CUS404": "A building block is no longer the one that was checked before",

	// who can get in, and what they can get at
	"open-door":          "Anyone on the internet could use this part without signing in",
	"stopped-asking":     "It stops asking who somebody is, so anyone on the internet could use this part",
	"open-table":         "Anyone could read or change this data without signing in",
	"secret":             "A password or key would be there for everybody who can see the code",
	"secret-shown":       "A private key would be sent to everyone who opens the page",
	"known-secret":       "If one setting is ever forgotten, anyone could sign in as anybody",
	"written-password":   "There is a password in the code, and it works for everyone",
	"plain-password":     "Passwords would be kept in a way that anyone who gets at them can read",
	"open-cookie":        "A stolen page could take over somebody's account",
	"callers-choice":     "People could give themselves more rights than they should have",
	"open-to-every-site": "Any other website could act in the name of somebody who is signed in",
	"weak-random":        "Its secret codes can be guessed",
	"unchecked-host":     "It would not notice if somebody else answered in the place of the service it trusts",
	"unchecked-token":    "It would believe anybody's word about who they are",
	"sql-from-text":      "Somebody could type something into a form that reads or wipes the data",
	"shell-from-text":    "Somebody could type something that takes over the server",
	"runs-text":          "Somebody could send something that takes over the server",
	"unescaped-html":     "Somebody could put their own code on a page that others open",

	// what customers would see
	"side-effect":      "It changes something else as well, which nobody asked for",
	"behaviour":        "It gives different answers than before",
	"made-up":          "Some of the figures it shows are made up",
	"unfinished":       "Part of it only looks finished",
	"left-behind":      "Something that was only there to try things out would go out with it",
	"untranslated":     "People who use another language would see gaps",
	"unread-answer":    "When something goes wrong, people would see empty pages instead of being told",
	"hides-failure":    "When something goes wrong, nobody would be told",
	"goes-on":          "It says no, and then does it anyway",
	"not-awaited":      "It says that something is saved before it is",
	"late-answer":      "People who are quick could be shown the answer to an earlier question",
	"no-such-door":     "It asks for something that is not there, so that part would not work",
	"no-such-file":     "It asks for something that is not there, so that part would not work",
	"no-such-script":   "It asks for something that is not there, so that part would not work",
	"own-machine":      "It would only work on the computer of whoever wrote it",
	"server-only":      "The page would not open",
	"too-soon":         "The page would not open the first time",
	"empty-in-browser": "A setting would be missing on people's screens",
	"half-added":       "It is added in one place and forgotten in another",
	"half-changed":     "It is changed in one place and forgotten in another",
	"half-fixed":       "The mistake is put right in one place and left in another",
	"new-problem":      "On screen, something that worked before does not work now",

	// what happens to the service
	"drops-data":       "It throws data away for good",
	"needs-a-value":    "It would stop halfway on data that is already there",
	"edited-migration": "Some copies of the data would end up different from others",
	"conflict-left":    "It was put together by hand and left unfinished, so it would not run",
	"no-time-limit":    "If another service is slow, this would hang with it",
	"never-stopped":    "It would get slower the longer it runs",

	// what is not known
	"mutation":    "If this stopped working, nobody would be told: it can be broken on purpose, and every test still passes",
	"failtopass":  "Its tests prove nothing: they pass without the change too",
	"integrity":   "It switches off a check that was there to catch mistakes",
	"test-fails":  "Something that worked before does not work now",
	"commands":    "It does not get through the project's own checks",
	"test-edited": "It rewrites what an earlier test expected",
	"not-run":     "Its tests exist, but nothing runs them",
	"not-tried":   "Nobody has tried it on a screen yet",
	"unanswered":  "Nobody has tried every part of it on a screen yet",
	"unused-file": "Part of it is not used by anything yet",
}

// general is what is said about a kind of problem that has no words of its own.
var general = map[string]string{
	"security": "It brings in something from outside that is not safe to trust",
	"review":   "Something in it does not look right",
	"tests":    "Its tests do not show that it works",
	"effects":  "It changes something else as well, which nobody asked for",
	"trial":    "It did not work when it was tried",
	"tickets":  "It does not do all that was asked",
	"cluster":  "The servers would refuse to run it",
	"together": "It does not fit with the other changes",
	"rules":    "It changes the rules that it is judged by",
}

var (
	quoted   = regexp.MustCompile(`^(?:Breaks a (promise|ruling) already made, [^:]+: |Nothing shows [^:]+: )(.+)$`)
	figure   = regexp.MustCompile(`^\S+ says (.+?)\. Neither`)
	rated    = regexp.MustCompile(`^(\S+) \S+ has a known vulnerability, rated (\w+)`)
	runsOut  = regexp.MustCompile(` breaks at v([\d.]+)`)
	gaveNow  = regexp.MustCompile(`gave "?([$€£]?[\d][\d.,]*%?)"? and now gives "?([$€£]?[\d][\d.,]*%?)"?(?:[.;]|$)`)
	expected = regexp.MustCompile(`\(expected ([$€£]?\d[\d.,]*%?), got ([$€£]?\d[\d.,]*%?)\)`)
	together = regexp.MustCompile(`(?:stops being true|this test fails): (.+)$`)
)

// Plain says what a problem would have meant, in words for somebody who does
// not read code. Nothing is guessed: what a ticket said is quoted, and the rest
// is what that kind of problem always means.
func Plain(f model.Finding) string {
	s := words[f.Rule]
	if m := quoted.FindStringSubmatch(f.Title); m != nil {
		switch m[1] {
		case "promise":
			s = "This would no longer be true: " + quote(m[2])
		case "ruling":
			s = "It goes against a decision that was already made: " + quote(m[2])
		default:
			s = "Nothing shows that this part of what was asked for works: " + quote(m[2])
		}
		if strings.Contains(f.Detail, "also edits the test that guards it") {
			s += ". It also rewrote the test that would have caught it, so every test was green"
		}
	} else if m := figure.FindStringSubmatch(f.Title); m != nil {
		s = "What was asked for says " + m[1] + ". What was made says something else"
	} else if m := rated.FindStringSubmatch(f.Title); m != nil {
		s = "It brings in a building block with a known security hole, rated " + m[2]
	} else if m := runsOut.FindStringSubmatch(f.Title); m != nil {
		s = "It would stop working when the servers move to version " + m[1]
	} else if f.Check == "trial" && s == "" {
		s = "It was tried on a screen, and it did not work: " + quote(f.Title)
	}
	if m := gaveNow.FindStringSubmatch(f.Detail); m != nil && (f.Rule == "side-effect" || f.Rule == "behaviour") {
		s += ". One result was " + m[1] + " and is now " + m[2]
	}
	if s == "" {
		if s = general[f.Check]; s == "" {
			s = "Something in it is not right"
		}
	}
	return s + "."
}

// quote puts words that came from people between quotation marks.
func quote(s string) string {
	return "“" + upper(strings.TrimSuffix(strings.TrimSpace(s), ".")) + "”"
}

// said is one change on the page, and what would have happened.
type said struct {
	PR   *model.PR
	Text string
	More int
	rank int
}

// Title is what the change is called, without the ticket's number.
func (s said) Title() string { return ref2(s.PR) }

// rank puts first what a company would least like to read in the paper.
func rank(f model.Finding) int {
	switch {
	case f.Rule == "promise-broken" || f.Rule == "ruling-broken":
		return 0
	case f.Check == "security" || f.Check == "review":
		return 1
	case f.Check == "trial" || f.Check == "cluster":
		return 2
	case f.Check == "tickets":
		return 3
	}
	return 4
}

type summaryPlan struct {
	*model.Plan
	Head, Sub, Took    string
	Marks              []string
	Stopped, Held, Out []said
}

//go:embed summary.html
var summaryHTML string

// Summary writes one page about the same plans for somebody who runs the
// company and does not read code: what was stopped, and what it would have meant.
func Summary(w io.Writer, plans []*model.Plan) error {
	var all []summaryPlan
	for _, p := range plans {
		s := summaryPlan{Plan: p, Took: took(p.Seconds)}
		for _, x := range p.In(model.Merge) {
			pr := p.PR(x.Name)
			out := said{PR: pr}
			for _, f := range pr.Problems(model.Warn) {
				if f.Rule == "side-effect" && gaveNow.MatchString(f.Detail) {
					out.Text = Plain(f)
					break
				}
			}
			s.Out, s.Marks = append(s.Out, out), append(s.Marks, "go")
		}
		for _, x := range p.In(model.Hold) {
			s.Held, s.Marks = append(s.Held, said{PR: p.PR(x.Name), Text: held(p, x)}), append(s.Marks, "wait")
		}
		for _, x := range p.In(model.Fix) {
			pr := p.PR(x.Name)
			fs := append(pr.Problems(model.Block), pr.Problems(model.Open)...)
			one := said{PR: pr, Text: "It does not fit with the other changes.", More: max(len(fs)-1, 0), rank: 9}
			if len(fs) > 0 {
				one.Text, one.rank = Plain(fs[0]), rank(fs[0])
			}
			s.Stopped, s.Marks = append(s.Stopped, one), append(s.Marks, "stop")
		}
		sort.SliceStable(s.Stopped, func(i, j int) bool { return s.Stopped[i].rank < s.Stopped[j].rank })
		s.Head, s.Sub = counted(len(p.PRs), len(s.Out), len(s.Held), len(s.Stopped))
		all = append(all, s)
	}
	f4, f7 := Fonts()
	t, err := template.New("summary").Funcs(template.FuncMap{
		"when": func(t time.Time) string { return t.Format("2 January 2006") },
	}).Parse(summaryHTML)
	if err != nil {
		return err
	}
	return t.Execute(w, map[string]any{"Plans": all, "F4": template.CSS(f4), "F7": template.CSS(f7)})
}

func counted(all, out, held, stopped int) (head, sub string) {
	switch {
	case all == 0:
		return "No changes are waiting.", ""
	case stopped == 0 && held == 0:
		return fmt.Sprintf("%s safe to go.", are(all, "change")), ""
	case stopped == 0:
		head = "Nothing had to be stopped."
	default:
		verb := "were"
		if stopped == 1 {
			verb = "was"
		}
		head = fmt.Sprintf("%d of %s %s stopped before going out.", stopped, plural(all, "change"), verb)
	}
	sub = fmt.Sprintf("%s safe to go now.", are(out, ""))
	if out == 0 {
		sub = "None is safe to go yet."
	}
	if held > 0 {
		sub += fmt.Sprintf(" %s waiting for another change.", are(held, ""))
	}
	return head, sub
}

// are says "3 changes are" or "1 is".
func are(n int, what string) string {
	s := fmt.Sprint(n)
	if what != "" {
		s = plural(n, what)
	}
	if n == 1 {
		return s + " is"
	}
	return s + " are"
}

// held says why a change that is fine alone has to wait.
func held(p *model.Plan, s model.Slot) string {
	m := together.FindStringSubmatch(s.Reason)
	if m == nil {
		return "It has to wait for another change."
	}
	with := "the ones before it"
	if pr := p.PR(s.WaitFor); pr != nil {
		with = "“" + ref2(pr) + "”"
	}
	out := "Fine alone. Together with " + with + ", this would no longer be true: " + quote(m[1]) + "."
	for _, c := range p.Conflicts {
		if m := expected.FindStringSubmatch(c.Detail); m != nil && c.Hard && (c.A == s.Name && c.B == s.WaitFor || c.B == s.Name && c.A == s.WaitFor) {
			return out + " It would say " + m[2] + " where it should say " + m[1] + "."
		}
	}
	return out
}

// ref2 is a title without the ticket numbers behind it.
func ref2(pr *model.PR) string {
	return strings.TrimSpace(regexp.MustCompile(`\s*\([A-Z][A-Z0-9]*-[\d.]+\)\s*$`).ReplaceAllString(pr.Title, ""))
}

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

func took(s float64) string {
	d := time.Duration(s * float64(time.Second)).Round(time.Second)
	switch {
	case s <= 0:
		return ""
	case d < time.Minute:
		return plural(max(int(d.Seconds()), 1), "second")
	case d < time.Hour:
		if r := int(d.Seconds()) % 60; r > 0 {
			return plural(int(d.Minutes()), "minute") + " and " + plural(r, "second")
		}
		return plural(int(d.Minutes()), "minute")
	}
	return plural(int(d.Hours()), "hour") + " and " + plural(int(d.Minutes())%60, "minute")
}
