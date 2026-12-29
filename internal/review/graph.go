// SPDX-License-Identifier: MIT

package review

import (
	"encoding/json"
	"path"
	"regexp"
	"strings"

	"github.com/20041540MichaelKelly/seaworthy/internal/gitx"
	"github.com/20041540MichaelKelly/seaworthy/internal/model"
)

// ---- What loads what ----

type graph struct {
	k    *look
	t    *gitx.Tree
	pkgs map[string]pack              // by name
	also map[string]map[string]string // a folder's own short names for paths
	outs map[string][]edge
	page map[string]string // each file a browser loads, and what loads it
}

type pack struct {
	dir     string
	exports map[string]string
	imports map[string]string
}

type edge struct {
	to    string
	names []string // what it takes from there; none means everything
}

var (
	loads   = regexp.MustCompile(`\b(import|export)\s+(type\s+)?((?:[\w$]+\s*,?\s*)?(?:\{[^}]*\}|\*(?:\s+as\s+[\w$]+)?)?)\s*from\s*['"]([^'"\n]+)['"]|\bimport\s*\(\s*['"]([^'"\n]+)['"]|(?m:^\s*import\s*['"]([^'"\n]+)['"])`)
	endings = []string{"", ".ts", ".js", ".svelte", ".svelte.ts", ".svelte.js", ".tsx", ".jsx", ".mts", ".mjs", ".vue", "/index.ts", "/index.js", "/index.tsx", "/index.jsx", "/index.svelte", "/mod.ts", "/src/index.ts", "/src/index.js"}
	aside   = regexp.MustCompile(`\.(server|remote)\.|(^|/)server/|(^|/)\+(page\.|layout\.)?server\.|(^|/)hooks\.server\.|(^|/)hooks\.[jt]s$`)
)

func (k *look) graph() *graph {
	if k.net != nil {
		return k.net
	}
	g := &graph{k: k, t: k.now, pkgs: map[string]pack{}, also: map[string]map[string]string{}, outs: map[string][]edge{}}
	k.net = g
	for _, p := range k.now.Paths() {
		if path.Base(p) != "package.json" || strings.Contains("/"+p, "/node_modules/") {
			continue
		}
		var j struct {
			Name    string
			Exports json.RawMessage
			Imports json.RawMessage
		}
		if json.Unmarshal([]byte(k.now.Read(p)), &j) == nil && j.Name != "" {
			g.pkgs[j.Name] = pack{path.Dir(p), flat(j.Exports), flat(j.Imports)}
		}
	}
	return g
}

// flat turns a package's exports into a list of names and the files they stand for.
func flat(raw json.RawMessage) map[string]string {
	out := map[string]string{}
	var pick func(any) string
	pick = func(v any) string {
		switch x := v.(type) {
		case string:
			return x
		case map[string]any:
			for _, how := range []string{"svelte", "browser", "import", "default", "types", "require"} {
				if s := pick(x[how]); s != "" {
					return s
				}
			}
		}
		return ""
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return out
	}
	if m, ok := v.(map[string]any); ok {
		for name, x := range m {
			if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "#") {
				out[name] = pick(x)
			}
		}
	}
	if s := pick(v); s != "" && len(out) == 0 {
		out["."] = s
	}
	return out
}

func (g *graph) find(p string) string {
	p = path.Clean(p)
	for _, x := range endings {
		if g.t.Has(p + x) {
			return p + x
		}
	}
	if e := path.Ext(p); e == ".js" || e == ".jsx" || e == ".mjs" {
		if q := strings.TrimSuffix(p, e) + strings.Replace(e, "js", "ts", 1); g.t.Has(q) {
			return q
		}
	}
	return ""
}

// aliases reads the short names for paths that a project's settings give it.
func (g *graph) aliases(dir string) map[string]string {
	if a, ok := g.also[dir]; ok {
		return a
	}
	out := map[string]string{}
	g.also[dir] = out
	for _, n := range []string{"tsconfig.json", "jsconfig.json", "tsconfig.app.json", "tsconfig.base.json"} {
		f := path.Join(dir, n)
		if !g.t.Has(f) {
			continue
		}
		code, _ := blank("x.ts", g.t.Read(f))
		var j struct {
			CompilerOptions struct {
				BaseURL string
				Paths   map[string][]string
			}
		}
		if json.Unmarshal([]byte(regexp.MustCompile(`,(\s*[}\]])`).ReplaceAllString(code, "$1")), &j) != nil {
			continue
		}
		for from, to := range j.CompilerOptions.Paths {
			if len(to) > 0 {
				out[from] = path.Join(dir, j.CompilerOptions.BaseURL, to[0])
			}
		}
	}
	return out
}

