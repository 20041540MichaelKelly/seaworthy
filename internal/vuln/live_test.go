// SPDX-License-Identifier: MIT

package vuln

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// TestLive asks the real database, so that a change in what it answers, or in
// how it wants to be asked, is noticed here first. It runs where
// SEAWORTHY_LIVE is set, which is on GitHub.
func TestLive(t *testing.T) {
	if os.Getenv("SEAWORTHY_LIVE") == "" {
		t.Skip("SEAWORTHY_LIVE is not set")
	}
	src := FromEnv()
	for _, c := range []struct {
		p                   Package
		id, severity, fixed string // of one problem that has been known for years, or nothing
	}{
		{Package{"npm", "minimist", "1.2.5", "package-lock.json"}, "CVE-2021-44906", "critical", "1.2.6"},
		{Package{"npm", "minimist", "1.2.8", "package-lock.json"}, "", "", ""},
		{Package{"npm", "@babel/traverse", "7.22.0", "package-lock.json"}, "CVE-2023-45133", "critical", "7.23.2"},
		{Package{"PyPI", "pyyaml", "5.3", "uv.lock"}, "CVE-2020-1747", "critical", "5.3.1"},
		{Package{"PyPI", "jinja2", "2.10", "uv.lock"}, "CVE-2019-10906", "high", "2.10.1"},
		{Package{"PyPI", "iniconfig", "2.0.0", "uv.lock"}, "", "", ""},
		{Package{"Go", "golang.org/x/text", "0.3.5", "go.mod"}, "CVE-2021-38561", "high", "0.3.7"},
		{Package{"Go", "github.com/tidwall/match", "1.2.2", "go.mod"}, "", "", ""},
		{Package{"Go", "golang.org/x/crypto", "0.0.0-20200622213623-75b288015ac9", "go.mod"}, "CVE-2020-29652", "high", "0.0.0-20201216223049-8b5274cf687f"},
		{Package{"npm", "a-package-nobody-has-made-7f3a", "1.0.0", "package-lock.json"}, "", "", ""},
	} {
		hits, err := src.Lookup([]Package{c.p})
		if err != nil {
			t.Fatalf("%s: %v", c.p.Key(), err)
		}
		var found *Hit
		for i, h := range hits {
			t.Logf("%s: %s %s fixed:%s malware:%v %v %q", c.p.Key(), h.ID, h.Severity, h.Fixed, h.Malware, h.Others, h.Summary)
			if h.ID == c.id {
				found = &hits[i]
			}
		}
		switch {
		case c.id == "" && len(hits) > 0:
			t.Errorf("%s: nothing was known about it", c.p.Key())
		case c.id != "" && found == nil:
			t.Errorf("%s: %s is not among %d", c.p.Key(), c.id, len(hits))
		case found != nil && (found.Severity != c.severity || found.Fixed != c.fixed):
			t.Errorf("%s: %s is %s and fixed in %s, want %s and %s", c.p.Key(), c.id, found.Severity, found.Fixed, c.severity, c.fixed)
		}
	}

	// A big lockfile takes several requests, and the answers have to land on the right packages.
	var many []Package
	for i := 0; i < 1300; i++ {
		many = append(many, Package{"npm", fmt.Sprintf("a-package-nobody-has-made-%d", i), "1.0.0", "l"})
	}
	many[7], many[1201] = Package{"npm", "minimist", "1.2.5", "l"}, Package{"PyPI", "pyyaml", "5.3", "l"}
	start := time.Now()
	hits, err := src.Lookup(many)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d packages in %s", len(many), time.Since(start).Round(time.Millisecond))
	at := map[string]bool{}
	for _, h := range hits {
		at[h.Package.Key()] = true
	}
	if len(at) != 2 || !at[many[7].Key()] || !at[many[1201].Key()] {
		t.Errorf("found in %v", at)
	}

	// Known malware always has to stop a change.
	for _, p := range []Package{{"npm", "flatmap-stream", "0.1.1", "l"}, {"npm", "event-stream", "3.3.6", "l"}, {"PyPI", "ctx", "0.2.6", "l"}} {
		hits, err := src.Lookup([]Package{p})
		if err != nil {
			t.Fatal(err)
		}
		bad := false
		for _, h := range hits {
			t.Logf("%s: %s %s malware:%v %v %q", p.Key(), h.ID, h.Severity, h.Malware, h.Others, strings.TrimSpace(h.Summary))
			bad = bad || h.Malware || h.Severity == "critical"
		}
		if !bad {
			t.Errorf("%s is malware, and would have been let in", p.Key())
		}
	}
}
