// SPDX-License-Identifier: MIT

package effects

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// ---- Python ----

//go:embed recorder_py.txt
var recorderPy []byte

var (
	pySkipped = regexp.MustCompile(`(^|/)(site-packages|node_modules|build|dist|\.[^/]+|venv|env|__pycache__)/`)
	pyTest    = regexp.MustCompile(`(^|/)(test_[^/]*|[^/]*_test|tests)\.py$`)
	pyAside   = regexp.MustCompile(`(^|/)(conftest|setup|noxfile|tasks|fabfile)\.py$|(^|/)(tests?|testing|docs?|examples?|scripts?|bench(marks?)?|performance)/|(^|/)[^/]+[_-]tests?/`)
)

func isPy(p string) bool { return strings.HasSuffix(p, ".py") }

func codePy(p string) bool { return isPy(p) && !pySkipped.MatchString(p) }

func watchedPy(p string) bool {
	return codePy(p) && !pyTest.MatchString(p) && !pyAside.MatchString(p)
}

// WatchPython tells the recorder in dir which of a checkout's files to watch.
// It returns the folder that has to be on Python's path.
func WatchPython(dir, root string, files []string, touched [][2]string) (string, error) {
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	var list []string
	for _, f := range files {
		if isPy(f) {
			list = append(list, f)
		}
	}
	if len(list) == 0 {
		return "", nil
	}
	b, _ := json.Marshal(map[string]any{"root": root, "files": list, "touched": touched})
	if err := os.WriteFile(filepath.Join(dir, "python.json"), b, 0o644); err != nil {
		return "", err
	}
	on := filepath.Join(dir, "python")
	if err := os.MkdirAll(on, 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(on, "seaworthy_limit.py"), []byte(limitPy), 0o644); err != nil {
		return "", err
	}
	return on, os.WriteFile(filepath.Join(on, "sitecustomize.py"), recorderPy, 0o644)
}

// limitPy stops a test that never ends, so that the ones after it still run. A
// new test can do that on the old code, if the endless loop is what was mended.
const limitPy = `import os
import signal

import pytest


class TooLong(BaseException):
    pass


def stop(*_):
    raise TooLong("seaworthy stopped this test after 20 seconds")


def pytest_collection_modifyitems(config, items):
    """The second and third time, only the tests that reach the change."""
    only = os.environ.get("SEAWORTHY_ONLY")
    if only and os.path.exists(only):
        with open(only, encoding="utf-8") as f:
            keep = set(f.read().split("\n"))
        items[:] = [i for i in items if i.nodeid in keep or "seaworthy_asks_again" in i.nodeid]


@pytest.hookimpl(hookwrapper=True)
def pytest_runtest_call(item):
    try:
        was = signal.signal(signal.SIGALRM, stop)
        signal.setitimer(signal.ITIMER_REAL, 20)
    except (ValueError, AttributeError):  # not in the main thread, or not on Unix
        yield
        return
    try:
        yield
    finally:
        signal.setitimer(signal.ITIMER_REAL, 0)
        signal.signal(signal.SIGALRM, was)
`

// line is one logical line of Python: what brackets or a backslash carry over
// several is joined, and comments are gone.
type line struct {
	indent int
	text   string
}

// linesPy reads Python far enough to know where statements, strings and
// comments begin and end. It gives nothing if the text does not add up.
func linesPy(text string) []line {
	var out []line
	var cur strings.Builder
	depth, indent, begun := 0, 0, false
	put := func(s string) {
		if !begun && strings.TrimSpace(s) == "" {
			return
		}
		begun = true
		cur.WriteString(s)
	}
	flush := func() {
		if s := strings.TrimRight(cur.String(), " \t"); s != "" {
			out = append(out, line{indent, s})
		}
		cur.Reset()
		indent, begun = 0, false
	}
	for i := 0; i < len(text); {
		c := text[i]
		switch {
		case c == '#':
			for i < len(text) && text[i] != '\n' {
				i++
			}
		case c == '"' || c == '\'':
			j := stringPy(text, i)
			if j < 0 {
				return nil
			}
			put(text[i:j])
			i = j
		case c == '\\' && i+1 < len(text) && (text[i+1] == '\n' || text[i+1] == '\r'):
			put(" ")
			for i++; i < len(text) && text[i] != '\n'; i++ {
			}
			i++
		case c == '\n':
			if depth > 0 {
				put(" ")
			} else {
				flush()
			}
			i++
		case (c == ' ' || c == '\t' || c == '\r' || c == '\f') && !begun:
			switch c {
			case ' ':
				indent++
			case '\t':
				indent += 8 - indent%8
			}
			i++
		case c == ' ' || c == '\t' || c == '\r':
			if s := cur.String(); !strings.HasSuffix(s, " ") {
				put(" ")
			}
			i++
		default:
			if strings.IndexByte("([{", c) >= 0 {
				depth++
			} else if strings.IndexByte(")]}", c) >= 0 {
				if depth--; depth < 0 {
					return nil
				}
			}
			put(text[i : i+1])
			i++
		}
	}
	if depth != 0 {
		return nil
	}
	flush()
	return out
}

