// SPDX-License-Identifier: MIT

package effects

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const oddPy = `"""Odd."""
import dataclasses
import enum
from typing import overload


class Colour(enum.Enum):
    RED = 1


@dataclasses.dataclass
class Line:
    name: str
    cents: int = 0

    def total(self, n, *, tax=0):
        return self.cents * n + tax

    @property
    def big(self): return self.cents > 100

    @staticmethod
    def of(text):
        return Line(text, len(text))

    @classmethod
    def none(cls): return cls("")


class Box:
    __slots__ = ("v",)

    def __init__(self, v):
        self.v = v

    def put(self, v):
        self.v = v

    def __repr__(self):
        raise RuntimeError("nobody may call this")


def plain(a, b=2, *rest, **more):
    return [a, b, rest, more]


def three(n):
    for i in range(3):
        yield n + i
    return "end"


def many():
    for i in range(30000):
        yield i


def boom(s):
    raise ValueError("bad " + s)


async def later(n):
    return n + 1


try:
    import nothing_like_it
except ImportError:
    def fallback(x):
        def inner(y):
            return y
        return inner(x) or (lambda: Colour.RED)()


def silent():
    pass
`

const runOddPy = `
import asyncio, itertools, sys
import odd
odd.Line("a", 5).total(2, tax=1)
odd.Line("a", 500).big
odd.Line.of("abc")
b = odd.Box(1)
b.put({"k": (1,), 2: None})
odd.plain(1, 2, 3, z=4)
list(odd.three(5))
next(odd.three(9))
try: odd.boom("x")
except ValueError as e: assert e.__traceback__.tb_next.tb_lineno == 59, e.__traceback__.tb_next.tb_lineno
asyncio.run(odd.later(1))
odd.fallback(0)
odd.silent()
assert sum(odd.many()) == 449985000 and sum(1 for _ in odd.many()) == 30000
odd.plain(b)
odd.plain({"__firstlineno__": 7, "a": 1})
`

func TestWatchingPython(t *testing.T) { watchOdd(t, "python3", false) }

// Before 3.12 there is only an older way in.
func TestWatchingOlderPython(t *testing.T) {
	for _, v := range []string{"python3.8", "python3.9", "python3.10", "python3.11", "python3.12"} {
		if _, err := exec.LookPath(v); err == nil {
			t.Run(v, func(t *testing.T) { watchOdd(t, v, v != "python3.12") })
		}
	}
}

