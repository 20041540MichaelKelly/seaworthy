// SPDX-License-Identifier: MIT

// Package model holds the one vocabulary everything is reported in.
package model

import (
	"sort"
	"strings"
	"time"
)

// Level says what a finding asks for.
type Level string

const (
	Block Level = "block" // must be fixed or waived before merge
	Warn  Level = "warn"  // a person should look
	Open  Level = "open"  // it could not be settled; not proven until it is
	Info  Level = "info"
)

// Status is the outcome of one check, or of a whole pull request.
type Status string

const (
	Pass    Status = "pass"
	Warned  Status = "warn"
	Blocked Status = "block"
	Unknown Status = "unknown" // the check could not finish; never counted as a pass
	Waiting Status = "wait"    // sound alone, but another has to go first
	Skipped Status = "skip"    // nothing in this change for the check to judge
)

// Finding is one problem, whichever tool found it.
type Finding struct {
	Check  string   `json:"check"`
	Rule   string   `json:"rule"`
	Aka    []string `json:"aka,omitempty"` // other names a waiver may use, such as a second advisory number
	Level  Level    `json:"level"`
	File   string   `json:"file,omitempty"`
	Line   int      `json:"line,omitempty"`
	Title  string   `json:"title"`
	Detail string   `json:"detail,omitempty"`
	Fix    string   `json:"fix,omitempty"`
	Waived string   `json:"waived,omitempty"` // why, by whom and until when
}

// Check is the answer to one question about one pull request. It may draw on
// several tools, and on what the other checks found.
type Check struct {
	Name     string    `json:"name"`
	Mode     string    `json:"mode"` // block or warn, from policy
	Status   Status    `json:"status"`
	Summary  string    `json:"summary"`
	Findings []Finding `json:"findings,omitempty"`
	Seconds  float64   `json:"seconds"`

	// Security only.
	Cures []string `json:"cures,omitempty"` // serious known problems this change gets rid of

	// Set when it is not proven, and asking again would give the same answer.
	Final bool `json:"-"`

	// What this check could not see.
	Blind []string `json:"blind,omitempty"`

	// Rules only: what sort of change it is, such as frontend or full stack.
	Kind string `json:"kind,omitempty"`

	// Trial only: folders holding the evidence of each run.
	Evidence []string `json:"evidence,omitempty"`

	// Tickets only.
	Claims []Claim `json:"claims,omitempty"` // what the ticket asked for, and whether it is shown
	Kept   []Claim `json:"kept,omitempty"`   // promises already on the base branch
	Basis  string  `json:"basis,omitempty"`  // hash of the criteria it was judged against
}

// Checks in the order they are reported, and the question each one answers.
var Questions = []struct{ Name, Ask string }{
	{"security", "Is what it brings in safe?"},
	{"review", "What would a careful reviewer spot?"},
	{"tests", "Do its tests prove it works?"},
	{"effects", "What else did it change?"},
	{"trial", "Does it work when it is really run?"},
	{"tickets", "Does it do what was asked, and keep what was promised?"},
	{"cluster", "Will the cluster run it?"},
	{"together", "Does it fit with the rest?"},
}

// Claim is one acceptance criterion and what the evidence says about it.
type Claim struct {
	ID    string `json:"id"`
	Text  string `json:"text"`
	State string `json:"state"` // see the constants below
}

// States of a claim.
const (
	Shown  = "shown"   // a test passes, and failed before this change
	ByHand = "by hand" // a person tried it on this commit
	Tried  = "tried"   // shown by running the old and new versions side by side
	Doubt  = "doubt"   // there is a test, but it does not settle it
	Absent = "absent"  // nothing shows it
	Broken = "broken"  // its test fails
	Kept   = "kept"    // a promise that still holds
	Unsure = "unsure"  // a promise whose test could not be run on the new code
)

// PR is one candidate change: a pull request, or a local branch.
type PR struct {
	Name    string    `json:"name"` // branch name
	Number  int       `json:"number,omitempty"`
	Title   string    `json:"title"`
	Author  string    `json:"author,omitempty"`
	URL     string    `json:"url,omitempty"`
	Head    string    `json:"head"`
	Opened  time.Time `json:"opened"`
	Verdict Status    `json:"verdict"`
	Checks  []Check   `json:"checks"`
	Again   bool      `json:"again,omitempty"` // unchanged since an earlier run, so only security was looked up again
	Quick   bool      `json:"quick,omitempty"` // only what can be answered without running anything
}

// Report is what `check` writes for one pull request.
type Report struct {
	Schema int       `json:"schema"`
	Base   string    `json:"base"`
	Policy string    `json:"policy"` // hash of the policy it was judged by
	At     time.Time `json:"at"`     // advisories are published daily, so a result goes stale
	PR     PR        `json:"pr"`
}

// Decide settles the check's status from its findings and mode.
func (c *Check) Decide() {
	if c.Status == Unknown || c.Status == Skipped {
		return
	}
	c.Status = Pass
	open := false
	for _, f := range c.Findings {
		switch {
		case f.Waived != "" || f.Level == Info:
		case f.Level == Block && c.Mode == "block":
			c.Status = Blocked
			return
		case f.Level == Open:
			open = true
		default:
			c.Status = Warned
		}
	}
	if open {
		c.Status = Unknown
	}
}

// Settle derives the pull request's verdict from its checks. One that could
// not finish leaves the verdict unknown: silence is never a pass.
func (p *PR) Settle() {
	p.Verdict = Pass
	unknown := false
	for _, c := range p.Checks {
		switch {
		case c.Status == Blocked:
			p.Verdict = Blocked
			return
		case c.Status == Unknown && c.Mode == "block":
			unknown = true
		case c.Status == Warned || c.Status == Unknown:
			p.Verdict = Warned
		}
	}
	if unknown {
		p.Verdict = Unknown
	}
}

