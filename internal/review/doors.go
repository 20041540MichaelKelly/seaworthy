// SPDX-License-Identifier: MIT

package review

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/20041540MichaelKelly/seaworthy/internal/gitx"
	"github.com/20041540MichaelKelly/seaworthy/internal/model"
)

// ---- Who may call it ----
//
// A door is a place where a request from outside comes in. When most of an
// app's doors ask who is calling and a new one does not, that is either meant,
// and worth a comment, or it is how private data ends up in the open.

type door struct {
	name  string // GET, an action, or a method and path
	file  string
	line  int
	write bool
	asks  []string // what it calls to find out who is calling
	open  bool     // it says that anyone may
	had   bool     // it was there before this change
}

var (
	route    = regexp.MustCompile(`(^|/)\+(page\.|layout\.)?server\.[jt]s$|(^|/)app/(.*/)?route\.[jt]sx?$|(^|/)pages/api/.*\.[jt]sx?$`)
	handler  = regexp.MustCompile(`(?m)^export[ \t]+(?:const|let|async[ \t]+function|function)[ \t]+(GET|POST|PUT|PATCH|DELETE|actions|fallback)\b|^export[ \t]+default\b`)
	topLevel = regexp.MustCompile(`(?m)^(?:export|const|let|var|function|async[ \t]+function|class|type|interface|enum|abstract|declare)[ \t]`)
	asking   = regexp.MustCompile(`(?i)\b\w*(?:require|ensure|assert|check|verify|validate|authori[sz]e|authenticate|must|guard|restrict|protect)\w*?(?:auth|user|session|educator|admin|role|permission|owner|member|login|logged|signature|signed|access|actor|caller|identity|principal|jwt|token|key|secret|hmac|webhook|cron|staff|teacher|tenant|scope)\w*\s*[(<]` +
		`|\b\w*(?:get|load|resolve|read|find|fetch|current|with|use)_?(?:current|auth\w*|session|server|verified|signed\w*|request|logged_?in)?_?(?:user|session|auth|token|caller|actor|identity|principal|claims|viewer)(?:OrThrow|OrFail|FromRequest|FromEvent|FromCookies?|FromHeaders?)?\s*[(<]` +
		`|\b(?:is|has)_?(?:auth|admin|owner|member|allowed|logged|signed|educator|staff|role|permission|access|scope|valid\w*token|valid\w*signature|valid\w*session)\w*\s*[(<]` +
		`|\b(?:auth|can|authori[sz]e|authenticate|protect|sessionUser|currentUser|timingSafeEqual)\s*\(` +
		`|\b(?:locals|req|request|ctx|context|event|c\.var|g)\s*[.?]+\s*(?:locals\s*[.?]+\s*)?(?:user|session|auth|actor|identity|principal)\b` +
		`|['"](?:authorization|x-api-key|x-[\w-]*signature[\w-]*|x-[\w-]*secret[\w-]*|stripe-signature)['"]` +
		`|\bDepends\(\s*[\w.]*(?:user|auth|session|admin|token|login|permission|role|current|key|secret|verify|require|guard)\w*|\bSecurity\(|\bcurrent_user\b|\bCurrentUser\b|@\w*(?:login_required|jwt|permission|roles?_|admin_|auth)\w*`)
	// These handle who is signed in without asking who is.
	tidying = regexp.MustCompile(`(?i)^_*(in_?valid|clear|reset|delete|remove|create|make|build|new|set|store|save|update|log|format|refresh|revoke|sign_?out|encode|mint|issue)`)
	handed  = regexp.MustCompile(`(?i)\b(\w*(?:require|ensure|check|verify|validate|authori[sz]e|authenticate|guard|protect|restrict|is|has)\w*?(?:auth|user|session|admin|role|permission|owner|member|login|logged|signed|access|jwt|token|api_?key|staff|scope)\w*|auth|authenticate|authori[sz]e|protect|jwt\w*|authMiddleware|passport\.authenticate\([^)]*\))\s*[,)\]]`)
	anyone  = regexp.MustCompile(`(?i)(^|[/._+()\[\]-])(login|log-in|signin|sign-in|signup|sign-up|register|auth|oauth|callback|logout|signout|health\w*|ready\w*|live(ness|z)|ping|status|metrics|version|robots|sitemap|feed|rss|csp\w*|manifest|og|opengraph\w*|public|webhooks?|docs|swagger|openapi|favicon|assets|static|leads?|subscribe\w*|newsletter|contact|waitlist|feedback|track\w*|beacon|analytics|collect|vitals|demo)([/._+()\[\]-]|$)`)
	meant   = regexp.MustCompile(`(?i)\b(public(ly)?|anonymous(ly)?|unauthenticated|anyone|everyone|no (auth\w*|sign[- ]?in|log[- ]?in|session|account)|without (auth\w*|sign\w*|log\w*|a session|an account)|open (to (all|any\w*|every\w*)|by design|on purpose)|(needs?|requires?|asks? for) no\b|(does|do) ?n[o']t (need|require|ask))`)
	fnName  = regexp.MustCompile(`\b([A-Za-z_$][\w$]*)\s*\(`)
	verbs   = map[string]bool{"POST": true, "PUT": true, "PATCH": true, "DELETE": true, "post": true, "put": true, "patch": true, "delete": true}
	served  = regexp.MustCompile(`(?i)\b(\w*(?:app|router|server|api|fastify|routes?)\w*)\s*\.\s*(get|post|put|patch|delete)\s*\(`)
	server  = regexp.MustCompile(`from\s*['"](express|hono|fastify|polka|elysia|itty-router|koa-router|@koa/router|@hono/[\w-]+)['"]|require\(\s*['"](express|hono|fastify|polka|koa-router|@koa/router)['"]\s*\)|:\s*(FastifyInstance|Express|Router|Hono)\b`)
	wayIn   = regexp.MustCompile(`(^|/)(hooks\.server|hooks|middleware|proxy)\.[jt]s$|(^|/)(app|main|server|index)\.([cm]?[jt]s|py)$`)
	pyDoor  = regexp.MustCompile(`(?m)^[ \t]*@(\w+)\.(get|post|put|patch|delete|route|api_route)\(`)
)