func watchOdd(t *testing.T, python string, older bool) {
	dir, rec := t.TempDir(), t.TempDir()
	for p, s := range map[string]string{"odd.py": oddPy, "run.py": runOddPy} {
		if err := os.WriteFile(filepath.Join(dir, p), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	on, err := WatchPython(rec, dir, []string{"odd.py", "a.js"}, [][2]string{{"odd.py", "boom"}})
	if err != nil {
		t.Fatal(err)
	}
	c := exec.Command(python, "run.py")
	c.Dir, c.Env = dir, append(os.Environ(), "PYTHONPATH="+on, "PYTEST_CURRENT_TEST=tests/test_odd.py::test_boom[a b] (call)")
	if out, err := c.CombinedOutput(); err != nil || len(out) > 0 {
		t.Fatalf("%v\n%s", err, out)
	}
	r, err := Read(rec)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]bool{"tests/test_odd.py::test_boom[a b]": true}; !reflect.DeepEqual(r.Tests, want) {
		t.Errorf("tests that reach the change: %v", r.Tests)
	}
	for name, want := range map[string][]string{
		"Line.total":   {`(Line{name: 'a', cents: 5}, 2, 1) 11`},
		"Line.big":     {`(Line{name: 'a', cents: 500}) True`},
		"Line.of":      {`('abc') Line{name: 'abc', cents: 3}`},
		"Box.__init__": {`(1) Box{v: 1}`},
		"Box.put":      {`(Box{v: 1}, {'k': (1,), 2: None}) changes its input to Box{v: {'k': (1,), 2: None}}, {'k': (1,), 2: None}`},
		"plain":        {`(1, 2, (3,), {'z': 4}) [1, 2, (3,), {'z': 4}]`, `(Box{v: {'k': (1,), 2: None}}, 2, (), {}) [Box{v: {'k': (1,), 2: None}}, 2, (), {}]`, `({'a': 1}, 2, (), {}) [{'a': 1}, 2, (), {}]`},
		"three":        {`(5) yields [5, 6, 7] and returns 'end'`},
		"boom":         {`('x') raises ValueError('bad x')`},
		"later":        {`(1) 2`},
		"fallback":     {`(0) Colour.RED`},
		"silent":       {`() None`},
	} {
		if older && name == "boom" {
			want = nil // it does not say what was raised
		}
		var got []string
		for _, k := range sorted(r.Calls[key("odd.py", name)]) {
			s := r.Calls[key("odd.py", name)][k]
			for _, o := range s.Got {
				got = append(got, "("+s.Given+") "+o)
			}
		}
		if len(got) == 0 && len(want) == 0 {
			continue
		}
		if len(got) != len(want) || !strings.Contains(strings.Join(want, "\n"), got[0]) || !strings.Contains(strings.Join(got, "\n"), want[0]) {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	if n := len(r.Calls); n != 11 && !(older && n == 10) || !r.Loaded["odd.py"] {
		t.Errorf("%d functions: %v", len(r.Calls), sorted(r.Calls))
	}
	if f := r.Funcs[key("odd.py", "Line.of")]; !reflect.DeepEqual(f.Params, []string{"text"}) || r.Funcs[key("odd.py", "later")].Waits != true || r.Funcs[key("odd.py", "plain")].Params != nil {
		t.Errorf("%+v", r.Funcs)
	}
}

func TestReadingPython(t *testing.T) {
	d := splitPy(oddPy)
	var names []string
	for _, n := range sorted(d) {
		if d[n].fn {
			n += "()"
		}
		names = append(names, n)
	}
	want := "Box Box.__init__() Box.__repr__() Box.put() Colour Line Line.big() Line.none() Line.of() Line.total() boom() fallback() later() many() plain() silent() three()"
	if got := strings.Join(names, " "); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if s := d["Line"].body; strings.Contains(s, "total") || !strings.Contains(s, "dataclass") || !strings.Contains(s, "cents: int = 0") {
		t.Errorf("a class is its own body: %q", s)
	}
	for _, c := range []struct {
		a, b string
		same bool
	}{
		{"x = 1  # one\n", "x = 1\n", true},
		{"x = f(1,\n  2)\n", "x = f(1,\n      2)  # two\n", true},
		{"x = '# one'\n", "x = '# two'\n", false},
		{"def f():\n  a\n  b\n", "def f():\n  a\nb\n", false},
		{"x = f'{a[\"#\"]}' # y\n", "x = f'{a[\"#\"]}'\n", true},
		{"x = f\"{a[\"b\"]} # c\"\n", "x = f\"{a[\"b\"]} # d\"\n", false},
		{"x = r'\\'' # a\n", "x = r'\\''\n", true},
		{"x = '''a\n# b\n'''\n", "x = '''a\n# c\n'''\n", false},
		{"x = (\n", "x = (\n", false},
	} {
		a, b := Bare("a.py", c.a), Bare("a.py", c.b)
		if got := a != "" && a == b; got != c.same {
			t.Errorf("%q and %q: %v\n%q\n%q", c.a, c.b, got, a, b)
		}
	}
}

func TestWhatPythonImports(t *testing.T) {
	files := map[string]string{
		"src/shop/__init__.py":      "from .price import total\n",
		"src/shop/price.py":         "from . import tax\nfrom .deep.rate import (\n    RATE,  # one\n    other as o,\n)\n",
		"src/shop/tax.py":           "import os, shop.deep.rate as r\n",
		"src/shop/deep/__init__.py": "",
		"src/shop/deep/rate.py":     "RATE = 1\n",
		"src/shop/alone.py":         "\"\"\"\nfrom .price import x\n\"\"\"\n",
		"tests/conftest.py":         "from shop import alone\n",
		"tests/unit/test_a.py":      "import shop\n",
		"tests/unit/helper.py":      "from shop.price import total\n",
	}
	tree := &Tree{Read: func(p string) string { return files[p] }}
	for _, f := range sorted(files) {
		tree.Files = append(tree.Files, f)
	}
	tree.load()
	for f, want := range map[string]string{
		"src/shop/__init__.py": "src/shop/price.py", "src/shop/price.py": "src/shop/deep/rate.py src/shop/tax.py", "src/shop/tax.py": "src/shop/deep/rate.py",
		"src/shop/alone.py": "", "tests/conftest.py": "src/shop/alone.py", "tests/unit/test_a.py": "src/shop/__init__.py tests/conftest.py", "tests/unit/helper.py": "src/shop/price.py",
	} {
		set := map[string]bool{}
		for _, e := range tree.edges[f] {
			set[e] = true
		}
		if got := strings.Join(sorted(set), " "); got != want {
			t.Errorf("%s uses %q, want %q", f, got, want)
		}
	}
	near, far := tree.Tests([]string{"src/shop/deep/rate.py"})
	if len(near) != 1 || len(far) != 0 {
		t.Errorf("near %v, far %v", near, far)
	}
}

// A long answer is cut short. An example that shows the difference is worth
// more than a simpler one that does not.
func TestCompareShowsTheDifference(t *testing.T) {
	seen := func(given, hash, text string) *Seen { return &Seen{Given: given, Got: map[string]string{hash: text}} }
	rec := func(a, b *Seen) *Record {
		return &Record{Calls: map[string]map[string]*Seen{key("a.py", "f"): {"1": a, "2": b}}}
	}
	side := func() *Tree {
		return &Tree{Files: []string{"a.py"}, Read: func(string) string { return "def f(x):\n    return [x]\n" }}
	}
	c := &Change{Old: side(), New: side()}
	c.Old.load()
	c.New.load()
	old := rec(seen("1", "x", "long…"), seen("something longer", "y", "[1]"))
	m := c.Compare(old, old, rec(seen("1", "p", "long…"), seen("something longer", "q", "[2]")))
	if len(m) != 1 || m[0].Before != "[1]" || m[0].After != "[2]" || m[0].Count != 2 {
		t.Errorf("%+v", m)
	}
	// What a test throws through the code is not the code's answer.
	old = rec(seen("1", "x", `throws AssertionError("expected 1 to equal 2")`), seen("2", "y", `throws RangeError("too big")`))
	m = c.Compare(old, old, rec(seen("1", "p", "3"), seen("2", "q", "4")))
	if len(m) != 1 || m[0].Given != "2" || m[0].Count != 1 {
		t.Errorf("%+v", m)
	}
}