// stringPy finds the end of the string that starts at i, or -1.
func stringPy(text string, i int) int {
	form := false // an f-string, whose braces hold code, which may hold strings
	for k := i - 1; k >= 0 && k >= i-2 && strings.IndexByte("fFrRbBuUtT", text[k]) >= 0; k-- {
		if text[k] == 'f' || text[k] == 'F' || text[k] == 't' || text[k] == 'T' {
			form = k == 0 || !letter(text[k-1]) || strings.IndexByte("rR", text[k-1]) >= 0 && (k == 1 || !letter(text[k-2]))
		}
	}
	q := text[i : i+1]
	if strings.HasPrefix(text[i:], q+q+q) {
		q = q + q + q
	}
	braces := 0
	for j := i + len(q); j < len(text); {
		switch {
		case text[j] == '\\' && braces == 0:
			j += 2
		case braces == 0 && strings.HasPrefix(text[j:], q):
			return j + len(q)
		case text[j] == '\n' && len(q) == 1 && braces == 0:
			return -1
		case form && text[j] == '{' && braces == 0 && strings.HasPrefix(text[j:], "{{"):
			j += 2
		case form && text[j] == '{':
			braces++
			j++
		case form && text[j] == '}' && braces > 0:
			braces--
			j++
		case form && braces > 0 && (text[j] == '"' || text[j] == '\''):
			if j = stringPy(text, j); j < 0 {
				return -1
			}
		default:
			j++
		}
	}
	return -1
}

func barePy(text string) string {
	ls := linesPy(text)
	if ls == nil && strings.TrimSpace(text) != "" {
		return ""
	}
	var o strings.Builder
	for _, l := range ls {
		fmt.Fprintf(&o, "%d %s\n", l.indent, l.text)
	}
	return o.String()
}

var (
	defLine    = regexp.MustCompile(`^(?:async\s+)?def\s+([A-Za-z_]\w*)`)
	classLine  = regexp.MustCompile(`^class\s+([A-Za-z_]\w*)`)
	assignLine = regexp.MustCompile(`^([A-Za-z_]\w*)\s*(?::[^=]*)?(?:=[^=]|[-+*/|&]=)`)
	typeLine   = regexp.MustCompile(`^type\s+([A-Za-z_]\w*)\s*[=\[]`)
)

// splitPy lists a file's functions, methods, classes and module-level names.
// A class stands for its own body, less its methods, which are listed by
// themselves as Class.method.
func splitPy(text string) map[string]decl {
	out := map[string]decl{}
	type scope struct {
		indent int
		name   string
		fn     bool
	}
	var in []scope
	add := func(name string, indent int, s string, fn bool) {
		d := out[name]
		out[name] = decl{name, d.body + fmt.Sprintf("%d %s\n", indent, s), d.fn || fn}
	}
	var before []line // decorators, which belong to what follows them
	for _, l := range linesPy(text) {
		for len(in) > 0 && in[len(in)-1].indent >= l.indent {
			in = in[:len(in)-1]
		}
		var cur *scope
		if len(in) > 0 {
			cur = &in[len(in)-1]
		}
		if cur != nil && cur.fn {
			add(cur.name, l.indent, l.text, true)
			continue
		}
		if strings.HasPrefix(l.text, "@") {
			before = append(before, l)
			continue
		}
		fn := defLine.FindStringSubmatch(l.text)
		m := fn
		if m == nil {
			m = classLine.FindStringSubmatch(l.text)
		}
		if m != nil {
			name := m[1]
			if cur != nil {
				name = cur.name + "." + name
			}
			for _, b := range before {
				add(name, b.indent, b.text, fn != nil)
			}
			before = nil
			add(name, l.indent, l.text, fn != nil)
			in = append(in, scope{l.indent, name, fn != nil})
			continue
		}
		before = nil
		if cur != nil {
			add(cur.name, l.indent, l.text, false)
			continue
		}
		m = assignLine.FindStringSubmatch(l.text)
		if m == nil {
			m = typeLine.FindStringSubmatch(l.text)
		}
		if m != nil {
			add(m[1], l.indent, l.text, false)
		}
	}
	return out
}