func through(names map[string]string, want string) (string, bool) {
	if to, ok := names[want]; ok && to != "" {
		return to, true
	}
	for from, to := range names {
		if a, b, star := strings.Cut(from, "*"); star && to != "" && len(want) >= len(a)+len(b) && strings.HasPrefix(want, a) && strings.HasSuffix(want, b) {
			return strings.Replace(to, "*", want[len(a):len(want)-len(b)], 1), true
		}
	}
	return "", false
}

// file finds what an import in a file stands for, if it is part of this repository.
func (g *graph) file(from, spec string) string {
	if strings.HasPrefix(spec, ".") {
		return g.find(path.Join(path.Dir(from), spec))
	}
	if strings.HasPrefix(spec, "$lib") {
		for d := path.Dir(from); d != "." && d != "/"; d = path.Dir(d) {
			if f := g.find(path.Join(d, "lib", spec[4:])); path.Base(d) == "src" && f != "" {
				return f
			}
		}
	}
	for d := path.Dir(from); ; d = path.Dir(d) {
		if to, ok := through(g.aliases(d), spec); ok {
			if f := g.find(to); f != "" {
				return f
			}
		}
		if strings.HasPrefix(spec, "#") && g.t.Has(path.Join(d, "package.json")) {
			for _, p := range g.pkgs {
				if to, ok := through(p.imports, spec); ok && p.dir == d {
					return g.find(path.Join(d, to))
				}
			}
		}
		if d == "." || d == "/" {
			break
		}
	}
	parts := strings.SplitN(spec, "/", 3)
	name := parts[0]
	if strings.HasPrefix(spec, "@") && len(parts) > 1 {
		name += "/" + parts[1]
	}
	p, ok := g.pkgs[name]
	if !ok {
		return ""
	}
	sub := strings.TrimPrefix(spec[len(name):], "/")
	entry := "."
	if sub != "" {
		entry += "/" + sub
	}
	if to, ok := through(p.exports, entry); ok {
		if f := g.find(path.Join(p.dir, to)); f != "" {
			return f
		}
		if f := g.find(path.Join(p.dir, strings.Replace(strings.TrimPrefix(to, "./"), "dist/", "src/", 1))); f != "" { // built from there
			return f
		}
	}
	for _, d := range []string{"src", "", "src/lib"} {
		at := path.Join(p.dir, d, sub)
		if sub == "" {
			at = path.Join(p.dir, d, "index")
		}
		if f := g.find(at); f != "" {
			return f
		}
	}
	return ""
}

// offered says whether a package names a file as one that others may load.
func (g *graph) offered(f string) bool {
	for _, p := range g.pkgs {
		if !inside(p.dir, f) {
			continue
		}
		own := "./" + strings.TrimPrefix(strings.TrimPrefix(f, p.dir), "/")
		for _, to := range p.exports {
			a, b, star := strings.Cut(to, "*")
			if own == to || star && strings.HasPrefix(own, a) && strings.HasSuffix(own, b) {
				return true
			}
		}
	}
	return false
}

func (g *graph) from(f string) []edge {
	if e, ok := g.outs[f]; ok {
		return e
	}
	var out []edge
	for _, m := range loads.FindAllStringSubmatch(g.k.open(f).code, -1) {
		if m[2] != "" {
			continue
		}
		spec := m[4] + m[5] + m[6]
		to := g.file(f, spec)
		if to == "" {
			continue
		}
		e := edge{to: to}
		if a, b := strings.IndexByte(m[3], '{'), strings.IndexByte(m[3], '}'); a >= 0 && b > a {
			some := false
			for _, x := range strings.Split(m[3][a+1:b], ",") {
				if w := strings.Fields(x); len(w) > 0 && w[0] != "type" {
					e.names, some = append(e.names, w[0]), true
				}
			}
			if head := strings.Trim(m[3][:a], " ,\t\n"); head != "" {
				e.names, some = append(e.names, "default"), true
			}
			if !some {
				continue // only types, and nothing of those runs
			}
		} else if m[3] != "" && !strings.Contains(m[3], "*") {
			e.names = []string{"default"}
		}
		out = append(out, e)
	}
	g.outs[f] = out
	return out
}

var remote = regexp.MustCompile(`^\s*;?\s*['"]use server['"]`)

var passes = regexp.MustCompile(`\bexport\s+(?:type\s+)?(\*(?:\s+as\s+[\w$]+)?|\{[^}]*\})\s*from\s*['"]([^'"\n]+)['"]`)

