// SPDX-License-Identifier: MIT

package policy

import (
	"path"
	"regexp"
	"strconv"
	"strings"
)

var (
	pyProject = regexp.MustCompile(`(?m)^\[(project|build-system)\]`)
	pyBuilt   = regexp.MustCompile(`(?i)ext_modules|\bExtension\(|cython|maturin|scikit-build|mesonpy|meson-python|cffi_modules|setuptools-rust`)
	pyList    = regexp.MustCompile(`^\s*["']?(dev|tests?|testing)["']?\s*=\s*\[`)
)

// Python is how to give a checkout the packages its tests need.
type Python struct {
	Args   string // for pip install, or nothing if the project asks for none
	Groups bool   // it lists some of them in dependency groups, which older versions of pip do not know
	Reads  string // the text all this was read from: the same text needs the same packages
	Locked string // for uv sync, if the project keeps a uv.lock
	Built  bool   // part of it is compiled, so what was installed for one checkout does not suit another
}

// InstallPython reads what a Python project needs from the files that say so.
func InstallPython(show func(string) ([]byte, bool)) Python {
	var p Python
	var args []string
	read := func(f string) (string, bool) {
		b, ok := show(f)
		if ok {
			p.Reads += "\x00" + f + "\x00" + string(b)
		}
		return string(b), ok
	}
	toml, _ := read("pyproject.toml")
	setup, hasSetup := read("setup.py")
	cfg, _ := read("setup.cfg")
	files := []string{"requirements.txt"}
	for _, n := range []string{"dev", "test", "tests", "testing"} {
		files = append(files, "requirements-"+n+".txt", n+"-requirements.txt", "requirements/"+n+".txt", "requirements/"+n+".in")
	}
	for _, f := range files {
		if _, ok := read(f); ok && !(strings.HasSuffix(f, ".in") && has(args, "-r "+strings.TrimSuffix(f, ".in")+".txt")) {
			args = append(args, "-r "+f)
		}
	}
	var picked []string
	for _, g := range tests(named(toml, "dependency-groups")) {
		args, p.Groups = append(args, "--group "+g), true
		picked = append(picked, "--group "+g)
	}
	args = append(args, poetryTests(toml)...)
	if pyProject.MatchString(toml) || hasSetup || strings.Contains(cfg, "[metadata]") {
		extras := tests(append(named(toml, "project.optional-dependencies"), named(cfg, "options.extras_require")...))
		for _, x := range extras {
			picked = append(picked, "--extra "+x)
		}
		if _, ok := read("uv.lock"); ok && strings.Contains(toml, "[project]") {
			p.Locked = "sync " + strings.Join(picked, " ")
		}
		if len(extras) > 0 {
			args = append(args, "-e '.["+strings.Join(extras, ",")+"]'")
		} else {
			args = append(args, "-e .")
		}
	}
	p.Built = pyBuilt.MatchString(toml + setup + cfg)
	p.Args = strings.Join(args, " ")
	return p
}

var (
	poetryTable = regexp.MustCompile(`(?ms)^\[tool\.poetry\.(?:group\.(?:dev|tests?)\.dependencies|dev-dependencies)\]\s*\n(.*?)(?:^\[|\z)`)
	poetryLine  = regexp.MustCompile(`(?m)^\s*["']?([\w.-]+)["']?\s*=\s*(?:["']([^"'\n]*)["']|\{([^\n]*)\})`)
	poetryPart  = regexp.MustCompile(`version\s*=\s*["']([^"']*)["']`)
	poetryExtra = regexp.MustCompile(`extras\s*=\s*\[([^\]]*)\]`)
	elsewhere   = regexp.MustCompile(`\b(git|path|url)\s*=`)
	caret       = regexp.MustCompile(`^[\^~](\d+(?:\.\d+)*)$`)
)

