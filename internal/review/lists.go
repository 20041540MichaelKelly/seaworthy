// SPDX-License-Identifier: MIT

package review

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/20041540MichaelKelly/seaworthy/internal/model"
)

// ---- The same list, kept in two places ----
//
// Kinds of thing get listed: in a type, in a switch, in a check on what comes
// in. When a change adds one to a list, and another list held exactly the same
// ones before, the other was usually meant to have it too.

type list struct {
	file  string
	line  int
	items map[string]bool
	where map[string]int // the line each is on
	keys  bool           // names of an object, not a plain list
}

// listsIn finds the lists of short texts in a file.
func listsIn(g *page) []list {
	s, bones := g.code, g.bones
	var out []list
	type open struct {
		c                 byte
		arr, keyed, cases list
		field             map[string]*list // for a list of objects: one field of each
		name              string
	}
	fresh := func(at int) list {
		return list{file: g.path, line: lineAt(s, at), items: map[string]bool{}, where: map[string]int{}}
	}
	put := func(l *list, x string, at int) {
		if x != "" && len(x) <= 60 && !strings.ContainsAny(x, " \n\t{}()<>") && !l.items[x] {
			l.items[x], l.where[x] = true, lineAt(s, at)
		}
	}
	keep := func(l list) {
		if len(l.items) >= 3 {
			out = append(out, l)
		}
	}
	top := &open{c: 0, cases: fresh(0)}
	stack := []*open{top}
	var chain *list // 'a' | 'b' | 'c'
	prev, word := byte(0), ""
	for i := 0; i < len(bones); {
		c := bones[i]
		cur := stack[len(stack)-1]
		switch {
		case c == '"' || c == '\'' || c == '`':
			e := strings.IndexByte(bones[i+1:], c)
			if e < 0 {
				i++
				continue
			}
			end := i + 1 + e
			x := s[i+1 : end]
			next := strings.TrimLeft(bones[end+1:min(len(bones), end+80)], " \t\n")
			switch {
			case word == "case" && prev == 'e':
				put(&cur.cases, x, i)
			case prev == '|' && chain != nil:
				put(chain, x, i)
			case strings.HasPrefix(next, "|") && !strings.HasPrefix(next, "||"):
				l := fresh(i)
				chain = &l
				put(chain, x, i)
			case cur.c == '[' && (prev == '[' || prev == ',') && (next == "" || next[0] == ',' || next[0] == ']'):
				put(&cur.arr, x, i)
			case cur.c == '{' && (prev == '{' || prev == ',') && strings.HasPrefix(next, ":"):
				put(&cur.keyed, x, i)
				cur.name = x
			case cur.c == '{' && prev == ':' && len(stack) > 1 && stack[len(stack)-2].c == '[':
				if up := stack[len(stack)-2]; cur.name != "" {
					if up.field == nil {
						up.field = map[string]*list{}
					}
					if up.field[cur.name] == nil {
						l := fresh(i)
						up.field[cur.name] = &l
					}
					put(up.field[cur.name], x, i)
				}
			}
			if chain != nil && !(strings.HasPrefix(next, "|") && !strings.HasPrefix(next, "||")) {
				keep(*chain)
				chain = nil
			}
			prev, word = c, ""
			i = end + 1
			continue
		case letter(c) && c != '$':
			e := i
			for e < len(bones) && letter(bones[e]) {
				e++
			}
			word = bones[i:e]
			next := strings.TrimLeft(bones[e:min(len(bones), e+40)], " \t\n")
			if cur.c == '{' && (prev == '{' || prev == ',' || prev == ';') && strings.HasPrefix(next, ":") {
				put(&cur.keyed, word, i)
				cur.name = word
			}
			prev = bones[e-1]
			i = e
			continue
		case c == '{' || c == '[' || c == '(':
			stack = append(stack, &open{c: c, arr: fresh(i), keyed: fresh(i), cases: fresh(i)})
		case c == '}' || c == ']' || c == ')':
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
				keep(cur.arr)
				keep(cur.cases)
				cur.keyed.keys = true
				keep(cur.keyed)
				for _, l := range cur.field {
					keep(*l)
				}
			}
		}
		if c > ' ' {
			prev = c
			if !letter(c) {
				word = ""
			}
		}
		i++
	}
	return out
}