// real follows a file that only hands on what others make to those others.
// A bundler leaves out what nobody takes, so the rest are not loaded.
func (g *graph) real(e edge, deep int) []edge {
	page := g.k.open(e.to)
	if remote.MatchString(page.code) {
		return nil // a browser only gets a way to call these
	}
	hand := passes.FindAllStringSubmatch(page.code, -1)
	if len(e.names) == 0 || len(hand) == 0 || deep > 6 {
		return []edge{e}
	}
	var out []edge
	for _, n := range e.names {
		if regexp.MustCompile(`\bexport\s+(?:default\s+)?(?:async\s+)?(?:function\*?|const|let|class|enum)\s+` + regexp.QuoteMeta(n) + `\b`).MatchString(page.code) {
			out = append(out, edge{e.to, []string{n}})
			continue
		}
		for _, h := range hand {
			to := g.file(e.to, h[2])
			if to == "" {
				continue
			}
			if strings.HasPrefix(h[1], "*") {
				if there := g.k.open(to).code; regexp.MustCompile(`\b` + regexp.QuoteMeta(n) + `\b`).MatchString(there) {
					out = append(out, g.real(edge{to, []string{n}}, deep+1)...)
				}
				continue
			}
			for _, x := range strings.Split(strings.Trim(h[1], "{}"), ",") {
				if w := strings.Fields(x); len(w) > 0 && w[len(w)-1] == n {
					out = append(out, g.real(edge{to, []string{w[0]}}, deep+1)...)
				}
			}
		}
	}
	return out
}

// browser lists the files a browser loads, and for each what loads it.
func (g *graph) browser() map[string]string {
	if g.page != nil {
		return g.page
	}
	g.page = map[string]string{}
	var next []string
	add := func(f, by string) {
		if _, had := g.page[f]; !had && !aside.MatchString(f) {
			g.page[f] = by
			next = append(next, f)
		}
	}
	for _, p := range g.t.Paths() {
		if tests.MatchString(p) || made.MatchString(p) {
			continue
		}
		switch ext := path.Ext(p); {
		case ext == ".svelte" || ext == ".vue", regexp.MustCompile(`(^|/)(\+(page|layout)|hooks\.client)\.[jt]s$`).MatchString(p):
			add(p, "")
		case ext == ".tsx" || ext == ".jsx" || ext == ".ts" || ext == ".js":
			if s := strings.TrimLeft(g.t.Read(p), " \t\n;"); strings.HasPrefix(s, "'use client'") || strings.HasPrefix(s, `"use client"`) {
				add(p, "")
			}
		case path.Base(p) == "index.html":
			for _, m := range regexp.MustCompile(`<script[^>]*type=["']module["'][^>]*src=["']/?([^"']+)["']`).FindAllStringSubmatch(g.t.Read(p), -1) {
				if f := path.Join(path.Dir(p), m[1]); g.t.Has(f) {
					add(f, p)
				}
			}
		}
	}
	for i := 0; i < len(next); i++ {
		f := next[i]
		for _, e := range g.from(f) {
			for _, r := range g.real(e, 0) {
				add(r.to, f)
			}
		}
	}
	return g.page
}

// ---- Code in the wrong place ----

var (
	onlyNode = regexp.MustCompile(`\bprocess\s*\.\s*(stdout|stderr|stdin|exit|cwd|argv|hrtime|memoryUsage|on|pid|platform|nextTick)\b|\bBuffer\s*\.\s*(from|alloc|concat|byteLength|isBuffer)\b|\b__dirname\b|\b__filename\b|\bfrom\s*['"](node:[\w/]+|fs|fs/promises|path|os|child_process|http|https|net|stream|crypto)['"]`)
	onlyPage = regexp.MustCompile(`\b(window|document|localStorage|sessionStorage|navigator)\s*[.\[]`)
	aware    = regexp.MustCompile(`typeof\s+(process|Buffer|window|document|self|globalThis)|\bimport\.meta\.env\.SSR\b|\bglobalThis\s*[.?]+\s*process|\b(browser|building|isBrowser|isServer|IS_SERVER|IN_BROWSER)\b`)
)

// hidden is a setting read the way a server does, or by a page Vite builds.
var hidden = regexp.MustCompile(`\bprocess\.env\.([A-Z][A-Z0-9_]+)|\bimport\.meta\.env\.([A-Z][A-Z0-9_]+)`)

// stoodIn is what Next.js puts something harmless in the place of.
var stoodIn = regexp.MustCompile(`^process|^Buffer|^__|['"](path|os|crypto|stream|http|https)['"]`)

// nexts says whether a file belongs to a Next.js app.
func (k *look) nexts(p string) bool {
	return strings.Contains(k.now.Read(path.Join(home(k.now, p), "package.json")), `"next"`)
}

