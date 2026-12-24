// SPDX-License-Identifier: MIT

// Package ruling keeps what a person decided when a task left something
// unsaid. Both readings are run, the person picks a result, and the pick
// becomes a test. A coding agent writes the draft; no model is involved here.
package ruling

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/20041540MichaelKelly/seaworthy/internal/criteria"
)

const (
	// Dir is where rulings live in a repository, one file for each task.
	Dir = ".precedent"
	// Project is the prefix rulings are numbered with, like a ticket's.
	Project = "RULING"
)

// Draft is what a coding agent writes: what the task leaves open, with two
// small versions of the code for each way of reading it.
type Draft struct {
	Task string `json:"task"`
	Place
	Gaps []Gap `json:"gaps"`
}

// Place is the function a ruling is about. It need not exist yet.
type Place struct {
	File      string `json:"file,omitempty"`
	Function  string `json:"function,omitempty"`
	Signature string `json:"signature,omitempty"`
	Tests     string `json:"tests,omitempty"` // folder its test goes in, when not beside the file
}

// Gap is one thing the task does not say.
type Gap struct {
	Question string            `json:"question"`
	Given    string            `json:"given"` // the input, in words
	Args     []json.RawMessage `json:"args"`
	Words    map[string]string `json:"words,omitempty"` // what a result means, by result
	Readings []Reading         `json:"readings"`        // two, the likelier first
	Replaces string            `json:"replaces,omitempty"`
	Place
}

// Reading is one way to take the task, and code that takes it that way.
type Reading struct {
	Says string `json:"says"`
	Code string `json:"code"`
}

// Answer is what a function did with an input: it gave a value, or refused.
type Answer struct {
	Gives   json.RawMessage `json:"gives,omitempty"`
	Refuses string          `json:"refuses,omitempty"` // what it said when it refused
}

// Same compares what was done. Two refusals are the same, however worded.
func (a Answer) Same(b Answer) bool {
	if a.Refuses != "" || b.Refuses != "" {
		return a.Refuses != "" && b.Refuses != ""
	}
	return bytes.Equal(tidy(a.Gives), tidy(b.Gives))
}

// In says the answer in the words given for it, or as it is.
func (a Answer) In(words map[string]string) string {
	k := string(tidy(a.Gives))
	if a.Refuses != "" {
		if w := words["refuses"]; w != "" {
			return w
		}
		return "refuses: " + a.Refuses
	}
	for _, x := range []string{k, strings.Trim(k, `"`)} {
		if w := words[x]; w != "" {
			return w
		}
	}
	return Plain(a.Gives)
}

// Set is one task's rulings, as stored.
type Set struct {
	Key  string `json:"key"` // RULING-1
	Task string `json:"task"`
	Place
	Rulings []Ruling  `json:"rulings"`
	Assumed []Assumed `json:"assumed,omitempty"` // nobody was asked, or nobody minded
}

// Ruling is one decision, with the input that tells the two readings apart.
type Ruling struct {
	N        int               `json:"n"`
	Question string            `json:"question"`
	Says     string            `json:"says"`
	Given    string            `json:"given"`
	Args     []json.RawMessage `json:"args"`
	Answer
	Shown    string `json:"shown"` // the answer in words
	Not      string `json:"not"`   // the reading that was turned down
	By       string `json:"by"`
	On       string `json:"on"`              // YYYY-MM-DD
	Asked    string `json:"asked,omitempty"` // how, when it was not on Seaworthy's own page
	Replaces string `json:"replaces,omitempty"`
	Place
}

// Assumed is something the code may do either way.
type Assumed struct {
	Question string `json:"question"`
	Says     string `json:"says"`
}

// ID is the ruling's number, such as RULING-1.2.
func (s *Set) ID(r Ruling) string { return fmt.Sprintf("%s.%d", s.Key, r.N) }

// At is where a ruling applies: its own place, or else its set's.
func (s *Set) At(r Ruling) Place { return r.Place.or(s.Place) }

func (p Place) or(q Place) Place {
	if p.File == "" {
		p.File = q.File
	}
	if p.Function == "" {
		p.Function, p.Signature = q.Function, q.Signature
	}
	if p.Tests == "" {
		p.Tests = q.Tests
	}
	return p
}

var (
	fileName = regexp.MustCompile(`^RULING-(\d+)\.json$`)
	oneID    = regexp.MustCompile(`^RULING-\d+\.\d+$`)
	jsFile   = regexp.MustCompile(`\.[cm]?[jt]sx?$`)
	jsName   = regexp.MustCompile(`^[A-Za-z_$][\w$]*$`)
	goName   = regexp.MustCompile(`^[A-Za-z_]\w*$`)
)

// A test counts for whatever number is in its name, so a ruling may not borrow one.
var numbered = regexp.MustCompile(`(?i)[a-z][a-z0-9]+[-_]\d+[._](ac)?\d+`)

func borrowed(says string) error {
	if m := numbered.FindString(says); m != "" {
		return fmt.Errorf("leave %s out of what it says; only the ruling's own number belongs there", m)
	}
	return nil
}