func shared(a, b map[string]bool) (n int) {
	for x := range a {
		if b[x] {
			n++
		}
	}
	return
}

func (k *look) lists() {
	k.pairs()
	type grown struct {
		now, was list
		new      []string
		others   []string
	}
	var mine []*grown
	for _, c := range k.changes {
		if c.Old == "" {
			continue
		}
		g, old, at := k.open(c.Path), k.before(c), newLines(c).at
		var was []list
		for _, l := range listsIn(g) {
			hit := false
			for _, n := range l.where {
				hit = hit || at[n]
			}
			if !hit {
				continue
			}
			if was == nil {
				if was = listsIn(old); was == nil {
					was = []list{}
				}
			}
			best, most := list{}, 0
			for _, o := range was {
				if n := shared(o.items, l.items); o.keys == l.keys && n > most {
					best, most = o, n
				}
			}
			if most < 3 || most*5 < len(best.items)*4 {
				continue
			}
			var add []string
			for x := range l.items {
				if !best.items[x] && at[l.where[x]] {
					add = append(add, x)
				}
			}
			if len(add) > 0 && len(add) <= 3 && !everyday(best.items) {
				sort.Strings(add)
				mine = append(mine, &grown{now: l, was: best, new: add})
			}
		}
	}
	if len(mine) == 0 {
		return
	}
	for _, p := range k.now.Paths() {
		if !product(p) {
			continue
		}
		s := k.now.Read(p)
		for _, m := range mine {
			n := 0
			for x := range m.was.items {
				if strings.Contains(s, x) {
					n++
				}
			}
			if n < 3 || n < len(m.was.items) {
				continue
			}
			for _, o := range listsIn(k.open(p)) {
				if o.file == m.now.file && o.line == m.now.line || o.keys && m.now.keys {
					continue // objects with the same few fields are everywhere
				}
				if shared(o.items, m.was.items) != len(m.was.items) || len(o.items) > len(m.was.items)+len(m.was.items)/4 {
					continue // not the same list
				}
				if shared(o.items, set(m.new)) < len(m.new) {
					m.others = append(m.others, fmt.Sprintf("%s:%d", o.file, o.line))
				}
			}
		}
	}
	said := map[string]bool{}
	for _, m := range mine {
		key := strings.Join(m.new, " ") + strings.Join(m.others, " ")
		if len(m.others) == 0 || said[key] {
			continue
		}
		said[key] = true
		what := "`" + strings.Join(m.new, "`, `") + "`"
		title := what + " was added here, and not to the list at " + m.others[0] + ", which had the same " + fmt.Sprint(len(m.was.items)) + " entries"
		detail := "They were kept alike until this change."
		if len(m.others) > 1 {
			title = what + " was added here, and not to " + fmt.Sprint(len(m.others)) + " other lists that had the same " + fmt.Sprint(len(m.was.items)) + " entries"
			detail = "They were kept alike until this change: " + strings.Join(m.others[:min(6, len(m.others))], ", ") + "."
		}
		k.say("half-added", model.Warn, m.now.file, m.now.where[m.new[0]], title, detail, "Add it there too, or make one list out of the other.")
	}
}

func set(xs []string) map[string]bool {
	out := map[string]bool{}
	for _, x := range xs {
		out[x] = true
	}
	return out
}

// everyday says whether a list holds only words that many unrelated lists do.
func everyday(items map[string]bool) bool {
	for x := range items {
		if !regexp.MustCompile(`(?i)^(debug|info|warn(ing)?|error|fatal|trace|log|verbose|silent|get|post|put|patch|delete|head|options|xs|sm|md|lg|xl|2xl|small|medium|large|top|left|right|bottom|center|middle|start|end|none|auto|true|false|yes|no|mon\w*|tue\w*|wed\w*|thu\w*|fri\w*|sat\w*|sun\w*|js|ts|jsx|tsx|mjs|cjs|json|css|html|png|jpe?g|gif|svg|webp|id|name|type|title|description|url|value|label|key|date|createdAt|updatedAt|low|high|critical|pending|success|failed|loading|idle|open|closed)$`).MatchString(x) {
			return false
		}
	}
	return true
}

// ---- The same value, kept in two places ----

