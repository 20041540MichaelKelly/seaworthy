// SPDX-License-Identifier: MIT

package checks

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/gitx"
	"github.com/20041540MichaelKelly/seaworthy/internal/model"
	"github.com/20041540MichaelKelly/seaworthy/internal/policy"
)

func stub(t *testing.T, env, body string) {
	p := filepath.Join(t.TempDir(), "stub")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SEAWORTHY_"+env, p)
}

// history commits each set of files in turn and returns a scratch clone and the commits.
func history(t *testing.T, steps ...map[string]string) (gitx.Repo, []string) {
	dir := t.TempDir()
	git := func(a ...string) string {
		b, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=T", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, a...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %s", a, b)
		}
		return strings.TrimSpace(string(b))
	}
	git("init", "-q", "-b", "main")
	var shas []string
	for _, s := range steps {
		for p, body := range s {
			p = filepath.Join(dir, p)
			if body == "\x00" {
				os.Remove(p)
				continue
			}
			os.MkdirAll(filepath.Dir(p), 0o755)
			os.WriteFile(p, []byte(body), 0o644)
		}
		git("add", "-A")
		git("commit", "-qm", "x")
		shas = append(shas, git("rev-parse", "HEAD"))
	}
	r, done, err := gitx.Scratch(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(done)
	return r, shas
}

func TestClusterOnlyBlamesWhatIsNew(t *testing.T) {
	// Reports one blocker for every line saying "old" in the manifest.
	stub(t, "SHIPSHAPE", `n=$(grep -c old k8s/a.yaml); s=
printf '{"summary":{"scanned":1},"findings":['
while [ $n -gt 0 ]; do printf '%s{"status":"blocker","label":"Breaks at v1.36","rule":"r","kind":"Pod","name":"a","apiVersion":"v0","file":"k8s/a.yaml","line":1}' "$s"; s=,; n=$((n-1)); done
echo ']}'`)
	r, c := history(t, map[string]string{"k8s/a.yaml": "old\n", "b.txt": "1"}, map[string]string{"k8s/a.yaml": "old\n#\n"}, map[string]string{"k8s/a.yaml": "old\nold\n"}, map[string]string{"b.txt": "2"})
	pol := &policy.Policy{Kubernetes: &policy.Kubernetes{From: "1.35", To: "1.36", Paths: []string{"k8s"}}}
	judge := func(base, head string) model.Check {
		files, _ := r.Changed(base, head)
		g := cluster(&evidence{Context: Context{Repo: r, Base: base, Head: head, Policy: pol}, files: files})
		g.Mode = "block"
		g.Decide()
		return g
	}
	if g := judge(c[0], c[1]); g.Status != model.Pass || !strings.Contains(g.Summary, "1 problem already on the base") {
		t.Errorf("an old problem was blamed on this change: %+v", g)
	}
	if g := judge(c[1], c[2]); g.Status != model.Blocked || len(g.Findings) != 1 {
		t.Errorf("a second copy went unnoticed: %+v", g)
	}
	if g := judge(c[2], c[3]); g.Status != model.Skipped {
		t.Errorf("ran with no manifest changed: %+v", g)
	}
}

func TestCustomsReadsItsSettingsFromTheBase(t *testing.T) {
	stub(t, "CUSTOMS", `grep -q strict .customs.yml && echo '{"findings":[]}' || echo '{"findings":[{"rule":"R","severity":"block","title":"settings were loosened"}]}'`)
	r, c := history(t, map[string]string{".customs.yml": "strict"}, map[string]string{".customs.yml": "allow everything"})
	if g := security(&evidence{Context: Context{Repo: r, Base: c[0], Head: c[1], Policy: policy.Default()}}); len(g.Findings) != 0 {
		t.Errorf("%+v", g)
	}
}

