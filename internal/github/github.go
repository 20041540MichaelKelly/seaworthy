// SPDX-License-Identifier: MIT

// Package github does the few API calls the workflows need: list open pull
// requests, fetch earlier results, and post the plan. Works with GitHub
// Enterprise Server through GITHUB_API_URL.
package github

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/criteria"
	"github.com/20041540MichaelKelly/seaworthy/internal/model"
	"github.com/20041540MichaelKelly/seaworthy/internal/render"
)

// Client talks to one repository.
type Client struct {
	API, Token, Repo string
	HTTP             *http.Client
}

// FromEnv reads the variables GitHub Actions sets.
func FromEnv(repo string) (*Client, error) {
	c := &Client{API: os.Getenv("GITHUB_API_URL"), Token: os.Getenv("GITHUB_TOKEN"), Repo: repo, HTTP: &http.Client{Timeout: time.Minute}}
	if c.API == "" {
		c.API = "https://api.github.com"
	}
	if c.Repo == "" {
		c.Repo = os.Getenv("GITHUB_REPOSITORY")
	}
	if c.Token == "" || c.Repo == "" {
		return nil, errors.New("GITHUB_TOKEN and GITHUB_REPOSITORY are needed")
	}
	return c, nil
}

func (c *Client) do(method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	u := path
	if !strings.HasPrefix(path, "http") {
		u = c.API + "/repos/" + c.Repo + path
	}
	req, err := http.NewRequest(method, u, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Accept", "application/vnd.github+json")
	if in != nil { // GitHub puts up with it missing; a company's proxy may not
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil {
		return err
	}
	if res.StatusCode >= 300 {
		return fmt.Errorf("%s %s: %s", method, path, res.Status)
	}
	if raw, ok := out.(*[]byte); ok {
		*raw = b
		return nil
	}
	if out != nil {
		return json.Unmarshal(b, out)
	}
	return nil
}

type pull struct {
	Number  int
	Title   string
	Draft   bool
	HTMLURL string    `json:"html_url"`
	Created time.Time `json:"created_at"`
	User    struct{ Login string }
	Head    struct {
		Ref, SHA string
		Repo     *struct {
			FullName string `json:"full_name"`
		}
	}
}

// Open lists open, ready pull requests into base. Forks are left out: the plan
// runs their code, and that needs the approval GitHub asks for on their own run.
func (c *Client) Open(base string) (prs []model.PR, forks int, err error) {
	for page := 1; ; page++ {
		var ps []pull
		if err := c.do("GET", fmt.Sprintf("/pulls?state=open&base=%s&per_page=100&page=%d", url.QueryEscape(base), page), nil, &ps); err != nil {
			return nil, 0, err
		}
		for _, p := range ps {
			if p.Draft {
				continue
			}
			if p.Head.Repo == nil || !strings.EqualFold(p.Head.Repo.FullName, c.Repo) {
				forks++
				continue
			}
			prs = append(prs, model.PR{Name: p.Head.Ref, Number: p.Number, Title: p.Title, Author: p.User.Login, URL: p.HTMLURL, Head: p.Head.SHA, Opened: p.Created})
		}
		if len(ps) < 100 {
			return prs, forks, nil
		}
	}
}

// Tickets fetches every ticket the pull requests name.
func Tickets(j *criteria.Jira, prs []model.PR, projects []string) (criteria.File, error) {
	f, seen := criteria.File{Tickets: []criteria.FileTicket{}}, map[string]bool{}
	for _, p := range prs {
		for _, k := range criteria.Mentions(p.Name+"\n"+p.Title, projects).Keys {
			if seen[k] {
				continue
			}
			seen[k] = true
			t, err := j.Get(k)
			if err != nil {
				return f, err
			}
			if t != nil {
				f.Tickets = append(f.Tickets, *t)
			}
		}
	}
	return f, nil
}

// File reads one file from a branch.
func (c *Client) File(path, ref string) ([]byte, error) {
	var r struct{ Content string }
	if err := c.do("GET", "/contents/"+path+"?ref="+url.QueryEscape(ref), nil, &r); err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(strings.ReplaceAll(r.Content, "\n", ""))
}

// Artifact is the name `check` results are uploaded under.
func Artifact(sha string) string { return "seaworthy-" + sha }

// Fetch downloads the newest check result for each pull request that has one.
func (c *Client) Fetch(prs []model.PR, dir string) (int, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, err
	}
	n := 0
	for _, p := range prs {
		var l struct {
			Artifacts []struct {
				URL     string `json:"archive_download_url"`
				Expired bool
				Created time.Time `json:"created_at"`
			}
		}
		if err := c.do("GET", "/actions/artifacts?per_page=100&name="+url.QueryEscape(Artifact(p.Head)), nil, &l); err != nil {
			return n, err
		}
		best := -1
		for i, a := range l.Artifacts {
			if !a.Expired && (best < 0 || a.Created.After(l.Artifacts[best].Created)) {
				best = i
			}
		}
		if best < 0 {
			continue
		}
		var z []byte
		if err := c.do("GET", l.Artifacts[best].URL, nil, &z); err != nil {
			return n, err
		}
		b, err := unzip(z, "report.json")
		if err != nil {
			continue // no usable result: the plan judges this one itself
		}
		if err := os.WriteFile(filepath.Join(dir, p.Head+".json"), b, 0o644); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func unzip(z []byte, name string) ([]byte, error) {
	r, err := zip.NewReader(bytes.NewReader(z), int64(len(z)))
	if err != nil {
		return nil, err
	}
	f, err := r.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, 16<<20))
}

const marker = "<!-- seaworthy -->"

// Status is the commit status for one slot. A pull request that only has to
// wait is pending, not failed: nothing is wrong with it.
func Status(p *model.Plan, s model.Slot) (state, text string) {
	switch s.Place {
	case model.Merge:
		state, text = "success", "Can merge now"
		if n := len(p.In(model.Merge)); n > 1 {
			text = fmt.Sprintf("Can merge now, number %d of %d", s.Order, n)
		}
	case model.Hold:
		state, text = "pending", "Cannot merge yet: "+s.Reason
		if o := p.PR(s.WaitFor); o != nil {
			text = "Waits for " + o.Name
			if o.Number > 0 {
				text = fmt.Sprintf("Waits for #%d", o.Number)
			}
		}
	default:
		state, text = "failure", s.Reason
	}
	if r := []rune(text); len(r) > 135 {
		text = string(r[:134]) + "…"
	}
	return
}

// Post sets one status and keeps one comment on each pull request in the plan.
func (c *Client) Post(p *model.Plan, target string) error {
	var errs []error
	for _, s := range p.Slots {
		pr := p.PR(s.Name)
		if pr == nil || pr.Number == 0 {
			continue
		}
		var now pull
		if err := c.do("GET", fmt.Sprintf("/pulls/%d", pr.Number), nil, &now); err != nil {
			errs = append(errs, err)
			continue
		}
		if now.Head.SHA != pr.Head {
			continue // pushed since; the next plan will cover it
		}
		state, text := Status(p, s)
		st := map[string]string{"state": state, "description": text, "context": "seaworthy"}
		if target != "" {
			st["target_url"] = target
		}
		if err := c.do("POST", "/statuses/"+pr.Head, st, nil); err != nil {
			errs = append(errs, err)
			continue
		}
		errs = append(errs, c.comment(pr.Number, marker+"\n"+render.Comment(p, s.Name)))
	}
	return errors.Join(errs...)
}

const issueMarker = "<!-- seaworthy-scan -->"

// Issue keeps one issue about what is in use up to date: opened when there is
// something to say, edited as it changes, and closed when it is clean.
func (c *Client) Issue(title, body string, clean bool) error {
	body = issueMarker + "\n" + body
	if r := []rune(body); len(r) > 60000 {
		body = string(r[:60000]) + "\n\nCut short."
	}
	for page := 1; ; page++ {
		var is []struct {
			Number int
			State  string
			Title  string
			Body   string
			User   struct{ Type string }
			PR     any `json:"pull_request"`
		}
		if err := c.do("GET", fmt.Sprintf("/issues?state=all&per_page=100&page=%d", page), nil, &is); err != nil {
			return err
		}
		for _, x := range is {
			if x.PR != nil || x.User.Type != "Bot" || !strings.HasPrefix(x.Body, issueMarker) {
				continue
			}
			state := "open"
			if clean {
				state = "closed"
			}
			if x.State == state && x.Body == body && x.Title == title {
				return nil
			}
			return c.do("PATCH", fmt.Sprintf("/issues/%d", x.Number), map[string]string{"title": title, "body": body, "state": state}, nil)
		}
		if len(is) < 100 {
			break
		}
	}
	if clean {
		return nil
	}
	return c.do("POST", "/issues", map[string]string{"title": title, "body": body}, nil)
}

func (c *Client) comment(number int, body string) error {
	if r := []rune(body); len(r) > 60000 {
		body = string(r[:60000]) + "\n\nCut short."
	}
	for page := 1; ; page++ {
		var cs []struct {
			ID   int64
			Body string
			User struct{ Type string }
		}
		if err := c.do("GET", fmt.Sprintf("/issues/%d/comments?per_page=100&page=%d", number, page), nil, &cs); err != nil {
			return err
		}
		for _, x := range cs {
			if x.User.Type == "Bot" && strings.HasPrefix(x.Body, marker) {
				if x.Body == body {
					return nil
				}
				return c.do("PATCH", fmt.Sprintf("/issues/comments/%d", x.ID), map[string]string{"body": body}, nil)
			}
		}
		if len(cs) < 100 {
			return c.do("POST", fmt.Sprintf("/issues/%d/comments", number), map[string]string{"body": body}, nil)
		}
	}
}