// weight puts a decision that no longer holds before a broken test, and a
// broken test before one that could be stricter.
func (f Finding) weight() int {
	switch {
	case f.Rule == "promise-broken" || f.Rule == "criterion-fails" || f.Rule == "edits-rules" || strings.HasPrefix(f.Rule, "ruling-") || f.Check == "security":
		return 0
	case f.Rule == "mutation" || f.Rule == "failtopass" || f.Rule == "integrity":
		return 2
	}
	return 1
}

// Problems lists findings that count, most serious first.
func (p *PR) Problems(l Level) []Finding {
	var out []Finding
	for _, c := range p.Checks {
		for _, f := range c.Findings {
			if f.Waived != "" {
				continue
			}
			lv := f.Level
			if lv != Info && c.Mode != "block" {
				lv = Warn
			}
			if lv == l {
				out = append(out, f)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].weight() < out[j].weight() })
	return out
}

// Ready reports whether the change may enter the merge plan.
func (p *PR) Ready() bool { return p.Verdict == Pass || p.Verdict == Warned }

// Conflict is something two pull requests do to each other.
type Conflict struct {
	A      string `json:"a"`
	B      string `json:"b"`
	Hard   bool   `json:"hard"` // they cannot both merge as they stand
	Kind   string `json:"kind"`
	Title  string `json:"title"`
	Detail string `json:"detail,omitempty"`
}

// Place is where a pull request ends up in the plan.
type Place string

const (
	Merge Place = "merge" // safe now, in the order given
	Hold  Place = "hold"  // fine alone, but must wait for another
	Fix   Place = "fix"   // blocked by its own findings
)

// Slot is one pull request's place in the plan.
type Slot struct {
	Name    string  `json:"name"`
	Place   Place   `json:"place"`
	Order   int     `json:"order,omitempty"`
	WaitFor string  `json:"waitFor,omitempty"`
	Reason  string  `json:"reason,omitempty"`
	Proof   string  `json:"proof,omitempty"`
	Seconds float64 `json:"seconds,omitempty"`
}

// Plan is the whole picture: what can merge now, in what order, and why not the rest.
type Plan struct {
	Schema    int        `json:"schema"`
	Repo      string     `json:"repo"`
	Base      string     `json:"base"`
	BaseSHA   string     `json:"baseSHA"`
	At        time.Time  `json:"at"`
	Policy    string     `json:"policy"`
	PRs       []PR       `json:"prs"`
	Conflicts []Conflict `json:"conflicts"`
	Slots     []Slot     `json:"slots"`
	Pairs     int        `json:"pairs"`    // pairs that were compared
	Verify    []string   `json:"verify"`   // commands run after each merge
	Verified  bool       `json:"verified"` // every step was merged and those commands passed
	Tree      string     `json:"tree,omitempty"`
	Notes     []string   `json:"notes,omitempty"`
	Seconds   float64    `json:"seconds"`
	Tickets   []Ticket   `json:"tickets,omitempty"`
}

// Ticket is one ticket seen across every open pull request.
type Ticket struct {
	Key   string `json:"key"`
	Title string `json:"title"`
	URL   string `json:"url,omitempty"`
	Lines []Line `json:"lines"`
}

// Line is one criterion on a ticket and where it has got to.
type Line struct {
	ID    string `json:"id"`
	Text  string `json:"text"`
	Done  bool   `json:"done"`  // true once the plan merges
	State string `json:"state"` // in words
	PR    string `json:"pr,omitempty"`
}

// Kind is what sort of change it is, such as frontend or full stack.
func (p *PR) Kind() string {
	if c := p.Check("rules"); c != nil {
		return c.Kind
	}
	return ""
}

// Check returns one check's result, or nil.
func (p *PR) Check(name string) *Check {
	for i := range p.Checks {
		if p.Checks[i].Name == name {
			return &p.Checks[i]
		}
	}
	return nil
}

func (p *Plan) PR(name string) *PR {
	for i := range p.PRs {
		if p.PRs[i].Name == name {
			return &p.PRs[i]
		}
	}
	return nil
}

func (p *Plan) Slot(name string) *Slot {
	for i := range p.Slots {
		if p.Slots[i].Name == name {
			return &p.Slots[i]
		}
	}
	return nil
}

// In returns the slots of one kind, in merge order.
func (p *Plan) In(pl Place) []Slot {
	var out []Slot
	for _, s := range p.Slots {
		if s.Place == pl {
			out = append(out, s)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Order < out[j].Order })
	return out
}

// Scan is every known problem in the packages a branch has locked.
type Scan struct {
	Schema   int            `json:"schema"`
	Repo     string         `json:"repo"`
	Branch   string         `json:"branch"`
	Commit   string         `json:"commit"`
	At       time.Time      `json:"at"`
	Packages map[string]int `json:"packages"` // how many, by ecosystem
	Findings []Finding      `json:"findings"`
	Files    [][]string     `json:"files"`           // the lockfiles behind each finding
	Doors    []Finding      `json:"doors,omitempty"` // ways into the app that do not ask who is calling
}

// Open counts the ways in that nobody has accepted.
func (s *Scan) Open() (n int) {
	for _, f := range s.Doors {
		if f.Waived == "" {
			n++
		}
	}
	return
}

// Count says how many findings are serious enough to block, and how many are not.
func (s *Scan) Count() (serious, other int) {
	for _, f := range s.Findings {
		switch {
		case f.Waived != "":
		case f.Level == Block:
			serious++
		default:
			other++
		}
	}
	return
}
