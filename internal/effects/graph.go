// SPDX-License-Identifier: MIT

// Package effects finds what a change does beyond the code it edits. It works
// out which files depend on the change, watches their functions while the
// project's own tests run on the old code and on the new, and compares.
package effects

import (
	"encoding/json"
	"path"
	"regexp"
	"sort"
	"strings"
)

// Tree is one version of a repository: every tracked path, and a way to read one.
type Tree struct {
	Files []string
	Read  func(string) string

	set    map[string]bool
	edges  map[string][]string
	users  map[string][]string // edges, the other way round
	pkgs   map[string]string   // workspace package name to directory
	alias  []alias
	text   map[string]string
	mods   []module // Go modules, deepest first
	parts  map[string]map[string]decl
	dotted map[string]string // Python files, by the name they are imported by
}

type alias struct{ under, prefix, suffix, target string }

var (
	source   = regexp.MustCompile(`\.[cm]?[jt]sx?$`)
	declared = regexp.MustCompile(`\.d\.[cm]?ts$`)
	skipped  = regexp.MustCompile(`(^|/)(node_modules|dist|build|out|coverage|\.next|\.git|vendor)/|(^|/)[^/]*\.config\.[^/]+$|\.min\.js$`)
	runnable = regexp.MustCompile(`\.(test|spec)\.[cm]?[jt]sx?$`)
	testish  = regexp.MustCompile(`(^|/)(__tests__|__mocks__|__fixtures__|tests?|e2e|cypress|fixtures)/`)
	// Runners such as Mocha, AVA and Node's own also go by the folder, or by the name test.js.
	placed   = regexp.MustCompile(`(^|/)(__tests__|tests?|specs?)/[^/]+\.[cm]?[jt]sx?$|(^|/)tests?\.[cm]?[jt]sx?$|(^|/)test-[^/]+\.[cm]?[jt]sx?$|[^/][-_]test\.[cm]?[jt]sx?$`)
	support  = regexp.MustCompile(`(?i)(^|/)(support|helpers?|utils?|setup|fixtures?|env|common|data)(/|\.[cm]?[jt]sx?$)|(^|/)_[^/]*$`)
	imported = regexp.MustCompile(`(?:\bfrom\s*|\bimport\s*\(?\s*|\brequire\s*\(\s*)['"]([^'"\n]+)['"]`)
	comments = regexp.MustCompile(`(?s)/\*.*?\*/|(?m)(^|[\s;{}(,])//[^\n]*`)
	exts     = []string{"", ".ts", ".tsx", ".js", ".jsx", ".mts", ".cts", ".mjs", ".cjs", ".json", "/index.ts", "/index.tsx", "/index.js", "/index.jsx", "/index.mts", "/index.mjs"}
)

// Code reports whether a path is source this package can follow.
func Code(p string) bool {
	return codeGo(p) || codePy(p) || source.MatchString(p) && !declared.MatchString(p) && !skipped.MatchString(p)
}

// Test reports whether a path is a test a runner would pick up.
func Test(p string) bool {
	return runnable.MatchString(p) || strings.HasSuffix(p, "_test.go") || pyTest.MatchString(p) || placed.MatchString(p) && !support.MatchString(p) && !declared.MatchString(p)
}

// Script reports whether a path is a JavaScript or TypeScript file that a test runner starts by itself.
func Script(p string) bool { return runnable.MatchString(p) && !skipped.MatchString(p) }

func watched(p string) bool {
	if isGo(p) {
		return codeGo(p) && !Test(p) && !encoded.MatchString(p)
	}
	if isPy(p) {
		return watchedPy(p)
	}
	return Code(p) && !Test(p) && !testish.MatchString(p)
}

func (t *Tree) get(p string) string {
	if s, ok := t.text[p]; ok {
		return s
	}
	s := t.Read(p)
	t.text[p] = s
	return s
}