// doorsOf lists the doors in one file.
func (k *look) doorsOf(g *page) []door {
	switch {
	case tests.MatchString(g.path) || made.MatchString(g.path):
	case route.MatchString(g.path):
		return k.routes(g)
	case script.MatchString(g.path) && strings.HasPrefix(strings.TrimLeft(g.code, " \t\n;"), "'use server'") || script.MatchString(g.path) && strings.HasPrefix(strings.TrimLeft(g.code, " \t\n;"), `"use server"`):
		var out []door
		for _, f := range g.functions() {
			if f.async && strings.HasPrefix(strings.TrimSpace(f.body), "export") {
				out = append(out, k.door(g, f.name, f.line, true, f.body))
			}
		}
		return out
	case path.Ext(g.path) == ".py" && strings.Contains(g.text, "@"):
		return k.pyDoors(g)
	case script.MatchString(g.path) && server.MatchString(g.code):
		return k.served(g)
	}
	return nil
}

func (k *look) routes(g *page) []door {
	var out []door
	tops := topLevel.FindAllStringIndex(g.bones, -1)
	for _, m := range handler.FindAllStringSubmatchIndex(g.bones, -1) {
		name, to := "", len(g.code)
		if m[2] >= 0 {
			name = g.bones[m[2]:m[3]]
		} else if !strings.Contains("/"+g.path, "/pages/api/") {
			continue
		}
		for _, t := range tops {
			if t[0] > m[0] {
				to = t[0]
				break
			}
		}
		if name != "actions" {
			out = append(out, k.door(g, name, lineAt(g.code, m[0]), name != "GET" && name != "", g.code[m[0]:to]))
			continue
		}
		o := strings.IndexByte(g.bones[m[0]:to], '{')
		if o < 0 {
			continue
		}
		at, e := m[0]+o+1, closing(g.bones, m[0]+o)
		for d, i := 0, at; i <= e && e > 0; i++ {
			switch g.bones[i] {
			case '{', '(', '[':
				d++
			case '}', ')', ']':
				d--
			}
			if i == e || d == 0 && g.bones[i] == ',' {
				part := g.code[at:i]
				if w := regexp.MustCompile(`^\s*(?:async\s+)?['"]?([\w$]+)`).FindStringSubmatchIndex(part); w != nil {
					out = append(out, k.door(g, part[w[2]:w[3]], lineAt(g.code, at+w[2]), true, part))
				}
				at = i + 1
			}
		}
	}
	return out
}

