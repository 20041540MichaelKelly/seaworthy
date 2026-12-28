// SPDX-License-Identifier: MIT

package vuln

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func keys(ps []Package) string {
	var out []string
	for _, p := range Unique(ps) {
		out = append(out, p.Key())
	}
	return strings.Join(out, " ")
}

func TestRead(t *testing.T) {
	for _, c := range []struct{ file, text, want string }{
		{"package-lock.json", `{"lockfileVersion":3,"packages":{"":{"name":"x","version":"1.0.0"},"node_modules/a":{"version":"1.2.3"},"node_modules/a/node_modules/@s/b":{"version":"2.0.0"},"node_modules/w":{"link":true},"node_modules/alias":{"name":"real","version":"3.0.0"}}}`, "npm/@s/b@2.0.0 npm/a@1.2.3 npm/real@3.0.0"},
		{"web/package-lock.json", `{"lockfileVersion":1,"dependencies":{"a":{"version":"1.0.0","dependencies":{"b":{"version":"2.0.0"}}}}}`, "npm/a@1.0.0 npm/b@2.0.0"},
		{"pnpm-lock.yaml", "lockfileVersion: '9.0'\npackages:\n\n  '@s/b@2.0.0':\n    resolution: {}\n\n  a@1.2.3(react@18.0.0):\n    resolution: {}\n\n  /old/4.0.0:\n    resolution: {}\n", "npm/@s/b@2.0.0 npm/a@1.2.3 npm/old@4.0.0"},
		{"yarn.lock", "# yarn lockfile v1\n\n\"@s/b@^2.0.0\", \"@s/b@^2.1.0\":\n  version \"2.1.0\"\n\na@^1.0.0:\n  version \"1.2.3\"\n  resolved \"x\"\n", "npm/@s/b@2.1.0 npm/a@1.2.3"},
		{"requirements-dev.txt", "Django_Thing==4.0.1 ; python_version > '3'\nflask>=2\n# x==1\nuvicorn[standard]==0.20.0\n", "PyPI/django-thing@4.0.1 PyPI/uvicorn@0.20.0"},
		{"poetry.lock", "[[package]]\nname = \"Jinja2\"\nversion = \"3.0.0\"\n\n[package.extras]\nx = 1\n\n[[package]]\nname = \"flask\"\nversion = \"2.0.0\"\n", "PyPI/flask@2.0.0 PyPI/jinja2@3.0.0"},
		{"Pipfile.lock", `{"_meta":{},"default":{"flask":{"version":"==2.0.0"}},"develop":{"pytest":{"version":"==7.0.0"}}}`, "PyPI/flask@2.0.0 PyPI/pytest@7.0.0"},
		{"go.mod", "module github.com/me/app\n\ngo 1.22\n\nrequire github.com/one/line v1.0.0\n\nrequire (\n\tgolang.org/x/net v0.1.0 // indirect\n\tgithub.com/a/b/v2 v2.3.4\n\tgithub.com/c/d v3.0.0+incompatible\n\tgithub.com/e/f v1.0.0\n\tgithub.com/g/h v1.0.0\n)\n\nreplace github.com/e/f => ../f\n\nreplace github.com/g/h v1.0.0 => github.com/fork/h v1.0.9\n", "Go/github.com/a/b/v2@2.3.4 Go/github.com/c/d@3.0.0 Go/github.com/fork/h@1.0.9 Go/github.com/one/line@1.0.0 Go/golang.org/x/net@0.1.0"},
	} {
		ps, err := Read(c.file, []byte(c.text))
		if err != nil || keys(ps) != c.want {
			t.Errorf("%s:\n got %s\nwant %s (%v)", c.file, keys(ps), c.want, err)
		}
		if !Is(c.file) {
			t.Errorf("%s is not seen as a lockfile", c.file)
		}
	}
	if _, err := Read("package-lock.json", []byte("{")); err == nil {
		t.Error("a broken lockfile was read as empty")
	}
}

func TestScores(t *testing.T) {
	for v, want := range map[string]float64{
		"CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H": 9.8, "CVSS:3.1/AV:N/AC:L/PR:N/UI:R/S:C/C:L/I:L/A:N": 6.1,
		"CVSS:3.0/AV:L/AC:L/PR:L/UI:N/S:U/C:H/I:H/A:H": 7.8, "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:N/I:N/A:N": 0,
		"CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:C/C:H/I:H/A:H": 10, "CVSS:3.1/AV:N/AC:H/PR:N/UI:N/S:U/C:N/I:N/A:H": 5.9,
	} {
		if got, ok := cvss3(v); !ok || got != want {
			t.Errorf("%s: %v, want %v", v, got, want)
		}
	}
	if _, ok := cvss3("CVSS:3.1/AV:N"); ok {
		t.Error("scored half a vector")
	}
	for _, p := range [][2]string{{"1.2.3", "1.10.0"}, {"1.0.0-rc.1", "1.0.0"}, {"v1.0", "1.0.1"}, {"2.0.0b1", "2.0.0"}} {
		if !Less(p[0], p[1]) || Less(p[1], p[0]) {
			t.Errorf("%v out of order", p)
		}
	}
}

