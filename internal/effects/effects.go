// SPDX-License-Identifier: MIT

package effects

import (
	"bufio"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

//go:embed recorder.cjs
var recorder []byte

// Recorder sets up a directory that watched files will write to. touched is
// the functions, by file and name, whose callers it is worth knowing.
func Recorder(dir, root string, touched [][2]string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	near := []string{}
	for _, t := range touched {
		near = append(near, key(t[0], t[1]))
	}
	b, _ := json.Marshal(map[string]any{"root": root, "touched": near})
	if err := os.WriteFile(filepath.Join(dir, "config.json"), b, 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "recorder.cjs"), recorder, 0o644)
}

var (
	constLine   = regexp.MustCompile(`(?m)^((?:export\s+)?)const(\s+[A-Za-z_$][\w$]*\s*[:=])`)
	defaultName = regexp.MustCompile(`(?m)^export\s+default\s+([A-Za-z_$][\w$]*)\s*;?[ \t]*$`)
	valueLine   = regexp.MustCompile(`(?m)^(?:export\s+)?(?:default\s+)?(?:(?:async\s+)?function\*?|const|let|var|(?:abstract\s+)?class)\s+([A-Za-z_$][\w$]*)`)
	enumLine    = regexp.MustCompile(`(?m)^(?:export\s+)?const\s+enum\b`)
	overload    = regexp.MustCompile(`(?m)^(?:export\s+)?(?:declare\s+)(?:function|const|let|var|class)\s+([A-Za-z_$][\w$]*)`)
)

// Watch returns a file's text with its top-level functions made to report to
// the recorder in dir. label is the name used for the file in the record.
func Watch(text, label, dir string) string {
	names := map[string]bool{}
	for _, m := range valueLine.FindAllStringSubmatch(comments.ReplaceAllString(text, "$1"), -1) {
		names[m[1]] = true
	}
	delete(names, "enum")
	for _, m := range overload.FindAllStringSubmatch(text, -1) {
		delete(names, m[1])
	}
	if len(names) == 0 && !strings.Contains(text, "exports") {
		return text
	}
	hold := enumLine.FindAllString(text, -1)
	text = enumLine.ReplaceAllString(text, "\x00")
	text = constLine.ReplaceAllString(text, "${1}let${2}") // so that the name can be given the watched version
	for _, h := range hold {
		text = strings.Replace(text, "\x00", h, 1)
	}
	text = defaultName.ReplaceAllStringFunc(text, func(s string) string {
		if n := defaultName.FindStringSubmatch(s)[1]; names[n] {
			return "export { " + n + " as default };"
		}
		return s
	})
	var list []string
	for _, n := range sorted(names) {
		list = append(list, fmt.Sprintf("%s: [() => %s, (v) => { %s = v; }]", n, n, n))
	}
	at := strings.TrimSuffix(dir, "/") + "/"
	head := "// @ts-nocheck\n"
	if strings.HasPrefix(text, "#!") {
		if i := strings.IndexByte(text, '\n'); i >= 0 {
			head, text = text[:i+1]+head, text[i+1:]
		}
	}
	return head + text + fmt.Sprintf("\n;(() => { const r = globalThis.process?.getBuiltinModule?.('node:module')?.createRequire(%q)(%q); r?.wrap(%q, { %s }, typeof module === 'undefined' ? null : module, () => globalThis); })();\n",
		at, at+"recorder.cjs", label, strings.Join(list, ", "))
}

func sorted[T any](m map[string]T) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Record is what one run of the tests wrote down.
type Record struct {
	Loaded map[string]bool             // files the tests loaded
	Funcs  map[string]Func             // by file and name
	Calls  map[string]map[string]*Seen // function, then what it was given
	On     bool                        // the recorder ran and says so, whether or not it heard anything
	Tests  map[string]bool             // tests that call something the change touches, for runners that say which is running. For JavaScript, their files
	Unsure bool                        // something it touches was called, and the runner does not say from which test
}

