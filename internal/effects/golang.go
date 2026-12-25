// SPDX-License-Identifier: MIT

package effects

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/scanner"
	"go/token"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// ---- Go ----

//go:embed recorder_go.txt
var recorderGo string

// WatchPkg is the folder, at the root of each module, that holds the recorder.
const WatchPkg = "seaworthywatch"

var (
	goSkipped = regexp.MustCompile(`(^|/)(vendor|testdata|node_modules|\.git|[_.][^/]*)/`)
	encoded   = regexp.MustCompile(`\.pb(\.\w+)?\.go$|(^|/)bindata\.go$`) // written by a tool, and mostly data
	modLine   = regexp.MustCompile(`(?m)^module\s+"?([^\s"]+)"?`)
)

func isGo(p string) bool { return strings.HasSuffix(p, ".go") }

func codeGo(p string) bool { return isGo(p) && !goSkipped.MatchString(p) }

type module struct{ dir, path string }

// module finds the module a file belongs to: the nearest go.mod above it.
func (t *Tree) module(f string) (module, bool) {
	t.load()
	for _, m := range t.mods {
		if m.dir == "." || strings.HasPrefix(f, m.dir+"/") {
			return m, true
		}
	}
	return module{}, false
}

// folder is where an import path leads, if it is one of this repository's own.
func (t *Tree) folder(spec string) string {
	for _, m := range t.mods {
		if spec == m.path {
			return m.dir
		}
		if strings.HasPrefix(spec, m.path+"/") {
			return path.Join(m.dir, strings.TrimPrefix(spec, m.path+"/"))
		}
	}
	return ""
}

// goEdges links each Go file to the rest of its package and to the packages it
// imports. Go is compiled a package at a time, so any file can use any other.
func (t *Tree) goEdges() {
	in := map[string][]string{}
	for _, f := range t.Files {
		if codeGo(f) && !Test(f) {
			in[path.Dir(f)] = append(in[path.Dir(f)], f)
		}
	}
	for _, f := range t.Files {
		if !codeGo(f) {
			continue
		}
		for _, o := range in[path.Dir(f)] {
			if o != f {
				t.edges[f] = append(t.edges[f], o)
			}
		}
		x, err := parser.ParseFile(token.NewFileSet(), "", t.get(f), parser.ImportsOnly)
		if err != nil {
			continue
		}
		for _, i := range x.Imports {
			if s, err := strconv.Unquote(i.Path.Value); err == nil {
				if d := t.folder(s); d != "" && d != path.Dir(f) {
					t.edges[f] = append(t.edges[f], in[d]...)
				}
			}
		}
	}
}

// Lay returns the files that watching a Go project needs beside its own: one
// recorder for each module. dir is where it writes, root the checkout.
func (t *Tree) Lay(files []string, dir, root string) map[string][]byte {
	out := map[string][]byte{}
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	for _, f := range files {
		if m, ok := t.module(f); ok && isGo(f) {
			out[path.Join(m.dir, WatchPkg, "watch.go")] = []byte(strings.NewReplacer("@DIR@", strconv.Quote(dir), "@ROOT@", strconv.Quote(root)).Replace(recorderGo))
		}
	}
	return out
}

type edit struct {
	at, end int
	put     string
}

func apply(text string, es []edit) string {
	sort.SliceStable(es, func(i, j int) bool { return es[i].at < es[j].at })
	var o strings.Builder
	at := 0
	for _, e := range es {
		o.WriteString(text[at:e.at])
		o.WriteString(e.put)
		at = e.end
	}
	o.WriteString(text[at:])
	return o.String()
}

