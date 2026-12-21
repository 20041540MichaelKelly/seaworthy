package gates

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

func TestShipshapeOnlyBlamesWhatIsNew(t *testing.T) {
	// Reports one blocker for every line saying "old" in the manifest.
	stub(t, "SHIPSHAPE", `n=$(grep -c old k8s/a.yaml); s=
printf '{"summary":{"scanned":1},"findings":['
while [ $n -gt 0 ]; do printf '%s{"status":"blocker","label":"Breaks at v1.36","rule":"r","kind":"Pod","name":"a","apiVersion":"v0","file":"k8s/a.yaml","line":1}' "$s"; s=,; n=$((n-1)); done
echo ']}'`)
	r, c := history(t, map[string]string{"k8s/a.yaml": "old\n", "b.txt": "1"}, map[string]string{"k8s/a.yaml": "old\n#\n"}, map[string]string{"k8s/a.yaml": "old\nold\n"}, map[string]string{"b.txt": "2"})
	pol := policy.Gate{Mode: "block", Current: "1.35", Target: "1.36", Paths: []string{"k8s"}}
	judge := func(base, head string) model.Gate {
		files, _ := r.Changed(base, head)
		g := shipshape(Context{Repo: r, Base: base, Head: head}, pol, files)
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
	if g := customs(Context{Repo: r, Base: c[0], Head: c[1]}, policy.Gate{}); len(g.Findings) != 0 {
		t.Errorf("%+v", g)
	}
}

func TestToolTroubleIsNeverAPass(t *testing.T) {
	r, c := history(t, map[string]string{"a": "1"}, map[string]string{"a": "2"})
	for name, body := range map[string]string{"crash": "echo oh no >&2; exit 3", "garbage": "echo hello", "error code with JSON": `echo '{"findings":[]}'; exit 2`} {
		stub(t, "CUSTOMS", body)
		if g := customs(Context{Repo: r, Base: c[0], Head: c[1]}, policy.Gate{}); g.Status != model.Unknown {
			t.Errorf("%s: %+v", name, g)
		}
	}
	stub(t, "WATERTIGHT", "exit 0") // finishes happily, writes nothing
	if g := watertight(Context{Repo: r, Base: c[0], Head: c[1]}); g.Status != model.Unknown {
		t.Errorf("no report: %+v", g)
	}
}

func TestEdgehound(t *testing.T) {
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
	g := edgehound(Context{QA: dir})
	var got []string
	for _, f := range g.Findings {
		got = append(got, f.Rule+" "+string(f.Level))
	}
	if s := strings.Join(got, ", "); s != "F-001 block, F-002 warn, F-003 info" {
		t.Error(s)
	}
	if g := edgehound(Context{}); g.Status != model.Skipped {
		t.Error("a run that never happened was not marked as skipped")
	}
	if g := edgehound(Context{QA: "/nowhere"}); g.Status != model.Unknown {
		t.Error("an unreadable run was not marked as unknown")
	}
}

func TestClashReportMustCoverEveryPair(t *testing.T) {
	stub(t, "CLASH", `echo '{"pairs":[{"left":"a","right":"b","status":"clean"}]}'`)
	if _, _, err := Clash(gitx.Repo{Dir: t.TempDir()}, "main", []string{"a", "b", "c"}, "", nil); err == nil {
		t.Error("two missing pairs went unnoticed")
	}
}

func TestTranslate(t *testing.T) {
	for status, hard := range map[string]bool{"build-conflict": true, "git-conflict": true, "something-new": true, "needs-review": false, "unchecked": false} {
		if c := translate(pair{Left: "a", Right: "b", Status: status}); c == nil || c.Hard != hard {
			t.Errorf("%s: %+v", status, c)
		}
	}
	if c := translate(pair{Status: "clean"}); c != nil {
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
