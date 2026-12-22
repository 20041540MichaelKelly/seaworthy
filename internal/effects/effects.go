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

// Recorder sets up a directory that watched files will write to.
func Recorder(dir, root string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	b, _ := json.Marshal(map[string]string{"root": root})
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
	return head + text + fmt.Sprintf("\n;(() => { const r = globalThis.process?.getBuiltinModule?.('node:module')?.createRequire(%q)(%q); r?.wrap(%q, { %s }, typeof module === 'undefined' ? null : module); })();\n",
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
	r := &Record{map[string]bool{}, map[string]Func{}, map[string]map[string]*Seen{}}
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
				L, D                int
				F, N, K, A, J, O, R string
				P                   []string
				W                   bool
			}
			if json.Unmarshal(sc.Bytes(), &l) != nil {
				continue // a process that was stopped mid-line
			}
			k := key(l.F, l.N)
			switch {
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
			fresh := ""
			for _, h := range sorted(is.Got) {
				if _, had := was.Got[h]; !had {
					fresh = is.Got[h]
				}
			}
			if fresh == "" {
				continue
			}
			var old string
			for _, v := range was.Got {
				old = v
			}
			if m == nil {
				m = &Move{File: c.now(file), Name: c.name(name), Edited: c.edited(file, name)}
				m.Through, m.Root = spots.why(m.File, m.Name), spots.root(m.File, m.Name)
			}
			m.Count++
			if m.Given == "" && m.Before == "" || simpler(was.Given+old+fresh, m.Given+m.Before+m.After) {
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
		owner, _, _ := strings.Cut(out[i].Name, ".")
		out[i].Last = !used[owner]
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Edited != out[j].Edited {
			return !out[i].Edited
		}
		return key(out[i].File, out[i].Name) < key(out[j].File, out[j].Name)
	})
	return out
}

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
	if dot {
		n := c.name(name)
		o, m, _ := strings.Cut(n, ".")
		return part(was, owner, method) != part(is, o, m)
	}
	a, b := split(was)[owner].body, split(is)[c.name(owner)].body
	for o, n := range c.Renamed {
		a = regexp.MustCompile(`\b`+regexp.QuoteMeta(o)+`\b`).ReplaceAllString(a, n)
	}
	return a != b
}

// spread is what the edited names reach: every declaration that uses one, and
// so on outward, with the name it reaches the change through.
type spread map[string]map[string]string

func (s spread) why(file, name string) string {
	owner, _, _ := strings.Cut(name, ".")
	return s[file][owner]
}

// root follows the chain back to the edited name it starts from.
func (s spread) root(file, name string) string {
	owner, _, _ := strings.Cut(name, ".")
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
		a, b := split(c.Old.get(f)), split(c.New.get(n))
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
			parts[f] = split(c.New.get(f))
		}
	}
	for i := 0; i < len(todo); i++ {
		t := todo[i]
		uses := regexp.MustCompile(`(^|[^\w$.])` + regexp.QuoteMeta(t.name) + `($|[^\w$])`)
		reach, _ := c.New.Reach([]string{t.file})
		for _, f := range reach {
			for name, d := range parts[f] {
				if f == t.file && name == t.name || !uses.MatchString(strings.TrimPrefix(d.body, name)) {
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
		if Test(f) && !skipped.MatchString(f) {
			if in[f] {
				near = append(near, f)
			} else {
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
		o, _, _ := strings.Cut(c.name(n), ".")
		called[key(c.now(f), o)] = true
	}
	for k := range after.Calls {
		f, n, _ := strings.Cut(k, "\x00")
		o, _, _ := strings.Cut(n, ".")
		called[key(f, o)] = true
	}
	var out []string
	back := map[string]string{}
	for o, n := range c.Moved {
		back[n] = o
	}
	for f, names := range c.touched() {
		old := f
		if back[f] != "" {
			old = back[f]
		}
		was, is := split(c.Old.get(old)), split(c.New.get(f))
		for n, via := range names {
			if _, had := was[n]; via != "" && had && is[n].fn && !called[key(f, n)] {
				out = append(out, n+" in "+f)
			}
		}
	}
	sort.Strings(out)
	return out
}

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
		if _, in := spots[nf][nn]; !in || f.Waits || f.Params == nil || strings.Contains(f.Name, ".") ||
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
			o.WriteString("const again = typeof test === 'function' ? test : (_, f) => f();\n")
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

// Beside names a new test file with the same ending as one the runner already
// picks up.
func Beside(stem, like, tag string) string { return stem + "." + tag + Suffix(like) }

// Key turns a function's key in the old record into its key in the new.
func (c *Change) Key(old string) string {
	f, n, _ := strings.Cut(old, "\x00")
	return key(c.now(f), c.name(n))
}