// WatchGo returns a Go file's text with its functions made to report to the
// recorder. No line moves, so whatever prints line numbers prints the same.
func (t *Tree) WatchGo(text, label string) string {
	m, ok := t.module(label)
	if !ok {
		return text
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", text, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return text
	}
	for _, i := range f.Imports {
		if i.Path.Value == `"C"` {
			return text
		}
	}
	at := func(p token.Pos) int { return fset.File(p).Offset(p) }
	var es []edit
	n := 0
	// names gives every entry in a list a name, and returns them.
	names := func(l *ast.FieldList, tag string) (out []string) {
		if l == nil {
			return nil
		}
		i := 0
		for _, x := range l.List {
			if len(x.Names) == 0 {
				name := fmt.Sprintf("sw%s%d", tag, i)
				es = append(es, edit{at(x.Type.Pos()), at(x.Type.Pos()), name + " "})
				out = append(out, name)
				i++
			}
			for _, id := range x.Names {
				name := id.Name
				if name == "_" {
					name = fmt.Sprintf("sw%s%d", tag, i)
					es = append(es, edit{at(id.Pos()), at(id.End()), name})
				}
				out = append(out, name)
				i++
			}
		}
		return
	}
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Body == nil || fn.Name.Name == "_" || fn.Recv == nil && (fn.Name.Name == "init" || fn.Name.Name == "main") || directed(fn.Doc) {
			continue
		}
		n++
		args := names(fn.Recv, "r")
		if ts := fn.Type.TypeParams; ts != nil {
			var each []string
			for _, x := range ts.List {
				for _, id := range x.Names {
					if id.Name != "_" {
						each = append(each, "(*"+id.Name+")(nil)")
					}
				}
			}
			args = append(args, WatchPkg+".Types{"+strings.Join(each, ", ")+"}")
		}
		ps := names(fn.Type.Params, "a")
		args = append(args, ps...)
		rs := fn.Type.Results
		if rs != nil && !rs.Opening.IsValid() { // one result, written without brackets
			es = append(es, edit{at(rs.Pos()), at(rs.Pos()), "("})
		}
		var back []string
		for _, r := range names(rs, "o") {
			back = append(back, "&"+r)
		}
		if rs != nil && !rs.Opening.IsValid() {
			es = append(es, edit{at(rs.End()), at(rs.End()), ")"})
		}
		call := []string{strconv.Quote(label), strconv.Quote(called(fn)), strconv.Quote(strings.Join(ps, ","))}
		in := at(fn.Body.Lbrace) + 1
		es = append(es, edit{in, in, fmt.Sprintf(" defer %s.Call(%s)(%s); ", WatchPkg, strings.Join(append(call, args...), ", "), strings.Join(back, ", "))})
	}
	if n == 0 {
		return text
	}
	es = append(es, edit{at(f.Name.End()), at(f.Name.End()), fmt.Sprintf("; import %s %q", WatchPkg, m.path+"/"+WatchPkg)})
	return apply(text, es) + fmt.Sprintf("\nfunc init() { %s.File(%q) }\n", WatchPkg, label)
}

// directed says whether a function carries an instruction to the compiler,
// such as go:nosplit, that the watching would break.
func directed(doc *ast.CommentGroup) bool {
	if doc != nil {
		for _, c := range doc.List {
			if strings.HasPrefix(c.Text, "//go:") || strings.HasPrefix(c.Text, "//export ") {
				return true
			}
		}
	}
	return false
}

// called is a function's name with its receiver's type: Invoice.Total.
func called(fn *ast.FuncDecl) string {
	if fn.Recv == nil || len(fn.Recv.List) == 0 {
		return fn.Name.Name
	}
	x := fn.Recv.List[0].Type
	for {
		switch y := x.(type) {
		case *ast.StarExpr:
			x = y.X
		case *ast.ParenExpr:
			x = y.X
		case *ast.IndexExpr:
			x = y.X
		case *ast.IndexListExpr:
			x = y.X
		case *ast.Ident:
			return y.Name + "." + fn.Name.Name
		default:
			return fn.Name.Name
		}
	}
}

// splitGo lists the declarations in a Go file, without their comments.
func splitGo(text string) map[string]decl {
	out := map[string]decl{}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", text, parser.SkipObjectResolution)
	if err != nil {
		return out
	}
	say := func(n any) string {
		var b bytes.Buffer
		printer.Fprint(&b, fset, n)
		return strings.Join(strings.Fields(b.String()), " ")
	}
	add := func(name, body string, fn bool) {
		if name == "_" {
			return
		}
		if old, dup := out[name]; dup { // several init functions
			body = old.body + " " + body
		}
		out[name] = decl{name, body, fn}
	}
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			add(called(d), say(d), d.Body != nil && called(d) != "init" && called(d) != "main")
		case *ast.GenDecl:
			if d.Tok == token.IMPORT {
				continue
			}
			whole := ""
			if s := say(d); d.Tok == token.CONST && strings.Contains(s, "iota") { // each value depends on the ones above it
				whole = s
			}
			for _, s := range d.Specs {
				switch s := s.(type) {
				case *ast.TypeSpec:
					add(s.Name.Name, say(s), false)
				case *ast.ValueSpec:
					body := whole
					if body == "" {
						body = say(s)
					}
					for _, id := range s.Names {
						add(id.Name, body, false)
					}
				}
			}
		}
	}
	return out
}

