// SPDX-License-Identifier: MIT

package github

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOneIssueIsKeptUpToDate(t *testing.T) {
	var issue map[string]string // the one issue, once it exists
	var log []string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			// A person's issue that copies the marker must be left alone.
			out := `[{"number":1,"state":"open","body":"<!-- seaworthy-scan --> mine","user":{"type":"User"}}`
			if issue != nil {
				b, _ := json.Marshal(issue["body"])
				title, _ := json.Marshal(issue["title"])
				out += fmt.Sprintf(`,{"number":2,"state":"%s","title":%s,"body":%s,"user":{"type":"Bot"}}`, issue["state"], title, b)
			}
			fmt.Fprint(w, out+"]")
			return
		}
		log = append(log, r.Method+" "+strings.TrimPrefix(r.URL.Path, "/repos/o/r"))
		if issue == nil {
			issue = map[string]string{"state": "open"}
		}
		json.NewDecoder(r.Body).Decode(&issue)
		fmt.Fprint(w, "{}")
	}))
	defer s.Close()
	c := &Client{API: s.URL, Token: "t", Repo: "o/r", HTTP: s.Client()}
	for _, step := range []struct {
		body  string
		clean bool
		want  string
	}{
		{"nothing", true, ""},
		{"one", false, "POST /issues"},
		{"one", false, ""},
		{"two", false, "PATCH /issues/2"},
		{"none", true, "PATCH /issues/2"},
		{"none", true, ""},
		{"three", false, "PATCH /issues/2"},
	} {
		log = nil
		if err := c.Issue("title", step.body, step.clean); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(log, ", "); got != step.want {
			t.Errorf("%s: %q, want %q", step.body, got, step.want)
		}
	}
	if issue["state"] != "open" {
		t.Error("not reopened")
	}
}
