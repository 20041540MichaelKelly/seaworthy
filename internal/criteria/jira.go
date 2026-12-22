// SPDX-License-Identifier: MIT

package criteria

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

// Jira reads tickets. It never writes to Jira.
type Jira struct {
	Base, Email, Token string
	Field              string // custom field holding the criteria, if there is one
	HTTP               *http.Client
}

// FromEnv uses the same variables as Edgehound: JIRA_BASE_URL, JIRA_EMAIL and
// JIRA_API_TOKEN. Without an email the token is sent as a bearer token, which
// is what Jira Data Center expects.
func FromEnv() (*Jira, error) {
	j := &Jira{Base: strings.TrimRight(os.Getenv("JIRA_BASE_URL"), "/"), Email: os.Getenv("JIRA_EMAIL"), Token: os.Getenv("JIRA_API_TOKEN"),
		Field: os.Getenv("JIRA_CRITERIA_FIELD"), HTTP: &http.Client{Timeout: 30 * time.Second}}
	if j.Base == "" || j.Token == "" {
		return nil, errors.New("JIRA_BASE_URL and JIRA_API_TOKEN are needed (and JIRA_EMAIL for Jira Cloud)")
	}
	if !strings.HasPrefix(j.Base, "https://") {
		return nil, errors.New("JIRA_BASE_URL must start with https://")
	}
	return j, nil
}

// Get fetches one ticket. It returns nil when Jira has no such ticket, or this
// account may not see it.
func (j *Jira) Get(key string) (*FileTicket, error) {
	if !keyRe.MatchString(key) {
		return nil, fmt.Errorf("%q is not a ticket key", key)
	}
	api, fields := "2", "summary,description"
	if j.Email != "" {
		api = "3"
	}
	if j.Field != "" {
		fields += "," + j.Field
	}
	req, err := http.NewRequest("GET", j.Base+"/rest/api/"+api+"/issue/"+key+"?fields="+url.QueryEscape(fields), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if j.Email != "" {
		req.SetBasicAuth(j.Email, j.Token)
	} else {
		req.Header.Set("Authorization", "Bearer "+j.Token)
	}
	res, err := j.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("jira answered %s for %s", res.Status, key)
	}
	var r struct {
		Fields map[string]json.RawMessage
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&r); err != nil {
		return nil, fmt.Errorf("%s: %w", key, err)
	}
	t := &FileTicket{Key: key, URL: j.Base + "/browse/" + key, Criteria: []string{}}
	json.Unmarshal(r.Fields["summary"], &t.Title)
	if j.Field != "" {
		t.Criteria = pickItems(lines(r.Fields[j.Field]))
	}
	if len(t.Criteria) == 0 {
		t.Criteria = Section(lines(r.Fields["description"]))
	}
	return t, nil
}

type line struct {
	kind string // heading, item or text
	text string
}

// lines flattens a rich text field: Atlassian Document Format from Jira Cloud,
// or a plain string with wiki or Markdown marks from Data Center.
func lines(raw json.RawMessage) []line {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return Plaintext(s)
	}
	var n node
	if json.Unmarshal(raw, &n) != nil {
		return nil
	}
	var out []line
	n.walk(&out)
	return out
}

type node struct {
	Type    string
	Text    string
	Content []node
}

func (n node) walk(out *[]line) {
	for _, c := range n.Content {
		switch c.Type {
		case "heading":
			*out = append(*out, line{"heading", c.flat()})
		case "paragraph":
			for _, s := range strings.Split(c.flat(), "\n") {
				*out = append(*out, textLine(s))
			}
		case "bulletList", "orderedList", "taskList", "decisionList":
			for _, li := range c.Content {
				*out = append(*out, line{"item", strings.Join(strings.Fields(li.flat()), " ")})
			}
		case "table":
			for _, row := range c.Content {
				var cells []string
				head := true
				for _, cell := range row.Content {
					head = head && cell.Type == "tableHeader"
					cells = append(cells, strings.Join(strings.Fields(cell.flat()), " "))
				}
				if !head {
					*out = append(*out, line{"item", strings.Join(cells, " ")})
				}
			}
		default: // panels, expands, layouts
			c.walk(out)
		}
	}
}

func (n node) flat() string {
	if n.Type == "text" {
		return n.Text
	}
	if n.Type == "hardBreak" {
		return "\n"
	}
	var b strings.Builder
	for i, c := range n.Content {
		if i > 0 && c.Type != "text" && c.Type != "hardBreak" {
			b.WriteString(" ")
		}
		b.WriteString(c.flat())
	}
	return b.String()
}

var (
	title   = regexp.MustCompile(`(?i)^[\W_]*(acceptance criteria|acceptance tests?|definition of done)[\W_]*$`)
	wikiH   = regexp.MustCompile(`^\s*(?:h[1-6]\.\s+|#{2,6}\s+)(.+)$`)
	bullet  = regexp.MustCompile(`^\s*(?:[*#-]+|\d+[.)])\s+(?:\[[ xX]?\]\s*)?(.+)$`)
	gherkin = regexp.MustCompile(`(?i)^(scenario|given|when|then|and|but)\b:?\s*`)
)

func textLine(s string) line {
	s = strings.TrimSpace(s)
	if title.MatchString(s) {
		return line{"heading", s}
	}
	return line{"text", s}
}

// Plaintext splits wiki or Markdown text into lines.
func Plaintext(s string) []line {
	var out []line
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r", ""), "\n") {
		if t := textLine(strings.TrimLeft(l, "# ")); t.kind == "heading" {
			out = append(out, t)
		} else if m := wikiH.FindStringSubmatch(l); m != nil {
			out = append(out, line{"heading", m[1]})
		} else if m := bullet.FindStringSubmatch(l); m != nil {
			// Keep a written number: it is the criterion's name.
			if n := numbered.FindString(l); n != "" {
				m[1] = strings.TrimSpace(l)
			}
			out = append(out, line{"item", m[1]})
		} else {
			out = append(out, textLine(l))
		}
	}
	return out
}

// Section returns the criteria under an "Acceptance criteria" heading.
func Section(ls []line) []string {
	for i, l := range ls {
		if l.kind != "heading" || !title.MatchString(l.text) {
			continue
		}
		end := i + 1
		for end < len(ls) && ls[end].kind != "heading" {
			end++
		}
		return pickItems(ls[i+1 : end])
	}
	return []string{}
}

// pickItems prefers list items. Given/When/Then lines are joined into one
// criterion per scenario; otherwise each line of text is a criterion.
func pickItems(ls []line) []string {
	out := []string{}
	for _, l := range ls {
		if l.kind == "item" && l.text != "" {
			out = append(out, l.text)
		}
	}
	if len(out) > 0 && !gherkin.MatchString(out[0]) {
		return out
	}
	out = out[:0]
	last := ""
	for _, l := range ls {
		if l.text == "" || l.kind == "heading" {
			continue
		}
		w := strings.ToLower(strings.TrimRight(gherkin.FindString(l.text), ": "))
		if len(out) > 0 && w != "" && w != "scenario" && !(w == "given" && last != "scenario") {
			out[len(out)-1] += ", " + l.text
		} else {
			out = append(out, l.text)
		}
		last = w
	}
	return out
}