func (t *Tree) load() {
	if t.set != nil {
		return
	}
	t.set, t.edges, t.pkgs, t.text = map[string]bool{}, map[string][]string{}, map[string]string{}, map[string]string{}
	for _, f := range t.Files {
		t.set[f] = true
	}
	for _, f := range t.Files {
		if path.Base(f) == "go.mod" && !goSkipped.MatchString(f) {
			if m := modLine.FindStringSubmatch(t.get(f)); m != nil {
				t.mods = append(t.mods, module{path.Dir(f), m[1]})
			}
		}
		if skipped.MatchString(f) {
			continue
		}
		switch b := path.Base(f); {
		case b == "package.json":
			var p struct{ Name string }
			if json.Unmarshal([]byte(t.get(f)), &p) == nil && p.Name != "" && path.Dir(f) != "." {
				t.pkgs[p.Name] = path.Dir(f)
			}
		case (strings.HasPrefix(b, "tsconfig") || strings.HasPrefix(b, "jsconfig")) && strings.HasSuffix(b, ".json"):
			t.paths(f)
		}
	}
	sort.SliceStable(t.alias, func(i, j int) bool { return len(t.alias[i].under) > len(t.alias[j].under) })
	sort.SliceStable(t.mods, func(i, j int) bool {
		return strings.Count("/"+t.mods[i].dir, "/") > strings.Count("/"+t.mods[j].dir, "/") || t.mods[j].dir == "." && t.mods[i].dir != "."
	})
	t.goEdges()
	t.pyEdges()
	for _, f := range t.Files {
		if !Code(f) || isGo(f) || isPy(f) {
			continue
		}
		for _, m := range imported.FindAllStringSubmatch(comments.ReplaceAllString(t.get(f), "$1"), -1) {
			t.edges[f] = append(t.edges[f], t.resolve(f, m[1])...)
		}
	}
}

var trailing = regexp.MustCompile(`,(\s*[}\]])`)

func (t *Tree) paths(f string) {
	var c struct {
		CompilerOptions struct {
			BaseURL string              `json:"baseUrl"`
			Paths   map[string][]string `json:"paths"`
		}
	}
	// Globs such as "src/**/*" look like comments, so only whole-line ones are taken out.
	s := regexp.MustCompile(`(?m)^\s*//[^\n]*$|(?m)\s//\s[^\n"]*$|(?m)^\s*/\*[^\n]*\*/\s*$`).ReplaceAllString(t.get(f), "")
	if json.Unmarshal([]byte(trailing.ReplaceAllString(s, "$1")), &c) != nil {
		return
	}
	dir := path.Dir(f)
	base := path.Join(dir, c.CompilerOptions.BaseURL)
	for k, vs := range c.CompilerOptions.Paths {
		pre, suf, _ := strings.Cut(k, "*")
		for _, v := range vs {
			t.alias = append(t.alias, alias{dir, pre, suf, path.Join(base, v)})
		}
	}
	if c.CompilerOptions.BaseURL != "" {
		t.alias = append(t.alias, alias{dir, "", "", path.Join(base, "*")})
	}
}

func (t *Tree) find(p string) string {
	p = path.Clean(p)
	for _, e := range exts {
		if t.set[p+e] {
			return p + e
		}
	}
	if e := path.Ext(p); e == ".js" || e == ".mjs" || e == ".cjs" || e == ".jsx" { // TypeScript is imported by the name it will have
		for _, x := range []string{".ts", ".tsx", ".mts", ".cts"} {
			if q := strings.TrimSuffix(p, e) + x; t.set[q] {
				return q
			}
		}
	}
	return ""
}

func (t *Tree) resolve(from, spec string) []string {
	if strings.HasPrefix(spec, ".") {
		if p := t.find(path.Join(path.Dir(from), spec)); p != "" {
			return []string{p}
		}
		return nil
	}
	for _, a := range t.alias {
		if a.under != "." && !strings.HasPrefix(from, a.under+"/") || !strings.HasPrefix(spec, a.prefix) || !strings.HasSuffix(spec, a.suffix) || len(spec) < len(a.prefix)+len(a.suffix) {
			continue
		}
		star := spec[len(a.prefix) : len(spec)-len(a.suffix)]
		if p := t.find(strings.Replace(a.target, "*", star, 1)); p != "" {
			return []string{p}
		}
	}
	for name, dir := range t.pkgs {
		if spec != name && !strings.HasPrefix(spec, name+"/") {
			continue
		}
		sub := strings.TrimPrefix(strings.TrimPrefix(spec, name), "/")
		sub = strings.TrimPrefix(strings.TrimPrefix(sub, "dist/"), "src/")
		for _, d := range []string{path.Join(dir, "src", sub), path.Join(dir, sub), path.Join(dir, "lib", sub)} {
			if p := t.find(d); p != "" && Code(p) {
				return []string{p}
			}
		}
		// It is one of ours but its entry point is not obvious, so assume all of it.
		var all []string
		for _, f := range t.Files {
			if strings.HasPrefix(f, dir+"/") && watched(f) {
				all = append(all, f)
			}
		}
		return all
	}
	return nil
}