// Func is one watched function.
type Func struct {
	File, Name string
	Params     []string // nil if they are not plain names
	Waits      bool     // async, or hands out a sequence
}

// Seen is one set of arguments, and every answer they got.
type Seen struct {
	Given string
	JSON  string // the arguments, if they can be used again
	Got   map[string]string
}

func key(file, name string) string { return file + "\x00" + name }

// Read collects what a run wrote, and clears it for the next.
func Read(dir string) (*Record, error) {
	r := &Record{Loaded: map[string]bool{}, Funcs: map[string]Func{}, Calls: map[string]map[string]*Seen{}, Tests: map[string]bool{}}
	fs, err := filepath.Glob(filepath.Join(dir, "out-*.jsonl"))
	if err != nil {
		return nil, err
	}
	for _, f := range fs {
		in, err := os.Open(f)
		if err != nil {
			return nil, err
		}
		sc := bufio.NewScanner(in)
		sc.Buffer(nil, 8<<20)
		for sc.Scan() {
			var l struct {
				L, D, On, U         int
				F, N, K, A, J, O, R string
				T                   string
				P                   []string
				W                   bool
			}
			if json.Unmarshal(sc.Bytes(), &l) != nil {
				continue // a process that was stopped mid-line
			}
			k := key(l.F, l.N)
			switch {
			case l.On == 1:
				r.On = true
			case l.U == 1:
				r.Unsure = true
			case l.T != "":
				r.Tests[l.T] = true
			case l.L == 1:
				r.Loaded[l.F] = true
			case l.D == 1:
				r.Funcs[k] = Func{l.F, l.N, l.P, l.W}
			default:
				if r.Calls[k] == nil {
					r.Calls[k] = map[string]*Seen{}
				}
				s := r.Calls[k][l.K]
				if s == nil {
					s = &Seen{l.A, l.J, map[string]string{}}
					r.Calls[k][l.K] = s
				}
				if s.JSON == "" {
					s.JSON = l.J // it is only written the first time
				}
				s.Got[l.O] = l.R
			}
		}
		err = sc.Err()
		in.Close()
		if err != nil {
			return nil, err
		}
		os.Remove(f)
	}
	return r, nil
}

// Add takes in what another run of the same code wrote.
func (r *Record) Add(o *Record) {
	for f := range o.Loaded {
		r.Loaded[f] = true
	}
	r.On, r.Unsure = r.On || o.On, r.Unsure || o.Unsure
	for t := range o.Tests {
		r.Tests[t] = true
	}
	for k, f := range o.Funcs {
		r.Funcs[k] = f
	}
	for k, calls := range o.Calls {
		if r.Calls[k] == nil {
			r.Calls[k] = map[string]*Seen{}
		}
		for g, s := range calls {
			if had := r.Calls[k][g]; had != nil {
				for h, v := range s.Got {
					had.Got[h] = v
				}
			} else {
				r.Calls[k][g] = s
			}
		}
	}
}

// Move is a function that answers differently now.
type Move struct {
	File, Name           string
	Edited               bool   // the change edits the function itself
	Through              string // what it uses that changed, if known
	Root                 string // the edited name at the start of that chain, if known
	Last                 bool   // nothing else that moved gets there through it
	Given, Before, After string // the simplest example
	Count                int    // how many sets of arguments moved
}

// Change is everything needed to compare two versions.
type Change struct {
	Old, New *Tree
	Changed  []string          // source files edited or removed, by their old path
	Moved    map[string]string // files that moved, old path to new
	Renamed  map[string]string // names that changed, old to new
	Talk     []string          // files where only comments changed

	spots spread
}

func (c *Change) now(old string) string {
	if n := c.Moved[old]; n != "" {
		return n
	}
	return old
}

func (c *Change) name(old string) string {
	head, rest, dot := strings.Cut(old, ".")
	if n := c.Renamed[head]; n != "" {
		head = n
	}
	if !dot {
		return head
	}
	if n := c.Renamed[rest]; n != "" {
		rest = n
	}
	return head + "." + rest
}