var constant = regexp.MustCompile(`(?:^|[\s,{(])(?:export\s+)?(?:const|let|var|final|static|readonly|ARG|ENV)?\s*([A-Za-z_][\w.-]{4,})\s*(?::\s*[\w<>\[\]]+\s*)?[:=]\s*("[^"$]{3,}"|'[^'$]{3,}'|-?\d[\d_.]{1,})\s*[;,]?\s*(?:(?://|#).*)?$`)

// pairs finds a value that changes in one place and is still the old one,
// under the same name, in another.
func (k *look) pairs() {
	for _, c := range k.every {
		if c.Old == "" || unread.MatchString(c.Path) || made.MatchString(c.Path) || tests.MatchString(c.Path) || path.Base(c.Path) == "package.json" {
			continue
		}
		was := map[string]string{}
		for _, l := range c.Removed {
			if m := constant.FindStringSubmatch(l.Text); m != nil {
				was[m[1]] = strings.Trim(m[2], `"'`)
			}
		}
		for _, l := range c.Added {
			m := constant.FindStringSubmatch(l.Text)
			if m == nil || was[m[1]] == "" || was[m[1]] == strings.Trim(m[2], `"'`) || common(m[1]) {
				continue
			}
			type place struct {
				file string
				line int
				held string
			}
			var left []place
			for _, p := range k.now.Paths() {
				if p == c.Path || unread.MatchString(p) || made.MatchString(p) || tests.MatchString(p) || path.Base(p) == "package.json" || strings.HasSuffix(p, ".md") || !strings.Contains(k.now.Read(p), m[1]) {
					continue
				}
				for i, t := range strings.Split(k.now.Read(p), "\n") {
					if o := constant.FindStringSubmatch(t); o != nil && o[1] == m[1] && strings.Trim(o[2], `"'`) == was[m[1]] {
						left = append(left, place{p, i + 1, o[2]})
					}
				}
			}
			if len(left) > 2 {
				continue // a name that everything uses for itself
			}
			for _, p := range left {
				k.say("half-changed", model.Warn, p.file, p.line, "`"+m[1]+"` is still "+p.held+" here, and "+strings.TrimSpace(m[2])+" at "+c.Path, "Both were "+was[m[1]]+" until this change.", "Change it here too, or keep it in one place.")
			}
		}
	}
}

// common says whether a name is one that many unrelated things have.
func common(n string) bool {
	return regexp.MustCompile(`(?i)^(version|width|height|title|label|description|class(name)?|style|color|colour|value|index|count|limit|timeout|delay|duration|default|padding|margin|radius|opacity|border|background|display|position|font[\w-]*|line[\w-]*|[\w-]*(size|width|height|color|gap|index|top|left|right|bottom))$`).MatchString(n) || strings.ToLower(n) == n && !strings.Contains(n, "_") || strings.Contains(n, "-")
}

// ---- Calls to a door that is not there ----

var (
	fetches  = regexp.MustCompile("\\bfetch\\(\\s*(?:'(/api/[^'\\n]*)'|\"(/api/[^\"\\n]*)\"|`(/api/[^`\\n]*)`)")
	hasVerb  = regexp.MustCompile(`method\s*:\s*['"](\w+)['"]`)
	redirect = regexp.MustCompile(`\brewrites\b|\bproxy\b|handleFetch`)
)

type address struct {
	parts []string
	file  string
}

// answers lists the addresses an app answers, by the folder of the app.
func (k *look) answers() map[string][]address {
	out := map[string][]address{}
	for _, p := range k.now.Paths() {
		if !route.MatchString(p) || tests.MatchString(p) || strings.Contains(path.Base(p), "page.server") || strings.Contains(path.Base(p), "layout.server") {
			continue
		}
		app := k.app(p)
		rest := strings.TrimPrefix("/"+p, "/"+strings.TrimPrefix(app, "/"))
		for _, x := range []string{"src/routes/", "src/app/", "src/pages/", "app/", "pages/"} {
			if strings.HasPrefix(rest, x) {
				rest = rest[len(x):]
				break
			}
		}
		rest = regexp.MustCompile(`/?(\+server|route|index)\.[jt]sx?$|\.[jt]sx?$`).ReplaceAllString(rest, "")
		var parts []string
		for _, x := range strings.Split(rest, "/") {
			if x == "" || strings.HasPrefix(x, "(") || strings.HasPrefix(x, "@") {
				continue
			}
			parts = append(parts, x)
		}
		out[app] = append(out[app], address{parts, p})
	}
	return out
}