// Reach returns every file that depends on the given ones, nearest first, and
// for each the file it reaches the change through.
func (t *Tree) Reach(from []string) (files []string, via map[string]string) {
	t.load()
	if t.users == nil {
		t.users = map[string][]string{}
		for _, f := range t.Files {
			for _, d := range t.edges[f] {
				t.users[d] = append(t.users[d], f)
			}
		}
	}
	via = map[string]string{}
	seen := map[string]bool{}
	for _, f := range from {
		if t.set[f] && !seen[f] {
			seen[f] = true
			files = append(files, f)
		}
	}
	for i := 0; i < len(files); i++ {
		for _, u := range t.users[files[i]] {
			if !seen[u] {
				seen[u] = true
				via[u] = files[i]
				files = append(files, u)
			}
		}
	}
	return
}

var impure = regexp.MustCompile(`\b(process|fetch|Date|crypto|globalThis|global|window|document|localStorage|sessionStorage|setTimeout|setInterval|setImmediate|queueMicrotask|eval|XMLHttpRequest|WebSocket|Worker|Deno|Bun)\b|Math\.random|import\s*\(|import\.meta|\brequire\b`)

// calculates reports whether a file, and all it imports, only works things out:
// no packages, no clock, no network, no disk. Its functions can be called with
// other inputs without touching anything.
func (t *Tree) calculates(f string, seen map[string]bool) bool {
	if seen[f] {
		return true
	}
	seen[f] = true
	if strings.HasSuffix(f, ".json") {
		return true
	}
	s := comments.ReplaceAllString(t.get(f), "$1")
	s = regexp.MustCompile(`(?m)^import\s+type\b[^\n]*$`).ReplaceAllString(s, "")
	if impure.MatchString(s) {
		return false
	}
	for _, m := range imported.FindAllStringSubmatch(s, -1) {
		if !strings.HasPrefix(m[1], ".") {
			return false
		}
		to := t.resolve(f, m[1])
		if len(to) != 1 || !t.calculates(to[0], seen) {
			return false
		}
	}
	return true
}

// decl is one top-level declaration.
type decl struct {
	name, body string
	fn         bool // a function, a class, or something that could be either
}

var top = regexp.MustCompile(`(?m)^(?:export\s+)?(?:default\s+)?(?:declare\s+)?(?:async\s+)?(function\*?|const|let|var|class|abstract\s+class|enum|interface|type)\s+([A-Za-z_$][\w$]*)`)
var callable = regexp.MustCompile(`^(?:export\s+)?(?:const|let|var)\s+[\w$]+[^\n]*?(=>|\bfunction\b)|^(?:export\s+)?(?:const|let|var)\s+[\w$]+\s*(?::[^=\n]+)?=\s*(?:async\s*)?\([^)]*$`)

func split(text string) map[string]decl {
	text = comments.ReplaceAllString(text, "$1")
	at := top.FindAllStringSubmatchIndex(text, -1)
	out := map[string]decl{}
	for i, m := range at {
		end := len(text)
		if i+1 < len(at) {
			end = at[i+1][0]
		}
		kind, name, body := text[m[2]:m[3]], text[m[4]:m[5]], strings.Join(strings.Fields(text[m[0]:end]), " ")
		fn := strings.HasPrefix(kind, "function") || strings.HasSuffix(kind, "class")
		if kind == "const" || kind == "let" || kind == "var" {
			fn = callable.MatchString(text[m[0]:end])
		}
		if old, dup := out[name]; dup { // overloads
			body = old.body + " " + body
		}
		out[name] = decl{name, body, fn}
	}
	return out
}

var methodLine = `(?m)^([ \t]+)(?:(?:public|private|protected|static|async|override|readonly|get|set)[ \t]+)*\*?`