// Compare lists the functions that gave a different answer to the same
// question. again is a second run of the old code: anything that differs
// between the two old runs varies on its own, and says nothing.
func (c *Change) Compare(before, again, after *Record) []Move {
	var out []Move
	spots := c.touched()
	for k, calls := range before.Calls {
		file, name, _ := strings.Cut(k, "\x00")
		nk := key(c.now(file), c.name(name))
		var m *Move
		for given, was := range calls {
			is := after.Calls[nk][given]
			twice := again.Calls[k][given]
			if is == nil || len(was.Got) != 1 || twice == nil || !same(was.Got, twice.Got) {
				continue
			}
			fresh, old, still := "", "", false
			for _, h := range sorted(is.Got) {
				if _, had := was.Got[h]; !had {
					fresh = is.Got[h]
				} else {
					still = true // the answer depends on something the arguments do not show
				}
			}
			if fresh == "" || still {
				continue
			}
			for _, v := range was.Got {
				old = v
			}
			if checked.MatchString(old) || checked.MatchString(fresh) {
				continue
			}
			if m == nil {
				m = &Move{File: c.now(file), Name: c.name(name), Edited: c.edited(file, name)}
				m.Through, m.Root = spots.why(m.File, m.Name), spots.root(m.File, m.Name)
			}
			m.Count++
			shows, had := old != fresh, m.Before != m.After // a long answer may differ only after what was kept of it
			if m.Given == "" && m.Before == "" || shows && !had || shows == had && simpler(was.Given+old+fresh, m.Given+m.Before+m.After) {
				m.Given, m.Before, m.After = was.Given, old, fresh
			}
		}
		if m != nil {
			out = append(out, *m)
		}
	}
	used := map[string]bool{}
	for _, m := range out {
		used[m.Through] = true
	}
	for i := range out {
		out[i].Last = !used[owner(out[i].File, out[i].Name)]
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Edited != out[j].Edited {
			return !out[i].Edited
		}
		return key(out[i].File, out[i].Name) < key(out[j].File, out[j].Name)
	})
	return out
}

// A test may hand its own checks to the code. One that fails there is thrown
// through the code, and says that the test noticed, not what the code gives.
var checked = regexp.MustCompile(`^throws (Jest)?Assertion(Error|Failed)?\w*\(`)

func simpler(a, b string) bool { return len(a) < len(b) || len(a) == len(b) && a < b }

func same(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if _, ok := b[k]; !ok {
			return false
		}
	}
	return true
}

func (c *Change) edited(file, name string) bool {
	was, is := c.Old.get(file), c.New.get(c.now(file))
	owner, method, dot := strings.Cut(name, ".")
	if isGo(file) || isPy(file) {
		owner, dot = name, false
	}
	if dot {
		n := c.name(name)
		o, m, _ := strings.Cut(n, ".")
		return part(was, owner, method) != part(is, o, m)
	}
	a, b := c.Old.decls(file)[owner].body, c.New.decls(c.now(file))[c.name(owner)].body
	for o, n := range c.Renamed {
		a = regexp.MustCompile(`\b`+regexp.QuoteMeta(o)+`\b`).ReplaceAllString(a, n)
	}
	return a != b
}

// spread is what the edited names reach: every declaration that uses one, and
// so on outward, with the name it reaches the change through.
type spread map[string]map[string]string

func (s spread) why(file, name string) string { return s[file][owner(file, name)] }

// root follows the chain back to the edited name it starts from.
func (s spread) root(file, name string) string {
	owner := owner(file, name)
	via, in := s[file][owner]
	if !in {
		return ""
	}
	for seen := map[string]bool{}; via != "" && !seen[via]; {
		seen[via] = true
		owner = via
		via = ""
		for _, f := range sorted(s) {
			if v, ok := s[f][owner]; ok {
				if via = v; v == "" {
					break
				}
			}
		}
	}
	return owner
}