func fits(want, have []string) bool {
	for i, h := range have {
		if strings.HasPrefix(h, "[...") || strings.HasPrefix(h, "[[") {
			return true
		}
		if i >= len(want) {
			return false
		}
		if !strings.Contains(h, "[") && want[i] != "*" && want[i] != h {
			return false
		}
	}
	return len(want) == len(have)
}

func (k *look) calls() {
	var have map[string][]address
	for _, c := range k.changes {
		if !script.MatchString(c.Path) {
			continue
		}
		g, at := k.open(c.Path), newLines(c).at
		for _, m := range fetches.FindAllStringSubmatchIndex(g.code, -1) {
			n := lineAt(g.code, m[0])
			if !at[n] {
				continue
			}
			to := ""
			for i := 2; i < 8; i += 2 {
				if m[i] >= 0 {
					to = g.code[m[i]:m[i+1]]
				}
			}
			to = regexp.MustCompile(`\$\{[^}]*\}`).ReplaceAllString(to, "*")
			to = strings.TrimSuffix(regexp.MustCompile(`[?#].*`).ReplaceAllString(to, ""), "/")
			var want []string
			for _, x := range strings.Split(strings.Trim(to, "/"), "/") {
				if strings.Contains(x, "*") {
					x = "*"
				}
				want = append(want, x)
			}
			if have == nil {
				have = k.answers()
			}
			root := ""
			for app := range have {
				if strings.HasPrefix("/"+c.Path, "/"+strings.TrimPrefix(app, "/")) && len(app) > len(root) {
					root = app
				}
			}
			if root == "" || want[len(want)-1] == "*" && strings.HasSuffix(to, "**") {
				continue // code shared by several apps, or an address made elsewhere
			}
			var hits []string
			for _, h := range have[root] {
				if fits(want, h.parts) {
					hits = append(hits, h.file)
				}
			}
			if len(hits) == 0 {
				if k.forwards(root) {
					continue
				}
				k.say("no-such-door", model.Warn, c.Path, n, "Nothing here answers `"+to+"`", "This app has "+plural(len(have[root]), "address")+" of its own, and that is not one of them.", "Check the spelling, or add what should answer it.")
				continue
			}
			verb := "GET"
			if e := closing(g.bones, m[0]+strings.IndexByte(g.bones[m[0]:], '(')); e > 0 {
				if v := hasVerb.FindStringSubmatch(g.code[m[0]:e]); v != nil {
					verb = strings.ToUpper(v[1])
				} else if strings.Contains(g.code[m[0]:e], "method") || strings.Count(g.bones[m[0]:e], ",") > 0 && !strings.Contains(g.bones[m[0]:e], "{") {
					continue // it is decided elsewhere
				}
			}
			var names []string
			answered := false
			for _, hit := range hits {
				had := len(names)
				for _, d := range k.routes(k.open(hit)) {
					names = append(names, d.name)
					answered = answered || d.name == verb || d.name == "fallback" || d.name == ""
				}
				answered = answered || len(names) == had || regexp.MustCompile(`\bexport\s*(\{|\*|const\s*\{)`).MatchString(k.open(hit).bones)
			}
			if answered {
				continue
			}
			hit := hits[0]
			k.say("no-such-door", model.Warn, c.Path, n, "Sends "+verb+" to `"+to+"`, which only answers "+strings.Join(names, " and "), "See "+hit+".", "Use a method it answers, or add this one there.")
		}
	}
}

// forwards says whether an app passes some addresses on to another server.
func (k *look) forwards(app string) bool {
	for _, p := range k.now.Paths() {
		if strings.HasPrefix("/"+p, "/"+strings.TrimPrefix(app, "/")) && regexp.MustCompile(`(^|/)((vite|next|nuxt)\.config\.\w+|hooks(\.server|\.client)?\.[jt]s|vercel\.json|netlify\.toml|_redirects|middleware\.[jt]s)$`).MatchString(p) && redirect.MatchString(k.now.Read(p)) {
			return true
		}
	}
	return false
}
