// SPDX-License-Identifier: MIT

package gitx

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func running(t *testing.T, pid string) bool {
	t.Helper()
	out, _ := exec.Command("ps", "-o", "stat=", "-p", pid).Output()
	s := strings.TrimSpace(string(out))
	return s != "" && !strings.HasPrefix(s, "Z")
}

// A tool may start others in groups of their own. Being asked to stop is what
// lets it stop those too.
const tool = `trap 'kill $(cat inner); exit' TERM; setsid sh -c 'echo $$ > inner; exec sleep 60' & while :; do sleep 0.05; done`

func TestStoppingReachesWhatAToolStarted(t *testing.T) {
	for name, stop := range map[string]func(){"when time is up": nil, "when told to stop": Stop} {
		dir := t.TempDir()
		limit := 700 * time.Millisecond
		if stop != nil {
			limit = time.Minute
			time.AfterFunc(700*time.Millisecond, stop)
		}
		if _, err := Run(dir, limit, nil, "bash", "-c", tool); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(dir, "inner"))
		if err != nil {
			t.Fatal(err)
		}
		if running(t, strings.TrimSpace(string(b))) {
			t.Errorf("%s: something is still running", name)
		}
	}
}

func TestSweepingUp(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	long := time.Now().Add(-30 * time.Hour)
	for _, d := range []string{"seaworthy-123", "seaworthy-notes", "seaworthy-456"} {
		os.Mkdir(filepath.Join(tmp, d), 0o755)
		if d != "seaworthy-456" {
			os.Chtimes(filepath.Join(tmp, d), long, long)
		}
	}
	Sweep()
	left, _ := filepath.Glob(filepath.Join(tmp, "*"))
	if len(left) != 2 || filepath.Base(left[0]) != "seaworthy-456" || filepath.Base(left[1]) != "seaworthy-notes" {
		t.Errorf("left %v", left)
	}
}

func TestPythonComesFromTheScratchCheckout(t *testing.T) {
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, PythonHome), 0o755)
	os.WriteFile(filepath.Join(dir, PythonHome, PythonPaths), []byte("src\n."), 0o644)
	t.Setenv("PYTHONPATH", "/mine")
	r, err := Run(dir, time.Minute, []string{"PATH=/usr/bin:/bin"}, "sh", "-c", "echo $PATH; echo $PYTHONPATH")
	if err != nil || r.Out != filepath.Join(dir, ".venv/bin")+":/usr/bin:/bin\n/mine:"+filepath.Join(dir, "src")+":"+dir+"\n" {
		t.Errorf("%v %q", err, r.Out)
	}
}