// touched works outward from the declarations the change edits. It goes by
// name within files that depend on each other, so it can include too much but
// should not leave much out.
func (c *Change) touched() spread {
	if c.spots != nil {
		return c.spots
	}
	out := spread{}
	c.spots = out
	type at struct{ file, name string }
	var todo []at
	for _, f := range c.Changed {
		n := c.now(f)
		a, b := c.Old.decls(f), c.New.decls(n)
		out[n] = map[string]string{}
		for name := range a {
			if to := c.name(name); c.edited(f, name) {
				out[n][to] = ""
				todo = append(todo, at{n, to})
			}
		}
		for name := range b {
			if _, had := a[name]; !had {
				if _, in := out[n][name]; !in && !c.isNewName(name) {
					out[n][name] = ""
					todo = append(todo, at{n, name})
				}
			}
		}
	}
	files, _ := c.New.Reach(c.newPaths())
	parts := map[string]map[string]decl{}
	for _, f := range files {
		if watched(f) {
			parts[f] = c.New.decls(f)
		}
	}
	for i := 0; i < len(todo); i++ {
		t := todo[i]
		uses := regexp.MustCompile(`(^|[^\w$.])` + regexp.QuoteMeta(t.name) + `($|[^\w$])`)
		reach, _ := c.New.Reach([]string{t.file})
		for _, f := range reach {
			uses := uses
			if isGo(f) {
				uses = usesGo(t.name, path.Dir(f) == path.Dir(t.file))
			} else if isPy(f) {
				uses = usesPy(t.name)
			}
			for name, d := range parts[f] {
				if f == t.file && name == t.name || !uses.MatchString(inside(f, name, d.body)) {
					continue
				}
				if out[f] == nil {
					out[f] = map[string]string{}
				}
				if _, had := out[f][name]; !had {
					out[f][name] = t.name
					todo = append(todo, at{f, name})
				}
			}
		}
	}
	return out
}

// inside is a declaration's text, less the name it declares.
func inside(file, name, body string) string {
	if isGo(file) {
		_, m, dot := strings.Cut(name, ".")
		if !dot {
			m = name
		}
		return regexp.MustCompile(`^(func (\([^)]*\) )?)?`+regexp.QuoteMeta(m)+`\b`).ReplaceAllString(body, "")
	}
	if isPy(file) {
		_, rest, _ := strings.Cut(body, "\n")
		first, _, _ := strings.Cut(body, "\n")
		if m := name[strings.LastIndex(name, ".")+1:]; !strings.Contains(first, "@") {
			first = regexp.MustCompile(`^(\d+ (?:async )?(?:def|class)? ?)`+regexp.QuoteMeta(m)+`\b`).ReplaceAllString(first, "$1")
		}
		return first + "\n" + rest
	}
	return strings.TrimPrefix(body, name)
}

func (c *Change) isNewName(n string) bool {
	for _, x := range c.Renamed {
		if x == n {
			return true
		}
	}
	return false
}

func (c *Change) newPaths() []string {
	var out []string
	for _, f := range c.Changed {
		out = append(out, c.now(f))
	}
	return out
}

// Watchable lists the files to watch on each side, old path to new, nearest
// the change first.
func (c *Change) Watchable() [][2]string {
	back := map[string]string{}
	for o, n := range c.Moved {
		back[n] = o
	}
	var out [][2]string
	seen := map[string]bool{}
	add := func(old, now string) {
		if seen[old] || !watched(now) || !watched(old) || !c.Old.has(old) || !c.New.has(now) {
			return
		}
		seen[old] = true
		out = append(out, [2]string{old, now})
	}
	a, _ := c.New.Reach(c.newPaths())
	for _, f := range a {
		if o := back[f]; o != "" {
			add(o, f)
		} else {
			add(f, f)
		}
	}
	b, _ := c.Old.Reach(c.Changed)
	for _, f := range b {
		add(f, c.now(f))
	}
	return out
}