func (p Place) check() error {
	c := path.Clean(p.File)
	switch {
	case p.File == "" || p.Function == "":
		return errors.New("needs file and function")
	case c != p.File || path.IsAbs(c) || strings.HasPrefix(c, "..") || strings.HasPrefix(c, ".git/"):
		return fmt.Errorf("%q has to be a path inside the repository", p.File)
	case p.Tests != "" && (path.Clean(p.Tests) != p.Tests || path.IsAbs(p.Tests) || strings.HasPrefix(p.Tests, "..") || strings.HasPrefix(p.Tests+"/", ".git/")):
		return fmt.Errorf("%q has to be a folder inside the repository", p.Tests)
	case strings.HasSuffix(c, ".go"):
		if !goName.MatchString(p.Function) {
			return fmt.Errorf("%q is not a function name", p.Function)
		}
	case !jsFile.MatchString(c):
		return fmt.Errorf("%s: only JavaScript, TypeScript and Go can be ruled on so far", p.File)
	case !jsName.MatchString(p.Function):
		return fmt.Errorf("%q is not a function name", p.Function)
	}
	return nil
}

// ReadDraft reads a draft and rejects one that could not be put to anybody.
func ReadDraft(b []byte) (*Draft, error) {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	var out Draft
	if err := d.Decode(&out); err != nil {
		return nil, fmt.Errorf("draft: %w", err)
	}
	if strings.TrimSpace(out.Task) == "" {
		return nil, errors.New("draft: needs the task, in the person's words")
	}
	for i := range out.Gaps {
		g := &out.Gaps[i]
		g.Place = g.Place.or(out.Place)
		bad := func(err any) (*Draft, error) { return nil, fmt.Errorf("draft: gap %d: %v", i+1, err) }
		if err := g.Place.check(); err != nil {
			return bad(err)
		}
		if g.Question == "" || g.Given == "" || g.Args == nil {
			return bad("needs question, given and args")
		}
		if len(g.Readings) != 2 {
			return bad("needs exactly two readings")
		}
		for _, r := range g.Readings {
			if r.Says == "" || r.Code == "" {
				return bad("each reading needs says and code")
			}
			if err := borrowed(r.Says); err != nil {
				return bad(err)
			}
		}
		if g.Replaces != "" && !oneID.MatchString(g.Replaces) {
			return bad(fmt.Sprintf("replaces is %q; use a number such as RULING-1.2", g.Replaces))
		}
	}
	return &out, nil
}

// Read parses a stored set.
func Read(name string, b []byte) (*Set, error) {
	var s Set
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, fmt.Errorf("%s/%s: %w", Dir, name, err)
	}
	if s.Key+".json" != name {
		return nil, fmt.Errorf("%s/%s says it is %q", Dir, name, s.Key)
	}
	seen := map[int]bool{}
	for _, r := range s.Rulings {
		if r.N < 1 || seen[r.N] {
			return nil, fmt.Errorf("%s/%s: every ruling needs a number of its own", Dir, name)
		}
		seen[r.N] = true
		if err := s.At(r).check(); err != nil {
			return nil, fmt.Errorf("%s/%s: %s: %w", Dir, name, s.ID(r), err)
		}
		if err := borrowed(r.Says); err != nil {
			return nil, fmt.Errorf("%s/%s: %s: %w", Dir, name, s.ID(r), err)
		}
		if len(r.Gives) == 0 && r.Refuses == "" {
			return nil, fmt.Errorf("%s/%s: %s has no answer", Dir, name, s.ID(r))
		}
	}
	return &s, nil
}

// Tree is somewhere files can be read from: a commit, or a checkout.
type Tree interface {
	Show(path string) ([]byte, bool)
	List(dir string) []string // names of the files directly in it
}

// Load reads every set in a tree, lowest number first.
func Load(t Tree) (sets []*Set, bad []error) {
	for _, n := range t.List(Dir) {
		if !fileName.MatchString(n) {
			continue
		}
		b, _ := t.Show(Dir + "/" + n)
		if s, err := Read(n, b); err != nil {
			bad = append(bad, err)
		} else {
			sets = append(sets, s)
		}
	}
	sort.Slice(sets, func(i, j int) bool { return number(sets[i].Key) < number(sets[j].Key) })
	return
}

func number(key string) int {
	n, _ := strconv.Atoi(strings.TrimPrefix(key, Project+"-"))
	return n
}

// Ended maps each ruling that a later one replaces to the one that does.
func Ended(sets []*Set) map[string]string {
	out := map[string]string{}
	for _, s := range sets {
		for _, r := range s.Rulings {
			if r.Replaces != "" && r.Replaces != s.ID(r) {
				out[r.Replaces] = s.ID(r)
			}
		}
	}
	return out
}

// Ticket shows a set as a ticket, so it is held to like any other.
func (s *Set) Ticket() *criteria.Ticket {
	t := &criteria.Ticket{Key: s.Key, Title: s.Task}
	for _, r := range s.Rulings {
		c := criteria.Criterion{ID: s.ID(r), Text: r.Says}
		if r.Replaces != "" {
			c.Replaces = []string{r.Replaces}
		}
		t.Criteria = append(t.Criteria, c)
	}
	return t
}

// Is says whether a criterion's number is a ruling's.
func Is(id string) bool { return strings.HasPrefix(id, Project+"-") }

// tidy puts a value in one form, so equal values have equal text.
func tidy(b json.RawMessage) []byte {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var v any
	if d.Decode(&v) != nil {
		return b
	}
	return encode(v)
}

func encode(v any) []byte {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.Encode(v)
	return bytes.TrimSpace(b.Bytes())
}
