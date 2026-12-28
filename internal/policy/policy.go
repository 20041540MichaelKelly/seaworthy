// SPDX-License-Identifier: MIT

// Package policy reads seaworthy.json: one file that says how strict each check
// is, and which findings have been knowingly accepted. Most of it has a default.
package policy

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/model"
	"github.com/20041540MichaelKelly/seaworthy/internal/vuln"
)

// File is the policy's name in a repository.
const File = "seaworthy.json"

// Tickets turns acceptance criteria on.
type Tickets struct {
	Projects []string `json:"projects"`         // ticket prefixes, such as ADS
	Needed   bool     `json:"needed,omitempty"` // every pull request must name one
	Strict   bool     `json:"strict,omitempty"` // doubts block too
}

// Kubernetes turns the cluster check on.
type Kubernetes struct {
	From  string   `json:"from"`
	To    string   `json:"to"`
	Paths []string `json:"paths,omitempty"`
}

// Results says how to get each test's outcome. Detected for common runners.
type Results struct {
	Run  string `json:"run"`            // prints JUnit XML or go test -json
	File string `json:"file,omitempty"` // or writes it here; may be a pattern
}

// Waiver accepts one finding for a limited time. It always expires.
type Waiver struct {
	Rule   string `json:"rule"`           // as shown in the report, or an advisory such as CVE-2026-1234
	Path   string `json:"path,omitempty"` // glob; empty means anywhere
	Until  string `json:"until"`          // YYYY-MM-DD, inclusive
	By     string `json:"by"`
	Reason string `json:"reason"`
}

// Policy is the whole file. Every part is optional.
type Policy struct {
	SchemaRef       string            `json:"$schema,omitempty"`
	Checks          map[string]string `json:"checks,omitempty"` // check to block, warn or off
	Tickets         *Tickets          `json:"tickets,omitempty"`
	Kubernetes      *Kubernetes       `json:"kubernetes,omitempty"`
	Vulnerabilities string            `json:"vulnerabilities,omitempty"` // least severity that blocks, or off
	Prepare         []string          `json:"prepare,omitempty"`         // run in each fresh checkout before its tests
	Verify          []string          `json:"verify,omitempty"`          // must pass after every merge
	Minutes         int               `json:"verifyMinutes,omitempty"`
	Results         *Results          `json:"results,omitempty"`
	Waivers         []Waiver          `json:"waivers,omitempty"`

	// Auto means nobody wrote the commands down, so packages are fetched for
	// them too. Written commands are run as they stand.
	Auto bool `json:"-"`
	hash string
}

var (
	prefix = regexp.MustCompile(`^[A-Z][A-Z0-9]+$`)
	kube   = regexp.MustCompile(`^1\.\d+$`)
)

// Default is used when a repository has no policy file.
func Default() *Policy {
	return &Policy{Checks: map[string]string{"security": "block", "review": "block", "tests": "block", "tickets": "block", "effects": "warn", "trial": "block", "cluster": "block", "together": "block"}, Vulnerabilities: "high", Minutes: 10}
}

// Mode is how strict a check is. Two need to be told something before they can run.
func (p *Policy) Mode(check string) string {
	if check == "tickets" && p.Tickets == nil || check == "cluster" && p.Kubernetes == nil {
		return "off"
	}
	if m := p.Checks[check]; m != "" {
		return m
	}
	return "off"
}

// Projects lists the ticket prefixes, if tickets are on.
func (p *Policy) Projects() []string {
	if p.Mode("tickets") == "off" {
		return nil
	}
	return p.Tickets.Projects
}

// Ruled returns the policy with rulings held to like any other ticket. A
// repository that keeps rulings needs no other ticket for that.
func (p *Policy) Ruled(project string) *Policy {
	q, t := *p, Tickets{}
	q.hash = p.Hash()
	if p.Tickets != nil {
		t = *p.Tickets
	}
	for _, x := range t.Projects {
		if x == project {
			return p
		}
	}
	t.Projects = append(append([]string(nil), t.Projects...), project)
	q.Tickets = &t
	return &q
}

// Blocks reports whether a severity is serious enough to stop a merge.
func (p *Policy) Blocks(severity string) bool {
	return p.Vulnerabilities != "off" && severity != "unknown" && vuln.Rank(severity) >= vuln.Rank(p.Vulnerabilities)
}

