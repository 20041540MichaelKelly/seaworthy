// SPDX-License-Identifier: MIT

package effects

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const odd = `package odd // trailing

import (
	"errors"
	"net/http"
	"sync"
)

type T struct{ n int }

func (T) Zero() int { return 0 }
func (t *T) Add(n int, _ string) (total int) { // says why
	t.n += n
	return t.n
}
func (t *T) set(n int) { t.n = n }

type Box[V any] struct{ v V }

func (b Box[V]) Get() V { return b.v }
func Map[A, B any](in []A, f func(A) B) (out []B) {
	for _, a := range in {
		out = append(out, f(a))
	}
	return
}
func bare(int, ...string) error { return errors.New("no") }
func two() (int, error)         { return 2, nil }
func boom(s string) int         { panic("boom " + s) }
func Hello(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(201)
	w.Write([]byte("hi " + r.URL.Path))
}

type safe struct {
	mu sync.Mutex
	m  map[string]int
}

func (s *safe) put(k string) int { s.mu.Lock(); defer s.mu.Unlock(); s.m[k]++; return s.m[k] }

//go:noinline
func left(n int) int { return n }
func empty() {}
func init()  {}
`

const oddTest = `package odd

import (
	"net/http/httptest"
	"testing"
)

func TestOdd(t *testing.T) {
	x := &T{}
	x.Zero()
	x.Add(2, "a")
	x.set(9)
	Box[string]{"v"}.Get()
	Map([]int{1, 2}, func(n int) int { return n * 2 })
	bare(1, "a", "b")
	two()
	func() { defer func() { recover() }(); boom("x") }()
	Hello(httptest.NewRecorder(), httptest.NewRequest("GET", "/ann", nil))
	s := &safe{m: map[string]int{}}
	go s.put("a")
	s.put("a")
	left(1)
	empty()
}
`

func TestWatchingGoChangesNothingButTheRecord(t *testing.T) {
	dir, rec := t.TempDir(), t.TempDir()
	files := map[string]string{"go.mod": "module example.com/odd\n\ngo 1.21\n", "odd.go": odd, "odd_test.go": oddTest}
	tree := &Tree{Files: []string{"go.mod", "odd.go", "odd_test.go"}, Read: func(p string) string { return files[p] }}
	files["odd.go"] = tree.WatchGo(odd, "odd.go")
	for p, b := range tree.Lay([]string{"odd.go"}, rec, dir) {
		files[p] = string(b)
	}
	if a, b := strings.Count(odd, "\n"), strings.Count(files["odd.go"], "\n"); b != a+2 || strings.Index(files["odd.go"], "// says why") < 0 {
		t.Errorf("lines moved: %d and %d", a, b)
	}
	for p, s := range files {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o755)
		if err := os.WriteFile(filepath.Join(dir, p), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c := exec.Command("go", "test", "./...")
	c.Dir = dir
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s\n%s", err, out, files["odd.go"])
	}
	r, err := Read(rec)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"T.Zero":  `(T{}) 0`,
		"T.Add":   `(&T{}, 2, "a") 2`,
		"T.set":   `(&T{n: 2}, 9) changes its input to &T{n: 9}, 9`,
		"Box.Get": `(Box[string]{v: "v"}) "v"`,
		"Map":     `([int, int], [1, 2], func) [2, 4]`,
		"bare":    `(1, ["a", "b"]) error "no"`,
		"two":     `() (2, nil)`,
		"boom":    `("x") panics with "boom x"`,
		"empty":   `() nothing`,
		"left":    ``,
	} {
		got := ""
		for _, s := range r.Calls[key("odd.go", name)] {
			for _, o := range s.Got {
				got = "(" + s.Given + ") " + o
			}
		}
		if got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
	hello := ""
	for _, s := range r.Calls[key("odd.go", "Hello")] {
		if !strings.Contains(s.Given, `&Request{Method: "GET", URL: &url "/ann"`) {
			t.Errorf("a request is not described: %s", s.Given)
		}
		for _, o := range s.Got {
			hello = o
		}
	}
	if !strings.Contains(hello, "Code: 201") || !strings.Contains(hello, `"hi /ann"`) {
		t.Errorf("a handler's answer is not in the record: %s", hello)
	}
	if !r.Loaded["odd.go"] {
		t.Error("the file was not seen to load")
	}
}

func TestAnOldTestStepsAside(t *testing.T) {
	in := `package a

import "testing"

type row struct{ row int }

func help(t *testing.T, row int) int { return row }

func TestMain(m *testing.M) {}

func TestX(t *testing.T) {
	x := row{row: 1}
	help := help(t, x.row)
	_ = help
}
func (r row) TestX() {}
`
	want := `package a

import "testing"

type rowSeaworthyOld struct{ row int }

func helpSeaworthyOld(t *testing.T, row int) int { return row }

func seaworthyOldMain(m *testing.M) {}

func TestXSeaworthyOld(t *testing.T) {
	x := rowSeaworthyOld{row: 1}
	help := helpSeaworthyOld(t, x.row)
	_ = help
}
func (r rowSeaworthyOld) TestX() {}
`
	if got := Apart(in); got != want {
		t.Errorf("got\n%s", got)
	}
}

func TestOnlyComments(t *testing.T) {
	for _, c := range []struct {
		file, a, b string
		same       bool
	}{
		{"a.js", "f(1); // one\n", "f(1);\n", true},
		{"a.js", "/** Teh fee. */\nf('//x', /[/]*/, a / b);\n", "/** The fee. */\nf('//x', /[/]*/, a / b);\n", true},
		{"a.js", "f('// one');\n", "f('// two');\n", false},
		{"a.js", "return /\\/\\* a/;\n", "return /\\/\\* b/;\n", false},
		{"a.js", "x = a /2/ b; // z", "x = a /3/ b; // z", false},
		{"a.js", "f(`${a} // one`)", "f(`${a} // two`)", false},
		{"a.ts", "// @ts-ignore\nf()", "f()", false},
		{"a.go", "package a\n\n// F is.\nfunc F() {}\n", "package a\n\nfunc F() {} // F was.\n", true},
		{"a.go", "package a\n\nvar s = `// one`\n", "package a\n\nvar s = `// two`\n", false},
		{"a.go", "package a\n\n//go:noinline\nfunc F() {}\n", "package a\n\nfunc F() {}\n", false},
		{"a.py", "# one\n", "# two\n", false},
	} {
		a, b := Bare(c.file, c.a), Bare(c.file, c.b)
		if got := a != "" && a == b; got != c.same {
			t.Errorf("%s: %q and %q: same is %v\n%q\n%q", c.file, c.a, c.b, got, a, b)
		}
	}
}

func TestWhichFilesAreTests(t *testing.T) {
	for p, want := range map[string]bool{
		"a.test.ts": true, "test.js": true, "test/app.js": true, "lib/__tests__/x.js": true, "a_test.go": true,
		"test/support/env.js": false, "latest.js": false, "src/contest.js": false, "test/index.d.ts": false, "main.go": false,
	} {
		if Test(p) != want {
			t.Errorf("%s: %v", p, !want)
		}
	}
	for like, want := range map[string]string{"src/a.test.ts": "src/a.new.test.ts", "test/a.js": "test/a.new.js", "test.js": "test-new.js"} {
		if got := Beside(strings.TrimSuffix(like, Suffix(like)), like, "new"); got != want {
			t.Errorf("%s: %s, want %s", like, got, want)
		}
	}
}