// everyday are methods that built-in types have too, so that seeing one called
// says nothing about whose it is.
var everyday = regexp.MustCompile(`^(get|items|keys|values|append|pop|update|copy|read|write|close|open|add|remove|join|split|format|strip|index|count|sort|clear|extend|insert|encode|decode|replace|find|lower|upper|startswith|endswith|setdefault|flush|seek|next|send|run|name)$`)

// usesPy matches a name where Python code would use it. A method that Python
// itself calls, such as __init__, is used by whatever uses its class.
func usesPy(name string) *regexp.Regexp {
	i := strings.LastIndex(name, ".")
	if i < 0 {
		return regexp.MustCompile(`(^|[^\w])` + regexp.QuoteMeta(name) + `\b`)
	}
	class, method := name[:i], name[i+1:]
	if strings.HasPrefix(method, "__") {
		return regexp.MustCompile(`(^|[^\w])` + regexp.QuoteMeta(class[strings.LastIndex(class, ".")+1:]) + `\b`)
	}
	if everyday.MatchString(method) {
		return regexp.MustCompile(`\b(self|cls|super\(\))\.` + method + `\b`)
	}
	return regexp.MustCompile(`\.` + regexp.QuoteMeta(method) + `\b`)
}

var (
	pyImport = regexp.MustCompile(`^(?:lazy\s+)?import\s+(.+)$`)
	pyFrom   = regexp.MustCompile(`^(?:lazy\s+)?from\s+(\.*)\s*([\w.]*)\s+import\s+(.+)$`)
)

// pyEdges links each Python file to the ones it imports, and a test to the
// conftest files that pytest loads for it.
func (t *Tree) pyEdges() {
	files := map[string][]string{} // by dotted name
	t.dotted = map[string]string{}
	for _, f := range t.Files {
		if !codePy(f) {
			continue
		}
		dir := path.Dir(f)
		for dir != "." && t.set[path.Join(dir, "__init__.py")] {
			dir = path.Dir(dir)
		}
		for i, from := range []string{dir, ".", "src"} {
			rel := strings.TrimPrefix(f, from+"/")
			if from != "." && rel == f || i > 0 && from == dir {
				continue
			}
			name := strings.TrimSuffix(strings.TrimSuffix(rel, ".py"), "/__init__")
			name = strings.ReplaceAll(name, "/", ".")
			files[name] = append(files[name], f)
			if i == 0 {
				t.dotted[f] = name
			}
		}
	}
	for _, f := range t.Files {
		if !codePy(f) {
			continue
		}
		link := func(name string) bool {
			for _, o := range files[name] {
				if o != f {
					t.edges[f] = append(t.edges[f], o)
				}
			}
			return files[name] != nil
		}
		for _, l := range linesPy(t.get(f)) {
			for _, s := range strings.Split(l.text, ";") {
				s = strings.TrimSpace(s)
				if m := pyImport.FindStringSubmatch(s); m != nil {
					for _, n := range strings.Split(m[1], ",") {
						if w := strings.Fields(n); len(w) > 0 {
							for n := w[0]; n != "" && !link(n); { // import a.b.c may be of something a.b holds
								i := strings.LastIndex(n, ".")
								if i < 0 {
									break
								}
								n = n[:i]
							}
						}
					}
				} else if m := pyFrom.FindStringSubmatch(s); m != nil {
					at := m[2]
					if n := len(m[1]); n > 0 {
						parts := strings.Split(t.dotted[f], ".")
						if path.Base(f) != "__init__.py" {
							parts = parts[:len(parts)-1]
						}
						if n-1 > len(parts) {
							continue
						}
						parts = parts[:len(parts)-n+1]
						if at != "" {
							parts = append(parts, at)
						}
						at = strings.Join(parts, ".")
					}
					whole := false
					for _, n := range strings.Split(strings.Trim(m[3], "() "), ",") {
						if w := strings.Fields(n); len(w) > 0 && !link(at+"."+w[0]) {
							whole = true
						}
					}
					if whole || at == "" {
						link(at)
					}
				}
			}
		}
		if pyTest.MatchString(f) {
			for d := path.Dir(f); ; d = path.Dir(d) {
				if c := path.Join(d, "conftest.py"); t.set[c] {
					t.edges[f] = append(t.edges[f], c)
				}
				if d == "." || d == "/" {
					break
				}
			}
		}
	}
}

