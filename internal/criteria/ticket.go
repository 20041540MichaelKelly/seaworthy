// SPDX-License-Identifier: MIT

// Package criteria reads acceptance criteria from tickets and test results
// from any runner, so one can be held against the other. No model is involved.
package criteria

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Criterion is one line of a ticket's acceptance criteria.
type Criterion struct {
	ID       string // ADS-41.2
	Text     string
	Replaces []string // earlier criteria this one says it replaces
}

// Ticket is the part of a ticket that matters here.
type Ticket struct {
	Key, Title, URL string
	Criteria        []Criterion
}

// Book is every ticket supplied to a run.
type Book map[string]*Ticket

// File is how tickets are stored. Any tracker can produce it.
type File struct {
	Tickets []FileTicket `json:"tickets"`
}

// FileTicket is one ticket in a File.
type FileTicket struct {
	Key      string   `json:"key"`
	Title    string   `json:"title"`
	URL      string   `json:"url,omitempty"`
	Criteria []string `json:"criteria"`
}

// Keys lists the tickets in order.
func (b Book) Keys() []string {
	var out []string
	for k := range b {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

var (
	numbered = regexp.MustCompile(`^\s*(?i:AC[\s-]?(\d+)|(\d+)[.)])\s*[:.)-]?\s+`)
	replaces = regexp.MustCompile(`(?i)\breplaces\s+([A-Z][A-Z0-9]+-\d+\.\d+(?:\s*(?:,|and)\s*[A-Z][A-Z0-9]+-\d+\.\d+)*)`)
	oneID    = regexp.MustCompile(`(?i)[A-Z][A-Z0-9]+-\d+\.\d+`)
	keyRe    = regexp.MustCompile(`^[A-Z][A-Z0-9]+-\d+$`)
)

// Load reads a ticket file.
func Load(path string) (Book, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f File
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return f.Book()
}

// Book gives every criterion its number: the one written in front of it
// ("AC2: ..."), or else its place in the list.
func (f File) Book() (Book, error) {
	out := Book{}
	for _, t := range f.Tickets {
		if !keyRe.MatchString(t.Key) {
			return nil, fmt.Errorf("%q is not a ticket key", t.Key)
		}
		tk, seen := &Ticket{Key: t.Key, Title: t.Title, URL: t.URL}, map[int]bool{}
		for i, s := range t.Criteria {
			n, s := i+1, strings.Join(strings.Fields(s), " ")
			if m := numbered.FindStringSubmatch(s); m != nil {
				n, _ = strconv.Atoi(m[1] + m[2])
				s = s[len(m[0]):]
			}
			if seen[n] {
				return nil, fmt.Errorf("%s has two criteria numbered %d; number every one of them", t.Key, n)
			}
			seen[n] = true
			c := Criterion{ID: fmt.Sprintf("%s.%d", t.Key, n), Text: s}
			for _, m := range replaces.FindAllStringSubmatch(s, -1) {
				for _, id := range oneID.FindAllString(m[1], -1) {
					c.Replaces = append(c.Replaces, strings.ToUpper(id))
				}
			}
			tk.Criteria = append(tk.Criteria, c)
		}
		out[t.Key] = tk
	}
	return out, nil
}

// Named is what a pull request says it delivers.
type Named struct {
	Keys []string            // tickets, sorted
	Only map[string][]string // ticket to the criteria named, when it names some
}

// Mentions finds tickets in a branch name, title or commit message. "ADS-41"
// claims the whole ticket, "ADS-41.2" claims only that criterion.
func Mentions(text string, projects []string) Named {
	n := Named{Only: map[string][]string{}}
	seen := map[string]bool{}
	for _, m := range scan(text, projects, false) {
		if !seen[m.key] {
			seen[m.key] = true
			n.Keys = append(n.Keys, m.key)
		}
		if id := m.id(); m.n > 0 && !has(n.Only[m.key], id) {
			n.Only[m.key] = append(n.Only[m.key], id)
		}
	}
	sort.Strings(n.Keys)
	for _, ids := range n.Only {
		sort.Strings(ids)
	}
	return n
}

// Claims lists the criteria a pull request says it delivers, tickets that were
// not supplied, and criteria it names that are not on the ticket.
func (n Named) Claims(b Book) (cs []Criterion, absent, unknown []string) {
	for _, k := range n.Keys {
		t := b[k]
		if t == nil {
			absent = append(absent, k)
			continue
		}
		left := append([]string(nil), n.Only[k]...)
		for _, c := range t.Criteria {
			if len(n.Only[k]) == 0 {
				cs = append(cs, c)
			} else if has(left, c.ID) {
				cs = append(cs, c)
				left = drop(left, c.ID)
			}
		}
		unknown = append(unknown, left...)
	}
	return
}

// Basis identifies what a pull request was judged against, so an old result is
// not reused after someone edits the ticket.
func (n Named) Basis(b Book) string {
	cs, absent, unknown := n.Claims(b)
	j, _ := json.Marshal([]any{cs, absent, unknown})
	s := sha256.Sum256(j)
	return hex.EncodeToString(s[:6])
}

type mention struct {
	key string
	n   int
}

func (m mention) id() string { return fmt.Sprintf("%s.%d", m.key, m.n) }

// scan finds KEY-1 and KEY-1.2. In code, KEY_1_2 counts too, because function
// names cannot hold a dash or a dot.
func scan(s string, projects []string, code bool) []mention {
	if len(projects) == 0 {
		return nil
	}
	var q []string
	for _, p := range projects {
		q = append(q, regexp.QuoteMeta(p))
	}
	sep, dot := `-`, `\.`
	if code {
		sep, dot = `[-_]`, `[._]`
	}
	re := regexp.MustCompile(`(?i)(` + strings.Join(q, "|") + `)` + sep + `(\d+)(?:` + dot + `(?:ac)?(\d+))?`)
	var out []mention
	for _, m := range re.FindAllStringSubmatchIndex(s, -1) {
		glued := code && strings.HasSuffix(strings.ToLower(s[:m[0]]), "test") // TestADS_41_1
		if m[0] > 0 && alnum(s[m[0]-1]) && !glued || m[1] < len(s) && alnum(s[m[1]]) {
			continue
		}
		x := mention{key: strings.ToUpper(s[m[2]:m[3]]) + "-" + s[m[4]:m[5]]}
		if m[6] >= 0 {
			x.n, _ = strconv.Atoi(s[m[6]:m[7]])
		}
		out = append(out, x)
	}
	return out
}

func alnum(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// IDs lists the criteria a test name is tagged with.
func IDs(test string, projects []string) []string {
	var out []string
	for _, m := range scan(test, projects, true) {
		if m.n > 0 && !has(out, m.id()) {
			out = append(out, m.id())
		}
	}
	return out
}

// Plain is a test name without its tags.
func Plain(test string) string {
	s := regexp.MustCompile(`\[?\b[A-Za-z][A-Za-z0-9]+[-_]\d+[._]\d+\]?:?\s*`).ReplaceAllString(test, "")
	return strings.TrimSpace(s)
}

func has(xs []string, x string) bool {
	for _, y := range xs {
		if x == y {
			return true
		}
	}
	return false
}

func drop(xs []string, x string) []string {
	var out []string
	for _, y := range xs {
		if y != x {
			out = append(out, y)
		}
	}
	return out
}