func (k *look) served(g *page) []door {
	var out []door
	all := regexp.MustCompile(`(?i)\b\w*(?:app|router|server|api|fastify|routes?)\w*\s*\.\s*(?:use|addHook|register)\s*\([^\n]*`).FindAllString(g.code, -1)
	for _, m := range served.FindAllStringSubmatchIndex(g.bones, -1) {
		e := closing(g.bones, m[1]-1)
		if e < 0 {
			continue
		}
		args := g.code[m[1]:e]
		p := regexp.MustCompile("^\\s*['\"`](/[^'\"`]*)").FindStringSubmatch(args)
		if p == nil {
			continue
		}
		verb := g.bones[m[4]:m[5]]
		d := k.door(g, strings.ToUpper(verb)+" "+p[1], lineAt(g.code, m[0]), verbs[strings.ToLower(verb)], args)
		d.open = d.open || p[1] == "/" || anyone.MatchString(p[1])
		for _, u := range append(all, args) { // what stands in front of it is handed over by name
			d.asks = append(d.asks, asksIn(u)...)
			for _, h := range handed.FindAllStringSubmatch(u, -1) {
				d.asks = append(d.asks, h[1])
			}
		}
		out = append(out, d)
	}
	return out
}

func (k *look) pyDoors(g *page) []door {
	var out []door
	shared := regexp.MustCompile(`(?s)\bAPIRouter\((.*?)\n?\)`).FindAllString(g.code, -1)
	lines := strings.Split(g.code, "\n")
	for _, f := range g.functions() {
		top, deco := f.line-2, "" // the line above the function
		for top >= 0 && strings.TrimSpace(lines[top]) != "" && !regexp.MustCompile(`^\s*(async\s+)?(def|class|return)\b`).MatchString(lines[top]) {
			deco = lines[top] + "\n" + deco
			top--
		}
		m := pyDoor.FindStringSubmatch(deco)
		if m == nil {
			continue
		}
		write := verbs[m[2]] || regexp.MustCompile(`methods\s*=\s*[\[(][^\])]*['"](POST|PUT|PATCH|DELETE)`).MatchString(deco)
		d := k.door(g, f.name, f.line, write, deco+f.body)
		at := regexp.MustCompile(`\(\s*['"]([^'"]*)['"]`).FindStringSubmatch(deco)
		d.open = d.open || anyone.MatchString(f.name) || at != nil && (at[1] == "" || at[1] == "/" || strings.Contains(at[1], ":path}") || anyone.MatchString(at[1]))
		for _, s := range shared {
			d.asks = append(d.asks, asksIn(s)...)
		}
		out = append(out, d)
	}
	return out
}

func asksIn(s string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range asking.FindAllString(s, -1) {
		x = strings.Trim(strings.TrimRight(x, " \t\n(<"), `'"`)
		if strings.Contains(x, "(") {
			x += ")"
		}
		if !seen[x] && !tidying.MatchString(x) {
			seen[x] = true
			out = append(out, x)
		}
	}
	sort.Strings(out)
	return out
}

// looksUp is what a door does that can give somebody's data away. One that only
// gives out what is written in the code has nothing to guard.
var looksUp = regexp.MustCompile(`(?i)\bawait\b|\.\s*(?:query|execute|exec|prepare|raw|find\w*|select|from|get\w*|all|first|one|fetch\w*|aggregate|count|scan|read\w*|load\w*|then|\$\w+)\s*[(<]|\((?:[^()]*\b)?(?:db|session|conn|client|store|repo)\b|\b(?:open|read\w+|load\w+|fetch\w*|get[A-Z_]\w*|find\w+|query\w*)\s*\(`)

// door works out whether one asks, following it into functions of its own file.
func (k *look) door(g *page, name string, line int, write bool, body string) door {
	d := door{name: name, file: g.path, line: line, write: write}
	all := body + k.reach(g, body, 0, map[string]bool{})
	d.asks = asksIn(all)
	if len(d.asks) == 0 {
		d.asks = k.asksFor(g, all, 0)
	}
	// Its own comment, or one inside it, may say that this is on purpose.
	from, to := max(line-1, 0), min(line+strings.Count(body, "\n"), len(g.lines))
	for from > 0 && (strings.HasPrefix(strings.TrimSpace(g.lines[from-1]), "*") || strings.HasPrefix(strings.TrimSpace(g.lines[from-1]), "/") || strings.HasPrefix(strings.TrimSpace(g.lines[from-1]), "#")) {
		from--
	}
	d.open = !write && !looksUp.MatchString(regexp.MustCompile(`(?m)^\s*@.*$|^\s*\w+\s*\.\s*(get|all|use)\s*\(`).ReplaceAllString(all, "")) || anyone.MatchString(g.path) || meant.MatchString(g.comments(from, to)) || meant.MatchString(g.comments(0, 30))
	return d
}