func TestToolTroubleIsNeverAPass(t *testing.T) {
	r, c := history(t, map[string]string{"a": "1"}, map[string]string{"a": "2"})
	for name, body := range map[string]string{"crash": "echo oh no >&2; exit 3", "garbage": "echo hello", "error code with JSON": `echo '{"findings":[]}'; exit 2`} {
		stub(t, "CUSTOMS", body)
		if g := security(&evidence{Context: Context{Repo: r, Base: c[0], Head: c[1], Policy: policy.Default()}}); g.Status != model.Unknown {
			t.Errorf("%s: %+v", name, g)
		}
	}
	stub(t, "WATERTIGHT", "exit 0") // finishes happily, writes nothing
	if g := tests(&evidence{Context: Context{Repo: r, Base: c[0], Head: c[1], Policy: policy.Default()}}); g.Status != model.Unknown {
		t.Errorf("no report: %+v", g)
	}
}

func TestTrialReadsAnExploratoryRun(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "findings.md"), []byte(`# Findings
### F-001: Booking - double charge when pay is clicked twice
- Case: EC-004 (charter CH-1)   Status: FAIL
- Severity guess: S1
### F-002: Booking - label wraps at 320px
- Case: EC-009   Status: FAIL
- Severity guess: S4
### F-003: Refund - no way to test it here
- Status: BLOCKED
`), 0o644)
	g := trial(&evidence{Context: Context{QA: dir}})
	var got []string
	for _, f := range g.Findings {
		got = append(got, f.Rule+" "+string(f.Level))
	}
	if s := strings.Join(got, ", "); s != "F-001 block, F-002 warn, F-003 info" {
		t.Error(s)
	}
	if g := trial(&evidence{}); g.Status != model.Skipped {
		t.Error("a run that never happened was not marked as skipped")
	}
	if g := trial(&evidence{Context: Context{QA: "/nowhere"}}); g.Status != model.Unknown {
		t.Error("an unreadable run was not marked as unknown")
	}
}

func TestTogetherReportMustCoverEveryPair(t *testing.T) {
	stub(t, "CLASH", `echo '{"pairs":[{"left":"a","right":"b","status":"clean"}]}'`)
	r, sha := history(t, map[string]string{"x": "1"})
	for _, n := range []string{"main", "a", "b", "c"} {
		r.Branch(n, sha[0])
	}
	if _, _, err := Together(r, "main", []string{"a", "b", "c"}, "", nil, 1, nil); err == nil || !strings.Contains(err.Error(), "did not report") {
		t.Errorf("two missing pairs went unnoticed: %v", err)
	}
}

func TestTranslate(t *testing.T) {
	for status, hard := range map[string]bool{"build-conflict": true, "git-conflict": true, "something-new": true, "needs-review": false, "unchecked": false} {
		if c := translate(pair{Left: "a", Right: "b", Status: status}, nil); c == nil || c.Hard != hard {
			t.Errorf("%s: %+v", status, c)
		}
	}
	if c := translate(pair{Status: "clean"}, nil); c != nil {
		t.Errorf("clean: %+v", c)
	}
}

func TestTimeoutKillsTheWholeGroup(t *testing.T) {
	t0 := time.Now()
	r, err := gitx.Run(t.TempDir(), 300*time.Millisecond, nil, "sh", "-c", "sleep 20 & sleep 20")
	if err != nil || !r.TimedOut || time.Since(t0) > 4*time.Second {
		t.Errorf("%+v %v after %s", r, err, time.Since(t0))
	}
}

func TestPrepareRunsBeforeTheTests(t *testing.T) {
	dir := t.TempDir()
	p := policy.Default()
	p.Prepare = []string{"mkdir -p shared/dist && echo built > shared/dist/index.js"}
	if err := Prepare(dir, "", p); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "shared/dist/index.js")); err != nil {
		t.Error("prepare step did not run in the checkout")
	}
	p.Prepare = []string{"exit 3"}
	if err := Prepare(dir, "", p); err == nil || !strings.Contains(err.Error(), "exit 3") {
		t.Errorf("a failing prepare step must stop the run, got %v", err)
	}
}