// poetryTests reads what Poetry lists for tests, which pip cannot.
func poetryTests(toml string) (out []string) {
	for _, t := range poetryTable.FindAllStringSubmatch(toml, -1) {
		for _, m := range poetryLine.FindAllStringSubmatch(t[1], -1) {
			v, extras := m[2], ""
			if m[3] != "" {
				if elsewhere.MatchString(m[3]) {
					continue
				}
				if x := poetryPart.FindStringSubmatch(m[3]); x != nil {
					v = x[1]
				}
				if x := poetryExtra.FindStringSubmatch(m[3]); x != nil {
					extras = "[" + strings.NewReplacer("\"", "", "'", "", " ", "").Replace(x[1]) + "]"
				}
			}
			var vs []string
			for _, x := range strings.Split(v, ",") {
				if x = poetryVersion(strings.TrimSpace(x)); x != "" {
					vs = append(vs, x)
				}
			}
			out = append(out, "'"+m[1]+extras+strings.Join(vs, ",")+"'")
		}
	}
	return
}

func poetryVersion(v string) string {
	if v == "" || v == "*" {
		return ""
	}
	if v[0] >= '0' && v[0] <= '9' {
		return "==" + v
	}
	m := caret.FindStringSubmatch(v)
	if m == nil {
		return v
	}
	n := strings.Split(m[1], ".")
	k := 0
	if v[0] == '~' {
		k = min(1, len(n)-1)
	} else {
		for k < len(n)-1 && n[k] == "0" {
			k++
		}
	}
	x, _ := strconv.Atoi(n[k])
	return ">=" + m[1] + ",<" + strings.Join(append(append([]string{}, n[:k]...), strconv.Itoa(x+1)), ".")
}

func has(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// named lists the entries of one section that hold what development needs.
func named(text, section string) (out []string) {
	in := false
	// A table can also be written a line at a time, in the one above it: optional-dependencies.tests = [
	if above, last, ok := strings.Cut(section, "."); ok {
		for _, m := range regexp.MustCompile(`(?m)^\s*(?:`+above+`\s*\.\s*)?`+last+`\s*\.\s*(dev|tests?|testing)\s*=\s*\[`).FindAllStringSubmatch(text, -1) {
			out = append(out, m[1])
		}
	}
	for _, l := range strings.Split(text, "\n") {
		if t := strings.TrimSpace(l); strings.HasPrefix(t, "[") && strings.HasSuffix(strings.TrimSpace(strings.Split(t, "#")[0]), "]") && !strings.Contains(t, "=") {
			in = strings.ReplaceAll(strings.TrimSpace(strings.Split(t, "#")[0]), " ", "") == "["+section+"]"
			continue
		}
		if in {
			if m := pyList.FindStringSubmatch(l); m != nil {
				out = append(out, m[1])
			} else if m := regexp.MustCompile(`^(dev|tests?|testing)\s*=`).FindStringSubmatch(l); m != nil {
				out = append(out, m[1])
			}
		}
	}
	return
}

// tests leaves out dev, which tends to hold linters and release tools as well,
// if there is a list for tests alone.
func tests(names []string) (out []string) {
	for _, n := range names {
		if n != "dev" {
			out = append(out, n)
		}
	}
	if len(out) == 0 {
		return names
	}
	return
}

// pytest says whether a Python project's tests can be run with pytest. It also
// runs the ones written for unittest.
func pytest(show func(string) ([]byte, bool)) bool {
	has := func(f string) bool { _, ok := show(f); return ok }
	if has("pytest.ini") || has("conftest.py") || has("tests/conftest.py") || has("test/conftest.py") {
		return true
	}
	for _, f := range []string{"pyproject.toml", "setup.cfg", "tox.ini", "noxfile.py", "requirements.txt", "requirements-dev.txt", "requirements-test.txt", "requirements/tests.txt", "requirements/test.txt", "requirements/testing.txt", "requirements/dev.txt"} {
		if mentions(show, f, "pytest") {
			return true
		}
	}
	if InstallPython(show).Args == "" {
		return false
	}
	for _, d := range []string{"tests", "test", "testing"} {
		if has(path.Join(d, "__init__.py")) {
			return true
		}
	}
	return mentions(show, "tox.ini", "unittest") || mentions(show, "Makefile", "unittest")
}