// asksFor looks for the question in what a door calls from other files.
func (k *look) asksFor(g *page, body string, deep int) []string {
	seen := map[string]bool{}
	for _, m := range fnName.FindAllStringSubmatch(body, -1) {
		if seen[m[1]] || g.function(m[1]) != nil {
			continue
		}
		seen[m[1]] = true
		from, f := k.calleeIn(g, m[1])
		if f == nil || from.path == g.path {
			continue
		}
		all := f.body + k.reach(from, f.body, 1, map[string]bool{m[1]: true})
		if len(asksIn(all)) > 0 || deep < 1 && len(k.asksFor(from, all, deep+1)) > 0 {
			return []string{m[1]}
		}
	}
	return nil
}

// reach is the text of the functions in the same file that a body calls.
func (k *look) reach(g *page, body string, deep int, seen map[string]bool) string {
	if deep > 2 {
		return ""
	}
	s := ""
	for _, m := range fnName.FindAllStringSubmatch(body, -1) {
		if seen[m[1]] {
			continue
		}
		seen[m[1]] = true
		if f := g.function(m[1]); f != nil {
			s += "\n" + f.body + k.reach(g, f.body, deep+1, seen)
		}
	}
	return s
}

// app is the program a door belongs to: what it is compared with.
func (k *look) app(p string) string {
	for _, x := range []string{"/src/routes/", "/src/app/", "/src/pages/", "/app/", "/pages/"} {
		if i := strings.Index("/"+p, x); i >= 0 && route.MatchString(p) {
			return strings.Trim(("/" + p)[:i], "/") + "/"
		}
	}
	if h := home(k.now, p); h != "." {
		return h + "/"
	}
	return "/"
}

func (d door) says() string {
	if d.name == "" {
		return "This"
	}
	return d.name
}

// norm says how many of an app's doors ask, and how. One that says anyone may
// use it is left out, and so is the one that is being judged.
func norm(all []door, write bool, not door) (yes, kin int, how map[string]int) {
	how = map[string]int{}
	for _, d := range all {
		if d.write != write || d.file == not.file && d.name == not.name || d.open && len(d.asks) == 0 {
			continue
		}
		if kin++; len(d.asks) > 0 {
			yes++
			for _, a := range d.asks {
				how[a]++
			}
		}
	}
	return
}

// usual says whether asking is what an app does.
func usual(yes, kin int) bool { return yes >= 3 && yes*4 >= kin*3 }

// doors compares each door this change opens with the others of the same app.
func (k *look) doors() {
	was := map[string]door{} // by file and name
	var mine []door
	changed, apps := map[string]bool{}, map[string]bool{}
	guard := false // a file that every request goes through asks now
	for _, c := range k.every {
		if !source.MatchString(c.Path) || made.MatchString(c.Path) || tests.MatchString(c.Path) {
			continue
		}
		changed[c.Path] = true
		guard = guard || wayIn.MatchString(c.Path) && len(asksIn(k.open(c.Path).code)) > len(asksIn(k.before(c).code))
		for _, d := range k.doorsOf(k.before(c)) {
			d.file = c.Path
			was[c.Path+"\x00"+d.name] = d
			apps[k.app(c.Path)] = true
		}
		for _, d := range k.doorsOf(k.open(c.Path)) {
			mine = append(mine, d)
			apps[k.app(c.Path)] = true
		}
	}
	for _, d := range mine {
		if o, had := was[d.file+"\x00"+d.name]; had && len(o.asks) > 0 && len(d.asks) == 0 && !d.open && !guard {
			k.say("stopped-asking", model.Warn, d.file, d.line, d.says()+" no longer asks who is calling",
				"It used "+strings.Join(o.asks, ", ")+" before this change, and nothing takes its place.", "Put the check back, or say in a comment why anyone may call it now.")
		}
	}
	for _, app := range sorted(apps) {
		all := k.family(app)
		var old []door // the same doors before this change
		for _, d := range all {
			if !changed[d.file] {
				old = append(old, d)
			}
		}
		for _, d := range was {
			if k.app(d.file) == app {
				old = append(old, d)
			}
		}
		var lax []door
		for _, write := range []bool{true, false} {
			yes, kin, _ := norm(old, write, door{})
			began := !usual(yes, kin) // if asking is usual now, this change made it so
			for _, d := range all {
				_, had := was[d.file+"\x00"+d.name]
				had = had || !changed[d.file]
				if d.write != write || len(d.asks) > 0 || d.open || had && !began {
					continue
				}
				if yes, kin, _ := norm(all, write, d); usual(yes, kin) {
					d.had = had
					lax = append(lax, d)
				}
			}
		}
		k.unguarded(all, lax)
	}
}