// purePy are modules that only work things out.
var purePy = regexp.MustCompile(`^(__future__|abc|base64|binascii|bisect|cmath|collections(\.abc)?|copy|dataclasses|decimal|difflib|enum|fractions|functools|hashlib|heapq|html|itertools|json|keyword|math|numbers|operator|re|statistics|string|struct|textwrap|types|typing|typing_extensions|unicodedata|urllib\.parse|warnings)$`)

var impurePy = regexp.MustCompile(`\b(open|input|exec|eval|print|breakpoint|__import__|setattr|globals)\s*\(|^global\s|^nonlocal\s`)

func (t *Tree) calculatesPy(f string, seen map[string]bool) bool {
	if seen[f] {
		return true
	}
	seen[f] = true
	for _, l := range linesPy(t.get(f)) {
		if impurePy.MatchString(l.text) {
			return false
		}
		var names []string
		if m := pyImport.FindStringSubmatch(l.text); m != nil {
			for _, n := range strings.Split(m[1], ",") {
				if w := strings.Fields(n); len(w) > 0 {
					names = append(names, w[0])
				}
			}
		} else if m := pyFrom.FindStringSubmatch(l.text); m != nil && m[1] == "" {
			names = append(names, m[2])
		}
		for _, n := range names {
			ours := false
			for _, d := range t.dotted {
				ours = ours || d == n || strings.HasPrefix(d, n+".")
			}
			if !ours && !purePy.MatchString(n) {
				return false
			}
		}
	}
	for _, o := range t.edges[f] {
		if !t.calculatesPy(o, seen) {
			return false
		}
	}
	return true
}

// ReplayPython is Replay for Python: the text of a test for each side.
func (c *Change) ReplayPython(r *Record) (old, now string) {
	pool := map[string][]string{}
	for _, k := range sorted(r.Calls) {
		f := r.Funcs[k]
		if !isPy(f.File) {
			continue
		}
		for _, g := range sorted(r.Calls[k]) {
			var vs []string
			if s := r.Calls[k][g]; s.JSON == "" || json.Unmarshal([]byte(s.JSON), &vs) != nil {
				continue
			}
			for i, v := range vs {
				if i < len(f.Params) && len(pool[f.Params[i]]) < 40 && !has(pool[f.Params[i]], v) {
					pool[f.Params[i]] = append(pool[f.Params[i]], v)
				}
			}
		}
	}
	var texts [2]strings.Builder
	spots := c.touched()
	n := 0
	for _, k := range sorted(r.Funcs) {
		f := r.Funcs[k]
		nf, nn := c.now(f.File), c.name(f.Name)
		if _, in := spots[nf][nn]; !in || !isPy(f.File) || f.Waits || len(f.Params) == 0 || strings.Contains(f.Name, ".") ||
			!c.Old.Calculates(f.File) || !c.New.Calculates(nf) {
			continue
		}
		sets := []string{""}
		for i, p := range f.Params {
			var next []string
			for _, s := range sets {
				for _, v := range spreadOut(pool[p]) {
					if i > 0 {
						v = s + ", " + v
					}
					next = append(next, v)
				}
			}
			sets = next[:min(len(next), combos)]
		}
		for _, s := range sets {
			fmt.Fprintf(&texts[0], "    ask(%q, %q, lambda: (%s,))\n", c.Old.dotted[f.File], f.Name, s)
			fmt.Fprintf(&texts[1], "    ask(%q, %q, lambda: (%s,))\n", c.New.dotted[nf], nn, s)
			n++
		}
	}
	if n == 0 {
		return "", ""
	}
	const head = `import importlib
import itertools
import signal
import types


class Slow(Exception):
    pass


def ask(module, name, args):
    def stop(*_):
        raise Slow

    try:
        f = getattr(importlib.import_module(module), name)
        was = signal.signal(signal.SIGALRM, stop)
        signal.setitimer(signal.ITIMER_REAL, 0.5)
        try:
            got = f(*args())
            if isinstance(got, types.GeneratorType):
                for _ in itertools.islice(got, 150):
                    pass
        finally:
            signal.setitimer(signal.ITIMER_REAL, 0)
            signal.signal(signal.SIGALRM, was)
    except Exception:
        pass


def test_seaworthy_asks_again():
`
	return head + texts[0].String(), head + texts[1].String()
}
