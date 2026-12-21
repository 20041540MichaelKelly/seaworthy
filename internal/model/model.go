// Package model holds the one vocabulary every tool's output is translated into.
package model

import (
	"sort"
	"time"
)

// Level says what a finding asks for.
type Level string

const (
	Block Level = "block" // must be fixed or waived before merge
	Warn  Level = "warn"  // a person should look
	Info  Level = "info"
)

// Status is the outcome of one gate, or of a whole pull request.
type Status string

const (
	Pass    Status = "pass"
	Warned  Status = "warn"
	Blocked Status = "block"
	Unknown Status = "unknown" // the gate could not finish; never counted as a pass
	Skipped Status = "skip"    // nothing in this change for the gate to judge
)

// Finding is one problem, whichever tool found it.
type Finding struct {
	Gate   string `json:"gate"`
	Rule   string `json:"rule"`
	Level  Level  `json:"level"`
	File   string `json:"file,omitempty"`
	Line   int    `json:"line,omitempty"`
	Title  string `json:"title"`
	Detail string `json:"detail,omitempty"`
	Fix    string `json:"fix,omitempty"`
	Waived string `json:"waived,omitempty"` // why, by whom and until when
}

// Gate is one tool's result on one pull request.
type Gate struct {
	Name     string    `json:"name"`
	Mode     string    `json:"mode"` // block or warn, from policy
	Status   Status    `json:"status"`
	Summary  string    `json:"summary"`
	Findings []Finding `json:"findings,omitempty"`
	Seconds  float64   `json:"seconds"`

	// Only the criteria gate fills these in.
	Claims []Claim `json:"claims,omitempty"` // what the ticket asked for, and whether it is shown
	Kept   []Claim `json:"kept,omitempty"`   // promises already on the base branch
	Basis  string  `json:"basis,omitempty"`  // hash of the criteria it was judged against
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
	Doubt  = "doubt"   // there is a test, but it does not settle it
	Absent = "absent"  // nothing shows it
	Broken = "broken"  // its test fails
	Kept   = "kept"    // a promise that still holds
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
	Gates   []Gate    `json:"gates"`
}

// Report is what `check` writes for one pull request.
type Report struct {
	Schema int    `json:"schema"`
	Base   string `json:"base"`
	Policy string `json:"policy"` // hash of the policy it was judged by
	PR     PR     `json:"pr"`
}

// Decide settles the gate's status from its findings and mode.
func (g *Gate) Decide() {
	if g.Status == Unknown || g.Status == Skipped {
		return
	}
	g.Status = Pass
	for _, f := range g.Findings {
		if f.Waived != "" || f.Level == Info {
			continue
		}
		if f.Level == Block && g.Mode == "block" {
			g.Status = Blocked
			return
		}
		g.Status = Warned
	}
}

// Settle derives the pull request's verdict from its gates. A gate that could
// not finish leaves the verdict unknown: silence is never a pass.
func (p *PR) Settle() {
	p.Verdict = Pass
	unknown := false
	for _, g := range p.Gates {
		switch {
		case g.Status == Blocked:
			p.Verdict = Blocked
			return
		case g.Status == Unknown && g.Mode == "block":
			unknown = true
		case g.Status == Warned || g.Status == Unknown:
			p.Verdict = Warned
		}
	}
	if unknown {
		p.Verdict = Unknown
	}
}

// Problems lists findings that count, most serious first.
func (p *PR) Problems(l Level) []Finding {
	var out []Finding
	for _, g := range p.Gates {
		for _, f := range g.Findings {
			if f.Waived != "" {
				continue
			}
			lv := f.Level
			if lv == Block && g.Mode != "block" {
				lv = Warn
			}
			if lv == l {
				out = append(out, f)
			}
		}
	}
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
	Pairs     int        `json:"pairs"`    // pairs Clash compared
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

// Gate returns one gate's result, or nil.
func (p *PR) Gate(name string) *Gate {
	for i := range p.Gates {
		if p.Gates[i].Name == name {
			return &p.Gates[i]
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
