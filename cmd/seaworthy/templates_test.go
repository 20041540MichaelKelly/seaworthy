// SPDX-License-Identifier: MIT

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// jobs splits a workflow into its jobs, comments left out.
func jobs(t *testing.T, file string) map[string]string {
	b, err := templates.ReadFile("templates/" + file)
	if err != nil {
		t.Fatal(err)
	}
	s := regexp.MustCompile(`(?m)(^|\s)#.*$`).ReplaceAllString(string(b), "")
	_, s, _ = strings.Cut(s, "\njobs:\n")
	at := regexp.MustCompile(`(?m)^  ([\w-]+):$`).FindAllStringSubmatchIndex(s, -1)
	out := map[string]string{}
	for i, m := range at {
		end := len(s)
		if i+1 < len(at) {
			end = at[i+1][0]
		}
		out[s[m[2]:m[3]]] = s[m[0]:end]
	}
	return out
}

func TestWorkflowsKeepSecretsAwayFromPullRequestCode(t *testing.T) {
	runs := regexp.MustCompile(`command: (check|plan)\b`)
	n := 0
	for _, f := range []string{"seaworthy.yml", "seaworthy-plan.yml", "seaworthy-scan.yml"} {
		for name, j := range jobs(t, f) {
			if !runs.MatchString(j) {
				continue
			}
			n++
			for _, not := range []string{"JIRA_API_TOKEN", "github.token", ": write", "actions/cache"} {
				if strings.Contains(j, not) {
					t.Errorf("%s, job %s runs pull request code and has %s", f, name, not)
				}
			}
			if !strings.Contains(j, "persist-credentials: false") {
				t.Errorf("%s, job %s leaves git credentials behind", f, name)
			}
		}
	}
	if n != 2 {
		t.Errorf("found %d jobs that run pull request code, not 2", n)
	}
}

func TestEveryJobCanFetchTheAction(t *testing.T) {
	for _, f := range []string{"seaworthy.yml", "seaworthy-plan.yml", "seaworthy-scan.yml"} {
		b, _ := templates.ReadFile("templates/" + f)
		all := strings.Contains(string(b), "\npermissions:\n  contents: read\n")
		for name, j := range jobs(t, f) {
			if own := strings.Contains(j, "permissions:"); own && !strings.Contains(j, "contents: read") || !own && !all {
				t.Errorf("%s, job %s cannot read contents, so it cannot fetch the action from a private repository", f, name)
			}
		}
	}
}

func TestTheCheckRunsWhateverBecameOfJira(t *testing.T) {
	js := jobs(t, "seaworthy.yml")
	if !strings.Contains(js["check"], "!cancelled()") {
		t.Error("if Jira is down the check is skipped, which GitHub shows as a pass")
	}
	if !strings.Contains(js["tickets"], "vars.JIRA_BASE_URL != ''") {
		t.Error("starts a machine to read Jira where there is no Jira")
	}
}

func TestABriefUsesTheLastPlan(t *testing.T) {
	t.Setenv("SEAWORTHY_HOME", t.TempDir())
	dir := t.TempDir()
	git := func(a ...string) {
		if b, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=T", "-c", "user.email=t@example.com"}, a...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", a, b)
		}
	}
	git("init", "-q", "-b", "main")
	git("commit", "-q", "--allow-empty", "-m", "one")
	git("branch", "a")
	if _, err := briefCmd([]string{"a", "--repo", dir}); err == nil || !strings.Contains(err.Error(), "run: seaworthy plan") {
		t.Errorf("no plan yet: %v", err)
	}
	at, err := last(dir, "plan")
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(at, "plan.json"), []byte(`{"schema":2,"base":"main","prs":[{"name":"a","head":"0123456789012345678901234567890123456789"}],"slots":[{"name":"a","place":"fix"}]}`), 0o600)
	if _, err := briefCmd([]string{"a", "--repo", dir}); err == nil || !strings.Contains(err.Error(), "has moved since") {
		t.Errorf("the branch has moved: %v", err)
	}
	if b, _ := exec.Command("git", "-C", dir, "status", "--porcelain", "--ignored").Output(); len(b) > 0 {
		t.Errorf("left something in the repository: %s", b)
	}
}