func TestLookup(t *testing.T) {
	recs := map[string]string{
		"GHSA-a": `{"id":"GHSA-a","summary":"Bad regex","aliases":["CVE-1"],"database_specific":{"severity":"HIGH"},"affected":[{"package":{"ecosystem":"npm","name":"a"},"ranges":[{"type":"SEMVER","events":[{"introduced":"0"},{"fixed":"0.9.0"}]},{"type":"SEMVER","events":[{"introduced":"1.0.0"},{"fixed":"1.4.0"}]}]}]}`,
		"GO-1":   `{"id":"GO-1","details":"Long story\nmore","aliases":["CVE-2","GHSA-b"],"affected":[{"package":{"ecosystem":"Go","name":"golang.org/x/net"},"ranges":[{"type":"SEMVER","events":[{"fixed":"0.7.0"}]}]}]}`,
		"GHSA-b": `{"id":"GHSA-b","aliases":["CVE-2"],"severity":[{"type":"CVSS_V3","score":"CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H"}]}`,
		"GHSA-w": `{"id":"GHSA-w","withdrawn":"2024-01-01T00:00:00Z"}`,
		"MAL-1":  `{"id":"MAL-1","summary":"Steals tokens","aliases":["GHSA-m"]}`,
		"GO-3":   `{"id":"GO-3","summary":"New","aliases":["CVE-3"]}`,
		"CVE-3":  `{"id":"CVE-3","severity":[{"type":"CVSS_V3","score":"CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H"}]}`,
		"GO-4":   `{"id":"GO-4","summary":"Newer","aliases":["CVE-4"]}`,
		"GHSA-t": `{"id":"GHSA-t","summary":"Taken over","database_specific":{"severity":"CRITICAL","cwe_ids":["CWE-506"]}}`,
		"GHSA-m": `{"id":"GHSA-m","summary":"Malware in evil","aliases":["MAL-1"],"database_specific":{"severity":"CRITICAL"}}`,
	}
	calls := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if id, ok := strings.CutPrefix(r.URL.Path, "/v1/vulns/"); ok {
			if recs[id] == "" {
				http.NotFound(w, r)
			}
			fmt.Fprint(w, recs[id])
			return
		}
		calls++
		var in struct {
			Queries []struct {
				Package struct{ Name string }
				Token   string `json:"page_token"`
			}
		}
		json.NewDecoder(r.Body).Decode(&in)
		var out []string
		for _, q := range in.Queries {
			switch {
			case q.Package.Name == "a" && q.Token == "":
				out = append(out, `{"next_page_token":"more"}`) // a page with nothing but a token
			case q.Package.Name == "a":
				out = append(out, `{"vulns":[{"id":"GHSA-a"},{"id":"GHSA-w"}]}`)
			case q.Package.Name == "golang.org/x/net":
				out = append(out, `{"vulns":[{"id":"GO-1"},{"id":"GHSA-b"}]}`)
			case q.Package.Name == "evil":
				out = append(out, `{"vulns":[{"id":"GHSA-m"},{"id":"MAL-1"}]}`)
			case q.Package.Name == "new":
				out = append(out, `{"vulns":[{"id":"GO-3"},{"id":"GO-4"}]}`)
			case q.Package.Name == "taken":
				out = append(out, `{"vulns":[{"id":"GHSA-t"}]}`)
			default:
				out = append(out, `{}`)
			}
		}
		fmt.Fprintf(w, `{"results":[%s]}`, strings.Join(out, ","))
	}))
	defer s.Close()
	o := &OSV{URL: s.URL, HTTP: s.Client()}
	hs, err := o.Lookup([]Package{{"npm", "a", "1.2.3", "l"}, {"npm", "fine", "1.0.0", "l"}, {"Go", "golang.org/x/net", "0.1.0", "go.mod"}, {"npm", "evil", "1.0.0", "l"}, {"Go", "new", "1.0.0", "l"}, {"PyPI", "taken", "1.0.0", "l"}})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, h := range hs {
		got = append(got, fmt.Sprintf("%s %s %s fixed:%s malware:%v", h.Package.Name, h.ID, h.Severity, h.Fixed, h.Malware))
	}
	want := "a CVE-1 high fixed:1.4.0 malware:false\ngolang.org/x/net CVE-2 critical fixed:0.7.0 malware:false\nevil MAL-1 critical fixed: malware:true\nnew CVE-3 critical fixed: malware:false\nnew CVE-4 unknown fixed: malware:false\ntaken GHSA-t critical fixed: malware:true"
	if strings.Join(got, "\n") != want || calls != 2 {
		t.Errorf("%d calls, got\n%s", calls, strings.Join(got, "\n"))
	}
	if hs[1].Summary != "Long story" {
		t.Errorf("summary %q", hs[1].Summary)
	}
}

func TestLookupFailsLoudly(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"results":[]}`) }))
	defer s.Close()
	if _, err := (&OSV{URL: s.URL, HTTP: s.Client()}).Lookup([]Package{{"npm", "a", "1", "l"}}); err == nil {
		t.Error("a missing answer was taken as good news")
	}
}

// A record the search named has to be there. One it was only related to need not be.
func TestMissingRecordFails(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `{"results":[{"vulns":[{"id":"GHSA-gone"}]}]}`)
	}))
	defer s.Close()
	if hs, err := (&OSV{URL: s.URL, HTTP: s.Client()}).Lookup([]Package{{"npm", "a", "1", "l"}}); err == nil {
		t.Errorf("a missing record was taken as good news: %v", hs)
	}
}