func (k *look) places() {
	for _, c := range k.changes {
		if !script.MatchString(c.Path) || tool.MatchString(c.Path) || aside.MatchString(c.Path) || route.MatchString(c.Path) {
			continue
		}
		g, at := k.open(c.Path), newLines(c).at
		if aware.MatchString(g.code) {
			continue
		}
		code := strings.Split(g.code, "\n")
		for _, l := range c.Added {
			if !at[l.N] || l.N > len(code) {
				continue
			}
			if m := hidden.FindStringSubmatch(code[l.N-1]); m != nil {
				n := m[1] + m[2]
				if _, there := k.graph().browser()[c.Path]; there && (screen.MatchString(c.Path) || regexp.MustCompile(`^\s*;?['"]use client`).MatchString(g.code)) && !known[n] && (m[1] == "" || k.nexts(c.Path)) && !regexp.MustCompile(`^(NEXT_PUBLIC|PUBLIC|VITE)_|^(DEV|PROD|MODE|SSR|BASE_URL)$`).MatchString(n) && !strings.Contains(g.code, "envPrefix") {
					k.say("empty-in-browser", model.Warn, c.Path, l.N, "`"+n+"` is empty here, because a browser loads this file", "Only settings with a public prefix are sent to a browser.", "Read it on the server, or give it the prefix if anyone may see it.")
				}
			}
			if m := onlyNode.FindString(code[l.N-1]); m != "" {
				by, there := k.graph().browser()[c.Path]
				if !there || k.nexts(c.Path) && stoodIn.MatchString(m) || k.again("server-only", c.Path) {
					continue
				}
				k.say("server-only", model.Warn, c.Path, l.N, "`"+clip(m, 40)+"` only exists on a server, and a browser loads this file", k.graph().chain(c.Path, by),
					"Use something that both have, or move it to a file that only the server loads.")
			}
		}
		k.tooSoon(c, g, at)
	}
}

// chain says how a browser comes to load a file.
func (g *graph) chain(f, by string) string {
	if by == "" {
		return "It is part of a page."
	}
	way := []string{by}
	for len(way) < 4 && g.page[way[len(way)-1]] != "" {
		way = append(way, g.page[way[len(way)-1]])
	}
	if len(way) == 1 {
		return way[0] + " loads it."
	}
	return way[0] + " loads it, which " + strings.Join(way[1:], " loads, which ") + " loads."
}

// tooSoon finds what only a browser has, used while the server is still
// drawing the page.
func (k *look) tooSoon(c gitx.Change, g *page, at map[int]bool) {
	if !strings.HasSuffix(c.Path, ".svelte") {
		return
	}
	root := home(k.now, c.Path)
	if !k.now.Has(path.Join(root, "svelte.config.js")) && !k.now.Has(path.Join(root, "svelte.config.ts")) || !strings.Contains(k.now.Read(path.Join(root, "package.json")), "@sveltejs/kit") {
		return
	}
	for _, p := range k.now.Paths() {
		if inside(root, p) && regexp.MustCompile(`(^|/)\+(page|layout)(\.server)?\.[jt]s$`).MatchString(p) && regexp.MustCompile(`\bssr\s*=\s*false`).MatchString(k.now.Read(p)) {
			return
		}
	}
	for _, m := range regexp.MustCompile(`<script[^>]*>`).FindAllStringIndex(g.bones, -1) {
		end := strings.Index(g.bones[m[1]:], "</script>")
		if end < 0 {
			continue
		}
		body, depth, from := g.bones[m[1]:m[1]+end], 0, 0
		for i := 0; i < len(body); i++ {
			switch body[i] {
			case '{':
				depth++
			case '}':
				if depth--; depth == 0 {
					from = i + 1
				}
			case ';':
				if depth == 0 {
					from = i + 1
				}
			}
			if depth != 0 || i > 0 && letter(body[i-1]) || i > 0 && body[i-1] == '.' {
				continue
			}
			w := onlyPage.FindStringIndex(body[i:min(len(body), i+40)])
			if w == nil || w[0] != 0 || strings.Contains(body[from:i], "=>") || strings.Contains(body[from:i], "function") {
				continue
			}
			if n := lineAt(g.bones, m[1]+i); at[n] {
				k.say("too-soon", model.Warn, c.Path, n, "`"+clip(strings.TrimSpace(g.lines[n-1]), 60)+"` runs on the server first, where there is no "+strings.TrimRight(body[i:i+w[1]], " .["),
					"The server draws each page before a browser does, and this stops it with an error.", "Read it in onMount or $effect, or check `browser` first.")
			}
		}
	}
}
