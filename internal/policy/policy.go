// Package policy reads seaworthy.json: one file that says which gates apply,
// how strict they are, and which findings have been knowingly accepted.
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
)

// File is the policy's name in a repository.
const File = "seaworthy.json"

// Gates, in the order they are reported.
var Gates = []string{"customs", "watertight", "shipshape", "edgehound", "criteria", "clash"}

// Gate is the policy for one tool.
type Gate struct {
	Mode    string   `json:"mode,omitempty"` // block, warn or off
	Args    []string `json:"args,omitempty"` // extra arguments, customs and clash only
	Current string   `json:"current,omitempty"`
	Target  string   `json:"target,omitempty"`
	Paths   []string `json:"paths,omitempty"`

	// criteria only
	Projects []string `json:"projects,omitempty"` // ticket prefixes, such as ADS
	Run      string   `json:"run,omitempty"`      // runs the tests and writes JUnit XML or go test -json
	Report   string   `json:"report,omitempty"`   // where the XML is written, if not printed; may be a pattern
	Strict   bool     `json:"strict,omitempty"`   // doubts block too
	Ticket   bool     `json:"needsTicket,omitempty"`
}

// Waiver accepts one finding for a limited time. It always expires.
type Waiver struct {
	Gate   string `json:"gate"`
	Rule   string `json:"rule"`
	Path   string `json:"path,omitempty"` // glob; empty means anywhere
	Until  string `json:"until"`          // YYYY-MM-DD, inclusive
	By     string `json:"by"`
	Reason string `json:"reason"`
}

var prefix = regexp.MustCompile(`^[A-Z][A-Z0-9]+$`)

// Policy is the whole file.
type Policy struct {
	SchemaRef string          `json:"$schema,omitempty"`
	Gates     map[string]Gate `json:"gates"`
	Verify    []string        `json:"verify,omitempty"`
	Minutes   int             `json:"verifyMinutes,omitempty"`
	Waivers   []Waiver        `json:"waivers,omitempty"`
}

// Default is used when a repository has no policy file. Shipshape stays off
// because it cannot guess which Kubernetes versions you run.
func Default() *Policy {
	return &Policy{Gates: map[string]Gate{
		"customs": {Mode: "block"}, "watertight": {Mode: "block"}, "clash": {Mode: "block"},
		"edgehound": {Mode: "warn"}, "shipshape": {Mode: "off"}, "criteria": {Mode: "off"},
	}, Minutes: 10}
}

// Parse reads a policy, rejecting unknown keys: a typo must not switch a gate off.
func Parse(b []byte) (*Policy, error) {
	p := Default()
	if len(bytes.TrimSpace(b)) == 0 {
		return p, nil
	}
	var in Policy
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&in); err != nil {
		return nil, fmt.Errorf("%s: %w", File, err)
	}
	for name, g := range in.Gates {
		if !known(name) {
			return nil, fmt.Errorf("%s: unknown gate %q (known: %s)", File, name, strings.Join(Gates, ", "))
		}
		if g.Mode == "" {
			g.Mode = "block"
		}
		if rank(g.Mode) < 0 {
			return nil, fmt.Errorf("%s: gate %s has mode %q; use block, warn or off", File, name, g.Mode)
		}
		if name == "shipshape" && g.Mode != "off" && (g.Current == "" || g.Target == "") {
			return nil, fmt.Errorf("%s: shipshape needs current and target Kubernetes versions", File)
		}
		if name == "criteria" && g.Mode != "off" && (len(g.Projects) == 0 || g.Run == "") {
			return nil, fmt.Errorf("%s: criteria needs projects (ticket prefixes) and run (a command that reports each test)", File)
		}
		for _, x := range g.Projects {
			if !prefix.MatchString(x) {
				return nil, fmt.Errorf("%s: %q is not a ticket prefix", File, x)
			}
		}
		p.Gates[name] = g
	}
	for i, w := range in.Waivers {
		if !known(w.Gate) || w.Rule == "" || w.By == "" || w.Reason == "" {
			return nil, fmt.Errorf("%s: waiver %d needs a known gate, a rule, who agreed it (by) and a reason", File, i+1)
		}
		if _, err := time.Parse("2006-01-02", w.Until); err != nil {
			return nil, fmt.Errorf("%s: waiver %d needs an expiry date, until: YYYY-MM-DD", File, i+1)
		}
		if _, err := path.Match(w.Path, ""); err != nil {
			return nil, fmt.Errorf("%s: waiver %d: bad path pattern %q", File, i+1, w.Path)
		}
	}
	p.Verify, p.Waivers = in.Verify, in.Waivers
	if in.Minutes > 0 {
		p.Minutes = in.Minutes
	}
	return p, nil
}

func known(g string) bool {
	for _, k := range Gates {
		if k == g {
			return true
		}
	}
	return false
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

// Floor applies a company-wide policy. A repository can be stricter than the
// company, never looser. Returns what had to be raised.
func (p *Policy) Floor(org *Policy) []string {
	var raised []string
	for _, name := range Gates {
		o, g := org.Gates[name], p.Gates[name]
		if rank(o.Mode) <= rank(g.Mode) {
			continue
		}
		raised = append(raised, fmt.Sprintf("%s raised from %s to %s by the company policy", name, g.Mode, o.Mode))
		g.Mode = o.Mode
		if g.Current == "" {
			g.Current, g.Target = o.Current, o.Target
		}
		if len(g.Paths) == 0 {
			g.Paths = o.Paths
		}
		if name == "criteria" {
			g.Strict, g.Ticket = g.Strict || o.Strict, g.Ticket || o.Ticket
			if g.Run == "" {
				g.Projects, g.Run, g.Report = o.Projects, o.Run, o.Report
			}
		}
		p.Gates[name] = g
	}
	if len(p.Verify) == 0 {
		p.Verify = org.Verify
	}
	return raised
}

// Waive marks findings covered by a waiver that has not expired.
func (p *Policy) Waive(fs []model.Finding, now time.Time) {
	for i := range fs {
		for _, w := range p.Waivers {
			end, _ := time.Parse("2006-01-02", w.Until)
			if w.Gate != fs[i].Gate || w.Rule != fs[i].Rule || !now.Before(end.AddDate(0, 0, 1)) {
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

// Expired lists waivers past their date, so they can be cleaned up.
func (p *Policy) Expired(now time.Time) []string {
	var out []string
	for _, w := range p.Waivers {
		if end, _ := time.Parse("2006-01-02", w.Until); !now.Before(end.AddDate(0, 0, 1)) {
			out = append(out, fmt.Sprintf("waiver for %s %s expired on %s and no longer applies", w.Gate, w.Rule, w.Until))
		}
	}
	sort.Strings(out)
	return out
}

// Hash identifies the effective policy, so a result is never reused under a different one.
func (p *Policy) Hash() string {
	b, _ := json.Marshal(p)
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:6])
}