// usesGo matches a name where a file would use it: bare inside its own
// package, after a dot from anywhere else.
func usesGo(name string, same bool) *regexp.Regexp {
	if _, method, dot := strings.Cut(name, "."); dot {
		return regexp.MustCompile(`\.` + regexp.QuoteMeta(method) + `\b`)
	}
	if same {
		return regexp.MustCompile(`(^|[^\w.])` + regexp.QuoteMeta(name) + `\b`)
	}
	return regexp.MustCompile(`\w\.` + regexp.QuoteMeta(name) + `\b`)
}

// Apart gives every name a Go test file declares a new one, so that the file
// can sit in the same package as a later version of itself.
func Apart(text string) string {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", text, parser.ParseComments)
	if err != nil || f.Scope == nil {
		return ""
	}
	to := map[*ast.Object]string{}
	for name, o := range f.Scope.Objects {
		switch {
		case name == "TestMain":
			to[o] = "seaworthyOldMain"
		default:
			to[o] = name + "SeaworthyOld"
		}
	}
	var es []edit
	field := map[*ast.Ident]bool{} // names of fields, which stay
	ast.Inspect(f, func(n ast.Node) bool {
		if c, ok := n.(*ast.CompositeLit); ok {
			switch c.Type.(type) {
			case *ast.MapType, *ast.ArrayType:
			default:
				for _, x := range c.Elts {
					if kv, ok := x.(*ast.KeyValueExpr); ok {
						if id, ok := kv.Key.(*ast.Ident); ok {
							field[id] = true
						}
					}
				}
			}
		}
		if id, ok := n.(*ast.Ident); ok && id.Obj != nil && to[id.Obj] != "" && !field[id] {
			at := fset.File(id.Pos()).Offset(id.Pos())
			es = append(es, edit{at, at + len(id.Name), to[id.Obj]})
		}
		return true
	})
	seen := map[int]bool{}
	var once []edit
	for _, e := range es {
		if !seen[e.at] {
			seen[e.at] = true
			once = append(once, e)
		}
	}
	return apply(text, once)
}

// ApartName is where that copy goes. The ending is kept, because _linux_test.go
// means something.
func ApartName(p string) string { return path.Join(path.Dir(p), "seaworthyold_"+path.Base(p)) }

// pureGo are packages that only work things out.
var pureGo = regexp.MustCompile(`^(bytes|cmp|container/(heap|list|ring)|encoding/(base32|base64|binary|csv|hex|json)|errors|fmt|hash(/.+)?|maps|math(/big|/bits|/cmplx)?|net/url|path|regexp|slices|sort|strconv|strings|unicode(/utf8|/utf16)?|html|crypto/(md5|sha1|sha256|sha512|hmac|subtle))$`)

func (t *Tree) calculatesGo(dir string, seen map[string]bool) bool {
	if seen[dir] {
		return true
	}
	seen[dir] = true
	for _, f := range t.Files {
		if path.Dir(f) != dir || !codeGo(f) || Test(f) {
			continue
		}
		x, err := parser.ParseFile(token.NewFileSet(), "", t.get(f), parser.ImportsOnly)
		if err != nil {
			return false
		}
		for _, i := range x.Imports {
			s, _ := strconv.Unquote(i.Path.Value)
			if d := t.folder(s); d != "" {
				if !t.calculatesGo(d, seen) {
					return false
				}
			} else if !pureGo.MatchString(s) {
				return false
			}
		}
	}
	return true
}

var basic = map[string]string{"byte": "uint8", "rune": "int32"}

func init() {
	for _, s := range strings.Fields("bool string int int8 int16 int32 int64 uint uint8 uint16 uint32 uint64 float32 float64") {
		basic[s] = s
	}
}