// unguarded says which doors do not ask: once for each file, and once for all
// of them when they are in many files.
func (k *look) unguarded(all, lax []door) {
	in := map[string][]door{}
	for _, d := range lax {
		in[d.file] = append(in[d.file], d)
	}
	files := make([]string, 0, len(in))
	for f := range in {
		files = append(files, f)
	}
	sort.Strings(files)
	const fix = "Ask the same way, or say in a comment that anyone may call it."
	if len(files) > 3 {
		var where []string
		for _, f := range files {
			for _, d := range in[f] {
				where = append(where, fmt.Sprintf("%s:%d", d.file, d.line))
			}
		}
		k.say("open-door", model.Warn, in[files[0]][0].file, in[files[0]][0].line, fmt.Sprintf("%d ways in do not ask who is calling", len(lax)), "They are "+some(where, 12)+". "+share(all), fix)
		return
	}
	for _, f := range files {
		ds := in[f]
		sort.Slice(ds, func(i, j int) bool { return ds[i].line < ds[j].line })
		still := ""
		if ds[0].had {
			still = "still "
		}
		if d := ds[0]; len(ds) == 1 {
			yes, kin, how := norm(all, d.write, d)
			k.say("open-door", model.Warn, d.file, d.line, d.says()+" "+still+"does not ask who is calling", asked(d, yes, kin, how), fix)
			continue
		}
		var names []string
		for _, d := range ds {
			names = append(names, d.says())
		}
		k.say("open-door", model.Warn, f, ds[0].line, fmt.Sprintf("%d ways in here %sdo not ask who is calling", len(ds), still), "They are "+some(names, 6)+". "+share(all), fix)
	}
}

// share says how many of an app's doors ask, reading and writing together.
func share(all []door) string {
	r, rs, how := norm(all, false, door{})
	w, ws, more := norm(all, true, door{})
	for x, n := range more {
		how[x] += n
	}
	return fmt.Sprintf("%d of the %d ways into this app do, with %s.", r+w, rs+ws, strings.Join(most(how, 2), " or "))
}

// some lists the first few.
func some(all []string, top int) string {
	switch n := len(all); {
	case n > top:
		return strings.Join(all[:top], ", ") + fmt.Sprintf(" and %d more", n-top)
	case n > 1:
		return strings.Join(all[:n-1], ", ") + " and " + all[n-1]
	}
	return strings.Join(all, "")
}

func asked(d door, yes, kin int, how map[string]int) string {
	does := "read"
	if d.write {
		does = "write"
	}
	return fmt.Sprintf("%d of the other %d here that %s do, with %s.", yes, kin, does, strings.Join(most(how, 2), " or "))
}

func sorted(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for x := range m {
		out = append(out, x)
	}
	sort.Strings(out)
	return out
}

// family is every door of an app.
func (k *look) family(app string) []door {
	if k.kin == nil {
		k.kin = map[string][]door{}
	}
	if d, ok := k.kin[app]; ok {
		return d
	}
	var out []door
	for _, p := range k.now.Paths() {
		if !strings.HasPrefix("/"+p, "/"+strings.TrimPrefix(app, "/")) || !source.MatchString(p) || made.MatchString(p) || tests.MatchString(p) || k.app(p) != app {
			continue
		}
		out = append(out, k.doorsOf(k.open(p))...)
	}
	k.kin[app] = out
	return out
}

// most lists the commonest names first.
func most(n map[string]int, top int) []string {
	var out []string
	for x := range n {
		out = append(out, x)
	}
	sort.Slice(out, func(i, j int) bool {
		if n[out[i]] != n[out[j]] {
			return n[out[i]] > n[out[j]]
		}
		return out[i] < out[j]
	})
	return out[:min(top, len(out))]
}

// Doors lists every door of a commit that does not ask who is calling while
// most of its app's do. It is what a daily look over a whole branch uses.
func Doors(repo gitx.Repo, sha string) ([]model.Finding, error) {
	r, err := repo.Reader()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	t, err := r.Tree(sha)
	if err != nil {
		return nil, err
	}
	k := &look{was: t, now: t, pages: map[string]*page{}}
	apps := map[string]bool{}
	for _, p := range t.Paths() {
		if route.MatchString(p) && product(p) {
			apps[k.app(p)] = true
		}
	}
	for _, app := range sorted(apps) {
		all := k.family(app)
		for _, d := range all {
			if yes, kin, how := norm(all, d.write, d); len(d.asks) == 0 && !d.open && usual(yes, kin) {
				k.say("open-door", model.Warn, d.file, d.line, d.says()+" does not ask who is calling", asked(d, yes, kin, how),
					"Ask the same way, or say in a comment that anyone may call it.")
			}
		}
	}
	return k.out, nil
}
