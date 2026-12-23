// SPDX-License-Identifier: MIT

package policy

import (
	"encoding/json"
	"regexp"
)

var vitest = regexp.MustCompile(`\bvitest\b`)
var nodeTest = regexp.MustCompile(`\bnode\b.*--test\b`)

// Report is where a runner is told to write its results, when it will not reliably print them.
const Report = ".seaworthy-tests.xml"

// Install is the command that fetches a Node project's packages, or nothing if
// it needs none.
func Install(show func(string) ([]byte, bool)) string {
	b, ok := show("package.json")
	var pkg struct{ Dependencies, DevDependencies map[string]string }
	if !ok || json.Unmarshal(b, &pkg) != nil || len(pkg.Dependencies)+len(pkg.DevDependencies) == 0 {
		return ""
	}
	for _, x := range [][2]string{{"pnpm-lock.yaml", "pnpm install --frozen-lockfile"}, {"yarn.lock", "yarn install --frozen-lockfile"}, {"package-lock.json", "npm ci --no-audit --no-fund"}} {
		if _, ok := show(x[0]); ok {
			return x[1]
		}
	}
	return "npm install --no-audit --no-fund --no-package-lock"
}

// Detect fills in the commands nobody wrote down, for the test runners it knows.
func (p *Policy) Detect(show func(string) ([]byte, bool)) {
	p.hash = p.Hash()
	has := func(f string) bool { _, ok := show(f); return ok }
	var verify []string
	var res *Results
	if b, ok := show("package.json"); ok {
		var pkg struct{ Scripts map[string]string }
		json.Unmarshal(b, &pkg)
		if test := pkg.Scripts["test"]; test != "" {
			run := "npm"
			if has("pnpm-lock.yaml") {
				run = "pnpm"
			} else if has("yarn.lock") {
				run = "yarn"
			}
			verify = append(verify, run+" test")
			switch {
			case vitest.MatchString(test):
				res = &Results{Run: "npx --no-install vitest run --reporter=junit --outputFile=" + Report, File: Report} // Vitest 5 stopped printing it
			case nodeTest.MatchString(test):
				res = &Results{Run: "NODE_OPTIONS=--test-reporter=junit " + run + " test"}
			}
		}
	}
	if has("go.mod") {
		verify = append(verify, "go test ./...")
		if res == nil {
			res = &Results{Run: "go test -json ./..."}
		}
	}
	if has("pytest.ini") || has("conftest.py") || has("tests/conftest.py") || mentions(show, "pyproject.toml", "pytest") || mentions(show, "requirements.txt", "pytest") {
		verify = append(verify, "python3 -m pytest -q")
		if res == nil {
			res = &Results{Run: "python3 -m pytest -q --junitxml=" + Report, File: Report}
		}
	}
	p.Auto = len(p.Verify) == 0 && p.Results == nil
	if len(p.Verify) == 0 {
		p.Verify = verify
	}
	if p.Results == nil {
		p.Results = res
	}
}

func mentions(show func(string) ([]byte, bool), file, word string) bool {
	b, ok := show(file)
	return ok && regexp.MustCompile(`\b`+word+`\b`).Match(b)
}