// ReplayGo is Replay for Go: tests to add on each side, by path.
func (c *Change) ReplayGo(r *Record) (old, now map[string][]byte) {
	pool := map[string][]string{} // by a parameter's name and type
	types := map[string][]string{}
	for _, k := range sorted(r.Calls) {
		f := r.Funcs[k]
		if !isGo(f.File) {
			continue
		}
		for _, g := range sorted(r.Calls[k]) {
			var vs []string
			if s := r.Calls[k][g]; s.JSON == "" || json.Unmarshal([]byte(s.JSON), &vs) != nil {
				continue
			}
			if len(vs) > len(f.Params) { // the first is what the method was called on
				vs = vs[len(vs)-len(f.Params):]
			}
			var ts []string
			for i, v := range vs {
				typ, val, _ := strings.Cut(v, " ")
				ts = append(ts, typ)
				id := f.Params[i] + " " + typ
				if have := pool[id]; len(have) < 40 && !has(have, val) {
					pool[id] = append(have, val)
				}
			}
			types[k] = ts
		}
	}
	type job struct {
		name string
		args []string
	}
	jobs := [2]map[string][]job{{}, {}}
	spots := c.touched()
	for _, f := range c.Watchable() {
		if !isGo(f[0]) || spots[f[1]] == nil || !c.Old.calculatesGo(path.Dir(f[0]), map[string]bool{}) || !c.New.calculatesGo(path.Dir(f[1]), map[string]bool{}) {
			continue
		}
		x, err := parser.ParseFile(token.NewFileSet(), "", c.Old.get(f[0]), parser.SkipObjectResolution)
		if err != nil {
			continue
		}
		for _, d := range x.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || fn.Body == nil || fn.Type.TypeParams != nil || fn.Name.Name == "init" || fn.Name.Name == "main" || fn.Name.Name == "_" {
				continue
			}
			nn := c.name(fn.Name.Name)
			if _, in := spots[f[1]][nn]; !in {
				continue
			}
			known := types[key(f[0], fn.Name.Name)]
			sets, i := []string{""}, 0
			for _, p := range fn.Type.Params.List {
				for _, id := range p.Names {
					typ := ""
					if len(known) > i {
						typ = known[i]
					} else if b, ok := p.Type.(*ast.Ident); ok {
						typ = basic[b.Name]
					}
					var next []string
					for _, s := range sets {
						for _, v := range spreadOut(pool[id.Name+" "+typ]) {
							if i > 0 {
								v = s + ", " + v
							}
							next = append(next, v)
						}
					}
					sets = next[:min(len(next), combos)]
					i++
				}
				if len(p.Names) == 0 {
					sets = nil
				}
			}
			if i == 0 || len(sets) == 0 {
				continue
			}
			jobs[0][path.Dir(f[0])] = append(jobs[0][path.Dir(f[0])], job{fn.Name.Name, sets})
			jobs[1][path.Dir(f[1])] = append(jobs[1][path.Dir(f[1])], job{nn, sets})
		}
	}
	text := func(t *Tree, jobs map[string][]job) map[string][]byte {
		out := map[string][]byte{}
		for _, dir := range sorted(jobs) {
			var o strings.Builder
			fmt.Fprintf(&o, "package %s\n\nimport \"testing\"\n\nfunc TestSeaworthyAsksAgain(t *testing.T) {\n\ttry := func(f func()) {\n\t\tdefer func() { recover() }()\n\t\tf()\n\t}\n", t.packageName(dir))
			for _, j := range jobs[dir] {
				for _, a := range j.args {
					fmt.Fprintf(&o, "\ttry(func() { %s(%s) })\n", j.name, a)
				}
			}
			o.WriteString("}\n")
			out[path.Join(dir, "seaworthy_again_test.go")] = []byte(o.String())
		}
		return out
	}
	return text(c.Old, jobs[0]), text(c.New, jobs[1])
}

func (t *Tree) packageName(dir string) string {
	for _, f := range t.Files {
		if path.Dir(f) == dir && codeGo(f) && !Test(f) {
			if x, err := parser.ParseFile(token.NewFileSet(), "", t.get(f), parser.PackageClauseOnly); err == nil {
				return x.Name.Name
			}
		}
	}
	return "main"
}

// spreadOut picks a few values from across those that were seen.
func spreadOut(vs []string) []string {
	if len(vs) <= values {
		return vs
	}
	var few []string
	for j := 0; j < values; j++ {
		few = append(few, vs[j*(len(vs)-1)/(values-1)])
	}
	return few
}

func has(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// Packages lists the module folders and, in each, the packages whose tests are
// given, as go test wants them.
func (t *Tree) Packages(tests []string) map[string][]string {
	out := map[string][]string{}
	for _, f := range tests {
		m, ok := t.module(f)
		if !ok || !isGo(f) {
			continue
		}
		rel, err := filepath.Rel(m.dir, path.Dir(f))
		if err != nil {
			continue
		}
		if p := "./" + filepath.ToSlash(rel); !has(out[m.dir], p) {
			out[m.dir] = append(out[m.dir], p)
		}
	}
	return out
}

func bareGo(text string) string {
	fset := token.NewFileSet()
	if _, err := parser.ParseFile(fset, "", text, parser.PackageClauseOnly); err != nil {
		return ""
	}
	var s scanner.Scanner
	b := []byte(text)
	s.Init(fset.AddFile("", -1, len(b)), b, nil, 0)
	var o strings.Builder
	for {
		_, t, lit := s.Scan()
		if t == token.EOF {
			break
		}
		if t == token.SEMICOLON {
			lit = ";"
		}
		o.WriteString(t.String() + " " + lit + "\n")
	}
	return o.String()
}
