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

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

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
		if _, err := Run(dir, limit, nil, "bash", "-c", tool); (err != nil) != (stop != nil) {
			t.Fatal(err)
		}
		if stop != nil { // and what was going on does not simply carry on
			if _, err := Run(dir, limit, nil, "touch", "more"); err != errStopped {
				t.Errorf("another command was started: %v", err)
			}
			late := filepath.Join(t.TempDir(), "late")
			os.Mkdir(late, 0o755)
			if keep(late); exists(late) {
				t.Error("a folder made at the last moment is still there")
			}
			live.over = false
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

func TestTheYarnAProjectNames(t *testing.T) {
	bin, dir := t.TempDir(), t.TempDir()
	put := func(p, s string) {
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(s), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	put(filepath.Join(bin, "yarn"), "#!/bin/sh\necho 1.22.22\n")
	put(filepath.Join(bin, "corepack"), "#!/bin/sh\n[ \"$1 $2\" = 'enable --install-directory' ] && printf '#!/bin/sh\\necho the named one' > \"$3/yarn\" && chmod +x \"$3/yarn\"\n")
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	os.MkdirAll(filepath.Join(dir, ".git"), 0o755)
	os.MkdirAll(filepath.Join(dir, "packages/a"), 0o755)
	for _, c := range []struct{ pkg, in, want string }{
		{`{"name":"x"}`, "", "1.22.22"},
		{`{"packageManager": "yarn@1.22.19"}`, "", "1.22.22"},
		{`{"packageManager": "yarn@4.10.0+sha512.8dd1"}`, "", "the named one"},
		{`{"packageManager": "yarn@4.10.0"}`, "packages/a", "the named one"},
	} {
		put(filepath.Join(dir, "package.json"), c.pkg)
		r, err := Run(filepath.Join(dir, c.in), time.Minute, nil, "sh", "-c", "yarn -v")
		if err != nil || strings.TrimSpace(r.Out) != c.want {
			t.Errorf("%s: %q %v", c.pkg, r.Out, err)
		}
	}
	put(filepath.Join(dir, ".yarn/releases/yarn-4.cjs"), "")
	if r, _ := Run(dir, time.Minute, nil, "sh", "-c", "yarn -v"); strings.TrimSpace(r.Out) != "1.22.22" {
		t.Errorf("it brings its own: %q", r.Out)
	}
	if d := shims.dir; !exists(d) {
		t.Error("no folder of its own")
	} else if Tidy(); exists(d) {
		t.Error("the folder is still there")
	}
}