// Reached lists the functions of one side that the change touches, by file and
// name. If the body of a class changed, that is all its methods.
func (c *Change) Reached(old bool) (out [][2]string) {
	spots := c.touched()
	for _, f := range c.Watchable() {
		t, file := c.New, f[1]
		if old {
			t, file = c.Old, f[0]
		}
		for n, d := range t.decls(file) {
			if !d.fn {
				continue
			}
			nn := n
			if old {
				nn = c.name(n)
			}
			_, in := spots[f[1]][nn]
			if i := strings.LastIndex(nn, "."); !in && i > 0 {
				_, in = spots[f[1]][nn[:i]]
			}
			if in {
				out = append(out, [2]string{file, n})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return key(out[i][0], out[i][1]) < key(out[j][0], out[j][1]) })
	return
}

func (t *Tree) has(f string) bool { t.load(); return t.set[f] }

// Tests splits a tree's tests into those that load something the change
// reaches, and those that do not and so cannot notice it.
func (t *Tree) Tests(changed []string) (near, far []string) {
	files, _ := t.Reach(changed)
	in := map[string]bool{}
	for _, f := range files {
		in[f] = true
	}
	for _, f := range t.Files {
		if Test(f) && !skipped.MatchString(f) && (!isGo(f) || codeGo(f)) && (!isPy(f) || codePy(f)) {
			if in[f] {
				near = append(near, f)
			} else if isPy(f) || !placed.MatchString(f) || runnable.MatchString(f) { // the others may be used by a test that stays
				far = append(far, f)
			}
		}
	}
	return
}

// Unseen lists functions that use something the change edits and that no test
// called, so nothing can be said about them.
func (c *Change) Unseen(before, after *Record) []string {
	called := map[string]bool{}
	for k := range before.Calls {
		f, n, _ := strings.Cut(k, "\x00")
		called[key(c.now(f), owner(f, c.name(n)))] = true
	}
	for k := range after.Calls {
		f, n, _ := strings.Cut(k, "\x00")
		called[key(f, owner(f, n))] = true
	}
	var out []string
	back := map[string]string{}
	for o, n := range c.Moved {
		back[n] = o
	}
	for f, names := range c.touched() {
		if shown.MatchString(f) {
			continue
		}
		old := f
		if back[f] != "" {
			old = back[f]
		}
		was, is := c.Old.decls(old), c.New.decls(f)
		for n, via := range names {
			if _, had := was[n]; via != "" && had && is[n].fn && !called[key(f, n)] {
				out = append(out, n+" in "+f)
			}
		}
	}
	sort.Strings(out)
	return out
}

// shown is code that explains or measures the product, and is not part of it.
var shown = regexp.MustCompile(`(^|/)(examples?|bench(marks?)?|docs?|demos?)/`)

const values, combos = 6, 64

// Replay writes a test that puts more questions to functions the change
// reaches. A parameter is given values that the project's own tests used for a
// parameter of the same name anywhere, so nothing is made up. Only functions
// that work things out from their arguments are called: see calculates.
// It returns the text for the old tree and for the new, or nothing.
func (c *Change) Replay(r *Record, dir string, runner string) (old, now string) {
	pool := map[string][]string{}
	add := func(p, v string) {
		for _, x := range pool[p] {
			if x == v {
				return
			}
		}
		if len(pool[p]) < 40 {
			pool[p] = append(pool[p], v)
		}
	}
	for _, k := range sorted(r.Calls) {
		if f := r.Funcs[k].File; isGo(f) || isPy(f) {
			continue
		}
		ps := r.Funcs[k].Params
		for _, g := range sorted(r.Calls[k]) {
			var vs []json.RawMessage
			if s := r.Calls[k][g]; s.JSON == "" || json.Unmarshal([]byte(s.JSON), &vs) != nil {
				continue
			}
			for i, v := range vs {
				if i < len(ps) {
					add(ps[i], string(v))
				}
			}
		}
	}
	spots := c.touched()
	type job struct {
		name string
		args []string
	}
	oldJobs, newJobs := map[string][]job{}, map[string][]job{}
	for _, k := range sorted(r.Funcs) {
		f := r.Funcs[k]
		nf, nn := c.now(f.File), c.name(f.Name)
		if _, in := spots[nf][nn]; !in || isGo(nf) || isPy(nf) || f.Waits || f.Params == nil || strings.Contains(f.Name, ".") ||
			!exported(c.Old.get(f.File), f.Name) || !exported(c.New.get(nf), nn) ||
			!c.Old.calculates(f.File, map[string]bool{}) || !c.New.calculates(nf, map[string]bool{}) {
			continue
		}
		sets := []string{""}
		for i, p := range f.Params {
			vs := pool[p]
			if len(vs) > values { // spread over what was seen, not only the first few
				var few []string
				for j := 0; j < values; j++ {
					few = append(few, vs[j*(len(vs)-1)/(values-1)])
				}
				vs = few
			}
			var next []string
			for _, s := range sets {
				for _, v := range vs {
					if i > 0 {
						v = s + "," + v
					}
					next = append(next, v)
				}
			}
			sets = next[:min(len(next), combos)]
		}
		if len(sets) > 0 {
			oldJobs[f.File] = append(oldJobs[f.File], job{f.Name, sets})
			newJobs[nf] = append(newJobs[nf], job{nn, sets})
		}
	}
	if len(oldJobs) == 0 {
		return "", ""
	}
	text := func(jobs map[string][]job) string {
		var o strings.Builder
		o.WriteString("// @ts-nocheck\n")
		if runner == "vitest" {
			o.WriteString("import { test as again } from 'vitest';\n")
		} else {
			o.WriteString("const again = typeof test === 'function' ? test : typeof it === 'function' ? it : (_, f) => f();\n")
		}
		o.WriteString("again('seaworthy asks again', async () => {\n")
		for _, f := range sorted(jobs) {
			fmt.Fprintf(&o, "  { const m = await import(%q);\n", relative(dir, f))
			for _, j := range jobs[f] {
				fmt.Fprintf(&o, "    for (const a of [%s]) { try { (m.%s ?? m.default?.%s)(...a); } catch {} }\n", "["+strings.Join(j.args, "], [")+"]", j.name, j.name)
			}
			o.WriteString("  }\n")
		}
		o.WriteString("});\n")
		return o.String()
	}
	return text(oldJobs), text(newJobs)
}

func exported(text, name string) bool {
	n := regexp.QuoteMeta(name)
	return regexp.MustCompile(`(?m)^export\s+(?:async\s+)?(?:function|const|let|var)\s+` + n + `\b|^export\s*\{[^}]*\b` + n + `\b[^}]*\}|^module\.exports\s*=\s*\{[^}]*\b` + n + `\b|^(?:module\.)?exports\.` + n + `\s*=`).MatchString(text)
}

func relative(from, to string) string {
	r, err := filepath.Rel(from, to)
	if err != nil {
		return "./" + path.Base(to)
	}
	if r = filepath.ToSlash(r); !strings.HasPrefix(r, ".") {
		r = "./" + r
	}
	return r
}

// Suffix is the ending that makes a runner pick a test file up.
func Suffix(p string) string { return runnable.FindString(p) }

// Beside names a new test file that the runner will pick up, as it does like.
func Beside(stem, like, tag string) string {
	if s := Suffix(like); s != "" {
		return stem + "." + tag + s
	}
	ext := path.Ext(like)
	if ext == ".py" { // pytest looks for test_*.py and *_test.py, and wants no two of the same name
		dir, base := path.Split(strings.TrimSuffix(stem, ext))
		if tag = strings.ReplaceAll(tag, "-", "_"); !strings.HasPrefix(base, "test_") {
			base = "test_" + base
		}
		return dir + base + "_" + tag + ext
	}
	if stem = strings.TrimSuffix(stem, ext); regexp.MustCompile(`^tests?\.`).MatchString(path.Base(like)) { // AVA and Node look for test.js and test-*.js
		return path.Join(path.Dir(stem), "test-"+tag+ext)
	}
	return stem + "." + tag + ext
}

// Key turns a function's key in the old record into its key in the new.
func (c *Change) Key(old string) string {
	f, n, _ := strings.Cut(old, "\x00")
	return key(c.now(f), c.name(n))
}
