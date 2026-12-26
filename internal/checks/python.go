// SPDX-License-Identifier: MIT

package checks

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/20041540MichaelKelly/seaworthy/internal/gitx"
	"github.com/20041540MichaelKelly/seaworthy/internal/policy"
)

// home is a folder of installed Python packages, for every checkout that asks
// for the same ones.
type home struct {
	once sync.Once
	dir  string            // empty if they could not be installed
	made map[string][]byte // source files that installing wrote, such as _version.py
}

var homes sync.Map

// PreparePython gives a checkout the Python packages its tests need. If they
// cannot be installed, whatever the machine has is used, as it was before
// anything was installed at all.
func PreparePython(dir string, p *policy.Policy) error {
	if !p.Auto {
		return nil
	}
	need := policy.InstallPython(func(f string) ([]byte, bool) { b, err := os.ReadFile(filepath.Join(dir, f)); return b, err == nil })
	at := filepath.Join(dir, gitx.PythonHome)
	st, err := os.Lstat(at)
	if err == nil && st.Mode()&os.ModeSymlink == 0 {
		return nil // the repository keeps one
	}
	os.Remove(at)
	if need.Args == "" {
		return nil
	}
	key := filepath.Dir(dir) + "\x00" + need.Reads
	if need.Built {
		key += "\x00" + dir
	}
	x, _ := homes.LoadOrStore(key, &home{})
	h := x.(*home)
	h.once.Do(func() { h.install(dir, need, p) })
	if h.dir == "" {
		return nil
	}
	for f, b := range h.made {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			if err := write(dir, map[string][]byte{f: b}); err != nil {
				return err
			}
		}
	}
	return os.Symlink(h.dir, at)
}

func (h *home) install(dir string, need policy.Python, p *policy.Policy) {
	to, err := os.MkdirTemp(filepath.Dir(dir), "python-")
	if err != nil {
		return
	}
	pip := to + "/bin/python -m pip install -q --disable-pip-version-check "
	cmd := "python3 -m venv " + to
	if need.Groups {
		cmd += " && " + pip + "'pip>=25.1'"
	}
	cmd += " && " + pip + need.Args + " pytest"
	if uv, err := exec.LookPath("uv"); err == nil && need.Locked != "" { // the versions the project itself is tested with
		cmd = uv + " " + need.Locked + " -q --frozen --python python3 && (" + to + "/bin/python -c 'import pytest' 2>/dev/null || " + uv + " pip install -q --python " + to + "/bin/python pytest) || (" + strings.Replace(cmd, "-m venv ", "-m venv --clear ", 1) + ")"
	}
	res, err := gitx.Run(dir, minutes(p), []string{"CI=true", "UV_PROJECT_ENVIRONMENT=" + to, "UV_PYTHON_DOWNLOADS=never"}, "sh", "-c", cmd)
	if err != nil || res.Code != 0 || res.TimedOut {
		return
	}
	h.made = map[string][]byte{}
	list, _ := gitx.Repo{Dir: dir}.Git("ls-files", "-o", "-z", "--", "*.py")
	for _, f := range strings.Split(list, "\x00") {
		if f == "" || strings.Contains("/"+f, "/node_modules/") || strings.HasPrefix(f, "build/") {
			continue
		}
		if b, err := os.ReadFile(filepath.Join(dir, f)); err == nil {
			h.made[f] = b
		}
	}
	on := []string{}
	for _, d := range []string{"src", "lib", "python"} {
		if m, _ := filepath.Glob(filepath.Join(dir, d, "*", "*.py")); len(m) > 0 {
			on = append(on, d)
		} else if m, _ := filepath.Glob(filepath.Join(dir, d, "*.py")); len(m) > 0 && d == "src" {
			on = append(on, d)
		}
	}
	if os.WriteFile(filepath.Join(to, gitx.PythonPaths), []byte(strings.Join(append(on, "."), "\n")), 0o644) == nil {
		h.dir = to
	}
}