// Parse reads a policy, rejecting unknown keys: a typo must not switch a check off.
func Parse(b []byte) (*Policy, error) {
	p := Default()
	if len(bytes.TrimSpace(b)) == 0 {
		return p, nil
	}
	bad := func(f string, a ...any) (*Policy, error) { return nil, fmt.Errorf(File+": "+f, a...) }
	var keys map[string]json.RawMessage
	if json.Unmarshal(b, &keys) == nil && keys["gates"] != nil {
		return bad(`"gates" is the old layout. Checks are now named for the question they answer: customs is security, watertight is tests, criteria is tickets, edgehound is trial, shipshape is kubernetes, clash is together. See "Policy" in the README`)
	}
	in := *p
	in.Checks = nil
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&in); err != nil {
		return bad("%w", err)
	}
	if m, old := in.Checks["screens"]; old { // what trial was called when it only covered screens
		if in.Checks["trial"] != "" {
			return bad("screens is now called trial; use one of them")
		}
		in.Checks["trial"] = m
		delete(in.Checks, "screens")
	}
	for name, m := range in.Checks {
		if p.Checks[name] == "" {
			return bad("unknown check %q (known: %s)", name, strings.Join(Names(), ", "))
		}
		if rank(m) < 0 {
			return bad("check %s is %q; use block, warn or off", name, m)
		}
		if name == "effects" && m == "off" {
			return bad("effects always runs, because nobody can declare a side effect they have not noticed; use warn or block")
		}
		p.Checks[name] = m
	}
	in.Checks = p.Checks
	if t := in.Tickets; t != nil {
		if len(t.Projects) == 0 {
			return bad("tickets needs projects, your ticket prefixes, such as [\"ADS\"]")
		}
		for _, x := range t.Projects {
			if !prefix.MatchString(x) {
				return bad("%q is not a ticket prefix", x)
			}
		}
	}
	if k := in.Kubernetes; k != nil && (!kube.MatchString(k.From) || !kube.MatchString(k.To)) {
		return bad("kubernetes needs from and to versions, such as 1.35 and 1.36")
	}
	if v := in.Vulnerabilities; v != "off" && (v == "unknown" || vuln.Rank(v) == 0) {
		return bad("vulnerabilities is %q; use low, medium, high, critical or off", v)
	}
	if r := in.Results; r != nil && r.Run == "" {
		return bad("results needs run, a command that reports each test")
	}
	for i, c := range in.Prepare {
		if strings.TrimSpace(c) == "" {
			return bad("prepare step %d is empty", i+1)
		}
	}
	if in.Minutes <= 0 {
		return bad("verifyMinutes must be more than 0")
	}
	for i, w := range in.Waivers {
		if w.Rule == "" || w.By == "" || w.Reason == "" {
			return bad("waiver %d needs a rule, who agreed it (by) and a reason", i+1)
		}
		if _, err := time.Parse("2006-01-02", w.Until); err != nil {
			return bad("waiver %d needs an expiry date, until: YYYY-MM-DD", i+1)
		}
		if _, err := path.Match(w.Path, ""); err != nil {
			return bad("waiver %d: bad path pattern %q", i+1, w.Path)
		}
	}
	return &in, nil
}

// Names lists the checks in the order they are reported.
func Names() []string {
	var out []string
	for _, q := range model.Questions {
		out = append(out, q.Name)
	}
	return out
}

func rank(mode string) int {
	switch mode {
	case "off":
		return 0
	case "warn":
		return 1
	case "block":
		return 2
	}
	return -1
}

func strict(level string) int { // off is the loosest, low the strictest
	if level == "off" {
		return 0
	}
	return len(vuln.Levels) - vuln.Rank(level)
}

// Floor applies a company-wide policy. A repository can be stricter than the
// company, never looser. Returns what had to be raised.
func (p *Policy) Floor(org *Policy) []string {
	var raised []string
	say := func(what, from, to string) {
		raised = append(raised, fmt.Sprintf("%s raised from %s to %s by the company policy", what, from, to))
	}
	for _, name := range Names() {
		was, floor := p.Mode(name), org.Mode(name)
		if rank(floor) <= rank(was) {
			continue
		}
		if name == "tickets" && p.Tickets == nil {
			p.Tickets = org.Tickets
		}
		if name == "cluster" && p.Kubernetes == nil {
			p.Kubernetes = org.Kubernetes
		}
		p.Checks[name] = floor
		say(name, was, floor)
	}
	if o, t := org.Tickets, p.Tickets; o != nil && t != nil && (o.Strict && !t.Strict || o.Needed && !t.Needed) {
		p.Tickets = &Tickets{t.Projects, t.Needed || o.Needed, t.Strict || o.Strict}
	}
	if strict(org.Vulnerabilities) > strict(p.Vulnerabilities) {
		say("vulnerabilities", p.Vulnerabilities, org.Vulnerabilities)
		p.Vulnerabilities = org.Vulnerabilities
	}
	if len(p.Prepare) == 0 {
		p.Prepare = org.Prepare
	}
	if len(p.Verify) == 0 {
		p.Verify = org.Verify
	}
	if p.Results == nil {
		p.Results = org.Results
	}
	return raised
}

// Waive marks findings covered by a waiver that has not expired.
func (p *Policy) Waive(fs []model.Finding, now time.Time) {
	for i := range fs {
		for _, w := range p.Waivers {
			end, _ := time.Parse("2006-01-02", w.Until)
			if !now.Before(end.AddDate(0, 0, 1)) || !names(fs[i], w.Rule) {
				continue
			}
			if w.Path != "" {
				if ok, _ := path.Match(w.Path, fs[i].File); !ok {
					continue
				}
			}
			fs[i].Waived = fmt.Sprintf("%s, until %s (%s)", w.Reason, w.Until, w.By)
		}
	}
}

func names(f model.Finding, rule string) bool {
	for _, x := range append([]string{f.Rule}, f.Aka...) {
		if x == rule {
			return true
		}
	}
	return false
}

// Expired lists waivers past their date, so they can be cleaned up.
func (p *Policy) Expired(now time.Time) []string {
	var out []string
	for _, w := range p.Waivers {
		if end, _ := time.Parse("2006-01-02", w.Until); !now.Before(end.AddDate(0, 0, 1)) {
			out = append(out, fmt.Sprintf("the waiver for %s expired on %s and no longer applies", w.Rule, w.Until))
		}
	}
	sort.Strings(out)
	return out
}

// Hash identifies the effective policy, so a result is never reused under a
// different one. What Detect fills in is left out: it follows from the commit.
func (p *Policy) Hash() string {
	if p.hash != "" {
		return p.hash
	}
	b, _ := json.Marshal(p)
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:6])
}
