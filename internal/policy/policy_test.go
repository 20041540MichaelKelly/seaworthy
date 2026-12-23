// SPDX-License-Identifier: MIT

package policy

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/model"
)

func TestParseRejectsMistakes(t *testing.T) {
	for name, in := range map[string]string{
		"typo in a key":        `{"check":{"tests":"block"}}`,
		"unknown check":        `{"checks":{"test":"block"}}`,
		"effects off":          `{"checks":{"effects":"off"}}`,
		"unknown mode":         `{"checks":{"tests":"blok"}}`,
		"the old layout":       `{"gates":{"clash":{"mode":"block"}}}`,
		"no versions":          `{"kubernetes":{"from":"1.35"}}`,
		"no ticket prefix":     `{"tickets":{}}`,
		"wrong ticket prefix":  `{"tickets":{"projects":["ads-"]}}`,
		"severity nobody uses": `{"vulnerabilities":"severe"}`,
		"no time to test":      `{"verifyMinutes":0}`,
		"empty prepare step":   `{"prepare":[" "]}`,
		"waiver for ever":      `{"waivers":[{"rule":"CUS401","by":"a","reason":"b"}]}`,
		"waiver by nobody":     `{"waivers":[{"rule":"CUS401","reason":"b","until":"2027-01-01"}]}`,
		"waiver bad pattern":   `{"waivers":[{"rule":"C","by":"a","reason":"b","until":"2027-01-01","path":"[x"}]}`,
	} {
		if _, err := Parse([]byte(in)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestAnEmptyPolicyIsStrict(t *testing.T) {
	p, err := Parse([]byte("{}"))
	if err != nil {
		t.Fatal(err)
	}
	for c, want := range map[string]string{"security": "block", "tests": "block", "together": "block", "effects": "warn", "trial": "block", "tickets": "off", "cluster": "off"} {
		if p.Mode(c) != want {
			t.Errorf("%s is %s, want %s", c, p.Mode(c), want)
		}
	}
	for sev, want := range map[string]bool{"critical": true, "high": true, "medium": false, "low": false, "unknown": false} {
		if p.Blocks(sev) != want {
			t.Errorf("%s blocks: %v", sev, !want)
		}
	}
	p.Vulnerabilities = "off"
	if p.Blocks("critical") {
		t.Error("off still blocks")
	}
}

func TestFloorOnlyTightens(t *testing.T) {
	repo, err := Parse([]byte(`{"checks":{"security":"off","tests":"warn"},"vulnerabilities":"critical","tickets":{"projects":["WEB"]}}`))
	if err != nil {
		t.Fatal(err)
	}
	org, err := Parse([]byte(`{"checks":{"tests":"warn","together":"warn"},"vulnerabilities":"medium","kubernetes":{"from":"1.35","to":"1.36"},"tickets":{"projects":["ADS"],"strict":true},"verify":["make test"],"prepare":["make gen"]}`))
	if err != nil {
		t.Fatal(err)
	}
	raised := repo.Floor(org)
	for c, want := range map[string]string{"security": "block", "tests": "warn", "together": "block", "cluster": "block"} {
		if repo.Mode(c) != want {
			t.Errorf("%s is %s, want %s", c, repo.Mode(c), want)
		}
	}
	if repo.Vulnerabilities != "medium" || repo.Kubernetes.To != "1.36" || !repo.Tickets.Strict || repo.Tickets.Projects[0] != "WEB" || repo.Verify[0] != "make test" || repo.Prepare[0] != "make gen" {
		t.Errorf("%+v", repo)
	}
	if len(raised) != 3 { // security, cluster and vulnerabilities
		t.Errorf("raised %v", raised)
	}
	loose, _ := Parse([]byte(`{"vulnerabilities":"off"}`))
	if tight, _ := Parse([]byte(`{"vulnerabilities":"low"}`)); len(tight.Floor(loose)) != 0 || tight.Vulnerabilities != "low" {
		t.Error("the company policy loosened a stricter repository")
	}
}

func TestWaiversExpire(t *testing.T) {
	p, err := Parse([]byte(`{"waivers":[{"rule":"CVE-2026-1","path":"web/*.json","by":"Mia","reason":"not reachable","until":"2026-12-31"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	last, after := time.Date(2026, 12, 31, 23, 0, 0, 0, time.UTC), time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		rule, aka, file string
		at              time.Time
		want            bool
	}{
		{"CVE-2026-1", "", "web/package-lock.json", last, true},
		{"GHSA-x", "CVE-2026-1", "web/package-lock.json", last, true}, // the same problem under another number
		{"CVE-2026-1", "", "web/package-lock.json", after, false},
		{"CVE-2026-1", "", "api/package-lock.json", last, false},
		{"CVE-2026-2", "", "web/package-lock.json", last, false},
	} {
		fs := []model.Finding{{Rule: c.rule, Aka: []string{c.aka}, File: c.file}}
		p.Waive(fs, c.at)
		if got := strings.Contains(fs[0].Waived, "Mia"); got != c.want {
			t.Errorf("%+v: waived %v", c, got)
		}
	}
	if len(p.Expired(after)) != 1 || len(p.Expired(last)) != 0 {
		t.Error("expiry is off by a day")
	}
}

func TestDetect(t *testing.T) {
	for name, c := range map[string]struct {
		files   map[string]string
		verify  []string
		results string
	}{
		"node":    {map[string]string{"package.json": `{"scripts":{"test":"node --test"}}`}, []string{"npm test"}, "NODE_OPTIONS=--test-reporter=junit npm test"},
		"vitest":  {map[string]string{"package.json": `{"scripts":{"test":"vitest run"},"devDependencies":{"vitest":"3"}}`, "package-lock.json": "{}"}, []string{"npm test"}, "npx --no-install vitest run --reporter=junit --outputFile=.seaworthy-tests.xml"},
		"pnpm":    {map[string]string{"package.json": `{"scripts":{"test":"vitest run"},"devDependencies":{"vitest":"3"}}`, "pnpm-lock.yaml": ""}, []string{"pnpm test"}, "npx --no-install vitest run --reporter=junit --outputFile=.seaworthy-tests.xml"},
		"go":      {map[string]string{"go.mod": "module x"}, []string{"go test ./..."}, "go test -json ./..."},
		"python":  {map[string]string{"pyproject.toml": "[tool.pytest.ini_options]"}, []string{"python3 -m pytest -q"}, "python3 -m pytest -q --junitxml=.seaworthy-tests.xml"},
		"nothing": {nil, nil, ""},
		"unknown": {map[string]string{"package.json": `{"scripts":{"test":"mocha"}}`}, []string{"npm test"}, ""},
	} {
		p := Default()
		was := p.Hash()
		p.Detect(func(f string) ([]byte, bool) { s, ok := c.files[f]; return []byte(s), ok })
		got := ""
		if p.Results != nil {
			got = p.Results.Run
		}
		if !reflect.DeepEqual(p.Verify, c.verify) || got != c.results || p.Hash() != was {
			t.Errorf("%s: %v, %q", name, p.Verify, got)
		}
	}
	p, _ := Parse([]byte(`{"verify":["make"],"results":{"run":"make report"}}`))
	p.Detect(func(f string) ([]byte, bool) { return []byte("module x"), f == "go.mod" })
	if p.Verify[0] != "make" || p.Results.Run != "make report" {
		t.Error("what was written down was replaced")
	}
}

func TestInstall(t *testing.T) {
	for want, files := range map[string]map[string]string{
		"":                               {"package.json": `{"scripts":{"test":"node --test"}}`, "package-lock.json": "{}"},
		"npm ci --no-audit --no-fund":    {"package.json": `{"dependencies":{"a":"1"}}`, "package-lock.json": "{}"},
		"pnpm install --frozen-lockfile": {"package.json": `{"devDependencies":{"a":"1"}}`, "pnpm-lock.yaml": ""},
		"npm install --no-audit --no-fund --no-package-lock": {"package.json": `{"dependencies":{"a":"1"}}`},
	} {
		if got := Install(func(f string) ([]byte, bool) { s, ok := files[f]; return []byte(s), ok }); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}

func TestTheOldNameForTrialStillWorks(t *testing.T) {
	p, err := Parse([]byte(`{"checks":{"screens":"warn"}}`))
	if err != nil || p.Mode("trial") != "warn" {
		t.Errorf("%v, %v", p, err)
	}
	if _, err := Parse([]byte(`{"checks":{"screens":"warn","trial":"block"}}`)); err == nil {
		t.Error("two answers to one question were accepted")
	}
}