// part is one method of a class or object, as written.
func part(text, owner, method string) string {
	text = comments.ReplaceAllString(text, "$1")
	at := regexp.MustCompile(`(?m)^[^\n]*\b` + regexp.QuoteMeta(owner) + `\b[^\n]*[{(]\s*$`).FindStringIndex(text)
	if at == nil {
		return ""
	}
	text = text[at[1]:]
	m := regexp.MustCompile(methodLine + regexp.QuoteMeta(method) + `\b`).FindStringSubmatchIndex(text)
	if m == nil {
		return ""
	}
	indent := text[m[2]:m[3]]
	rest := text[m[1]:]
	end := len(rest)
	if n := regexp.MustCompile(`(?m)^` + indent + `[\w$*#\[]`).FindStringIndex(rest); n != nil {
		end = n[0]
	}
	return strings.Join(strings.Fields(text[m[0]:m[1]]+rest[:end]), " ")
}

// Calculates reports whether a file's functions depend only on their arguments.
func (t *Tree) Calculates(f string) bool {
	t.load()
	if isGo(f) {
		return t.calculatesGo(path.Dir(f), map[string]bool{})
	}
	if isPy(f) {
		return t.calculatesPy(f, map[string]bool{})
	}
	return t.calculates(f, map[string]bool{})
}

// decls lists a file's top-level declarations.
func (t *Tree) decls(f string) map[string]decl {
	text := t.get(f)
	if d, ok := t.parts[f]; ok {
		return d
	}
	if t.parts == nil {
		t.parts = map[string]map[string]decl{}
	}
	if isGo(f) {
		t.parts[f] = splitGo(text)
	} else if isPy(f) {
		t.parts[f] = splitPy(text)
	} else {
		t.parts[f] = split(text)
	}
	return t.parts[f]
}

// owner is the declaration a function belongs to. A JavaScript method is part
// of its class. A Go or Python method stands on its own.
func owner(file, name string) string {
	if isGo(file) || isPy(file) {
		return name
	}
	o, _, _ := strings.Cut(name, ".")
	return o
}

// Bare is a file's text without its comments, or nothing if that cannot be
// told for sure.
func Bare(p, text string) string {
	if isGo(p) {
		if strings.Contains(text, "//go:") || strings.Contains(text, "+build") || strings.Contains(text, "// #") {
			return ""
		}
		return bareGo(text)
	}
	if isPy(p) {
		return barePy(text)
	}
	if !source.MatchString(p) || strings.Contains(text, "@ts-") || strings.Contains(text, "webpack") || strings.Contains(text, "@__PURE__") {
		return ""
	}
	var o strings.Builder
	last := byte(0) // the last character that was not a space
	word := ""      // and the word it ended, if any
	for i := 0; i < len(text); {
		c := text[i]
		switch {
		case strings.HasPrefix(text[i:], "//"):
			for i < len(text) && text[i] != '\n' {
				i++
			}
		case strings.HasPrefix(text[i:], "/*"):
			j := strings.Index(text[i+2:], "*/")
			if j < 0 {
				return ""
			}
			if strings.Contains(text[i:i+2+j], "\n") {
				o.WriteByte('\n')
			} else {
				o.WriteByte(' ')
			}
			i += j + 4
		case c == '"' || c == '\'' || c == '`' || c == '/' && opens(last, word):
			j, class := i+1, false
			for ; j < len(text) && (text[j] != c || class); j++ {
				switch {
				case text[j] == '\\':
					j++
				case text[j] == '\n' && c != '`':
					return ""
				case c == '/' && text[j] == '[':
					class = true
				case c == '/' && text[j] == ']':
					class = false
				case c == '`' && strings.HasPrefix(text[j:], "${"): // what is inside may hold more of all this
					return ""
				}
			}
			if j >= len(text) {
				return ""
			}
			o.WriteString(text[i : j+1])
			i, last, word = j+1, c, ""
		default:
			o.WriteByte(c)
			if c != ' ' && c != '\t' && c != '\n' && c != '\r' {
				if letter(c) && i > 0 && letter(text[i-1]) {
					word += string(c)
				} else {
					word = string(c)
				}
				last = c
			}
			i++
		}
	}
	var lines []string
	for _, l := range strings.Split(o.String(), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	return strings.Join(lines, "\n")
}

func letter(c byte) bool {
	return c == '_' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// opens says whether a slash after this starts a pattern, not a division.
func opens(last byte, word string) bool {
	switch word {
	case "return", "typeof", "case", "in", "of", "void", "delete", "do", "else", "throw", "new", "instanceof", "yield", "await":
		return true
	}
	return last == 0 || !letter(last) && last != ')' && last != ']' && last != '}' && last != '"' && last != '\'' && last != '`' && last != '/'
}
