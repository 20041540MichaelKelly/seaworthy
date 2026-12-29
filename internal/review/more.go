// SPDX-License-Identifier: MIT

package review

import (
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/20041540MichaelKelly/seaworthy/internal/gitx"
	"github.com/20041540MichaelKelly/seaworthy/internal/model"
)

// ---- Lines that do less than they seem to ----

var slips = []struct {
	rule, title string
	re, unless  *regexp.Regexp
	why, fix    string
}{
	{"first-only", "Replaces only the first one", regexp.MustCompile(`\.replace\(\s*(?:"(?:\\[rnt]|['<>&]|\\")"|'(?:\\[rnt]|["<>&]|\\')')\s*,`), nil,
		"Given text instead of a pattern, replace stops after one.", "Use replaceAll, if they should all go."},
	{"half-escaped", "Escapes a quote, but not the backslash it escapes it with", regexp.MustCompile("\\.replace(?:All)?\\(\\s*(?:/\\\\?[\"'`]/g|\"['`]\"|'[\"`]')\\s*,\\s*[\"'`]\\\\\\\\(?:\\\\?[\"'`]|\\$&)"), regexp.MustCompile(`/\\\\/g|\[[^\]]*\\\\`),
		"Text that ends in a backslash undoes it.", "Escape backslashes first."},
	{"zero-is-missing", "Treats 0 as if nothing had been given", regexp.MustCompile(`\.filter\(\s*\(?(\w+)\)?\s*=>\s*!?\s*\w+(?:\??\.\w+)*\??\.(?:order|index|idx|position|rank|priority|row|col|column|offset|lat|lng|latitude|longitude|start)\s*\)|\b(?:order|index|idx|position|rank|opacity|volume|latitude|longitude|temperature)\s*\|\|\s*(?:[1-9]|0?\.\d|-1)`), nil,
		"0 is a fair answer here, and it counts as no answer.", "Compare with undefined or null, or use ??."},
	{"empty-is-true", "An empty list passes this test, and then has no first one", regexp.MustCompile(`\b(\w+)\s*\?\s*(\w+)\[0\]\s*\.`), nil,
		"A list with nothing in it still counts as true.", "Check its length, or write ?.[0]?."},
	{"no-next", "For the last one there is no next one, so this is never true", regexp.MustCompile(`(?:<=?|>=?)\s*[^&|;]*\[\s*\w+\s*\+\s*1\s*\]\?\.|\[\s*\w+\s*\+\s*1\s*\]\?\.[^&|;]*(?:[^=]>=?|<=?)\s`), regexp.MustCompile(`\?\?|\|\||=>\s*$`),
		"A comparison with nothing is always false.", "Say what should happen at the end of the list."},
	{"made-up", "Makes a number up", regexp.MustCompile(`(?i)\b\w*(?:count|total|amount|score|days|hours|price|cost|views|likes|revenue|stock|rating|progress|percent|temperature|balance|users|visitors|sales|growth|usage|latency|uptime|confidence|accuracy)\w*\s*[:=][^=;\n]*\bMath\.random\(`), nil,
		"Whoever reads it will take it for a fact.", "Show the real one, or nothing until there is one."},
	{"bare-commas", "Writes values between commas as they are", regexp.MustCompile(`\.join\(\s*["'],["']\s*\)[^;]{0,60}\.join\(\s*["'` + "`" + `]\\r?\\?n?["'` + "`" + `]\s*\)`), regexp.MustCompile(`(?i)quote|esc\w*\b|replace|JSON\.stringify|csv\w*\b.*\(|cell\w*\)|"\$\{`),
		"A value with a comma, a quote or a new line in it moves every column after it.", "Put quotes round each value, and double any quote inside it."},
}

func (k *look) slips() {
	for _, c := range k.changes {
		if !script.MatchString(c.Path) || tool.MatchString(c.Path) {
			continue
		}
		g, at := k.open(c.Path), newLines(c).at
		code := strings.Split(g.code, "\n")
		for _, l := range c.Added {
			if !at[l.N] || l.N > len(code) || len(l.Text) > 1000 {
				continue
			}
			t := code[l.N-1]
			chain := t // with what was replaced on the lines before
			for i := l.N - 1; i > 0 && i > l.N-5 && strings.HasPrefix(strings.TrimSpace(code[i]), "."); i-- {
				chain = code[i-1] + chain
			}
			for _, s := range slips {
				m := s.re.FindStringSubmatch(t)
				if m == nil || s.rule == "bare-commas" && !regexp.MustCompile(`(?i)csv|rows|header|column|export`).MatchString(t) || s.unless != nil && s.unless.MatchString(chain) || g.explained(l.N) || s.rule == "empty-is-true" && (m[1] != m[2] || regexp.MustCompile(`\b`+regexp.QuoteMeta(m[1])+`\s*=\s*[^;\n]*\.(match|exec)\(`).MatchString(g.code)) {
					continue
				}
				k.also(s.rule, c.Path, l.N, s.title, clip(t, 90), s.why, s.fix)
			}
		}
	}
}

// ---- Texts that one language has and another does not ----

var (
	tongue = regexp.MustCompile(`^[a-z]{2,3}([-_][A-Za-z]{2,4})?$`)
	spoken = regexp.MustCompile(`^\s*["']?([\w$.:-]+)["']?\s*:\s*["'` + "`" + `]`)
)

func language(p string) (key, lang string) {
	parts := strings.Split(p, "/")
	name := parts[len(parts)-1]
	stem, ext, _ := strings.Cut(name, ".")
	if tongue.MatchString(stem) {
		return strings.Join(parts[:len(parts)-1], "/") + "/*." + ext, stem
	}
	if n := len(parts) - 2; n >= 0 && tongue.MatchString(parts[n]) && parts[n] != "src" && parts[n] != "lib" && parts[n] != "app" && parts[n] != "api" {
		return strings.Join(parts[:n], "/") + "/*/" + name, parts[n]
	}
	return "", ""
}

func texts(s string) map[string]bool {
	out := map[string]bool{}
	for _, l := range strings.Split(s, "\n") {
		if m := spoken.FindStringSubmatch(l); m != nil {
			out[m[1]] = true
		}
	}
	return out
}

func (k *look) languages() {
	type gap struct {
		file, text string
		line, most int
		in, lack   []string
	}
	gaps, order := map[string]*gap{}, []string{}
	for _, c := range k.every {
		key, lang := language(c.Path)
		if key == "" || c.Old == "" || tests.MatchString(c.Path) || made.MatchString(c.Path) || !regexp.MustCompile(`\.(json|[jt]s|mjs|ya?ml)$`).MatchString(c.Path) {
			continue
		}
		had, at := texts(k.was.Read(c.Old)), newLines(c).at
		if len(had) < 5 {
			continue
		}
		var add []string
		line := 0
		for _, l := range c.Added {
			if m := spoken.FindStringSubmatch(l.Text); m != nil && at[l.N] && !had[m[1]] {
				if add = append(add, m[1]); line == 0 {
					line = l.N
				}
			}
		}
		if len(add) == 0 {
			continue
		}
		lack, most := []string{}, 0
		for _, p := range k.now.Paths() {
			o, other := language(p)
			if o != key || p == c.Path {
				continue
			}
			has, both := texts(k.now.Read(p)), 0
			for x := range had {
				if has[x] {
					both++
				}
			}
			if both*10 < len(had)*8 {
				continue // it was behind already
			}
			n := 0
			for _, x := range add {
				if !has[x] {
					n++
				}
			}
			if n > 0 {
				lack, most = append(lack, other), max(most, n)
			}
		}
		if len(lack) == 0 {
			continue
		}
		id := key + " " + strings.Join(lack, " ")
		if gaps[id] == nil {
			order, gaps[id] = append(order, id), &gap{file: c.Path, line: line, text: add[0], lack: lack}
		}
		g := gaps[id]
		g.in, g.most = append(g.in, lang), max(g.most, most)
	}
	for _, id := range order { // once, however many languages do have it
		g := gaps[id]
		k.say("untranslated", model.Warn, g.file, g.line, plural(g.most, "new text")+" in "+some(g.in, 3)+", and not in "+some(g.lack, 6),
			"Such as `"+g.text+"`. The languages had the same texts until this change.", "Add it there too.")
	}
}

// ---- One package, two versions ----

var fromCDN = regexp.MustCompile(`(?:cdn\.jsdelivr\.net/npm|unpkg\.com|cdnjs\.cloudflare\.com/ajax/libs|esm\.sh)/((?:@[\w.-]+/)?[\w.-]+?)[@/]v?(\d+(?:\.\d+)*)`)

func (k *look) versions() {
	for _, c := range k.every {
		if path.Base(c.Path) != "package.json" || c.Old == "" {
			continue
		}
		read := func(s string) map[string]string {
			var j struct{ Dependencies, DevDependencies map[string]string }
			json.Unmarshal([]byte(s), &j)
			for n, v := range j.DevDependencies {
				if j.Dependencies == nil {
					j.Dependencies = map[string]string{}
				}
				j.Dependencies[n] = v
			}
			return j.Dependencies
		}
		was, now := read(k.was.Read(c.Old)), read(k.now.Read(c.Path))
		moved := map[string]string{}
		for n, v := range now {
			if o := was[n]; o != "" && short(o) != "" && short(v) != "" && short(o) != short(v) {
				moved[n] = v
			}
		}
		if len(moved) == 0 {
			continue
		}
		dir := path.Dir(c.Path)
		for _, p := range k.now.Paths() {
			if !inside(dir, p) || !regexp.MustCompile(`\.(html|svelte|vue|astro|[jt]sx?)$`).MatchString(p) || tests.MatchString(p) || made.MatchString(p) {
				continue
			}
			s := k.now.Read(p)
			if !strings.Contains(s, "cdn") && !strings.Contains(s, "unpkg") && !strings.Contains(s, "esm.sh") {
				continue
			}
			for i, l := range strings.Split(s, "\n") {
				for _, m := range fromCDN.FindAllStringSubmatch(l, -1) {
					if v := moved[m[1]]; v != "" && short(m[2]) == short(was[m[1]]) {
						k.say("two-versions", model.Warn, p, i+1, "Still loads "+m[1]+" "+m[2]+" here, and package.json has "+v+" now", "They were the same until this change.", "Move both, or load it from the package.")
					}
				}
			}
		}
	}
}

// short is a version without its last number: 1.2 of ^1.2.3.
func short(v string) string {
	m := regexp.MustCompile(`(\d+)(?:\.(\d+))?`).FindStringSubmatch(v)
	if m == nil {
		return ""
	}
	return m[1] + "." + m[2]
}

// ---- One of several put right ----

// halfway finds lines that are the same as one this change corrects, and were
// left as they are. Whatever was wrong with it is still wrong there.
func (k *look) halfway() {
	type fix struct {
		file, was, now string
		line           int
	}
	var fixes []fix
	for _, c := range k.changes {
		if c.Old == "" || tool.MatchString(c.Path) {
			continue
		}
		// A line and what took its place stand at the same spot in the two lists.
		gone, came := blocks(c.Removed), blocks(c.Added)
		shift := 0
		for _, g := range gone {
			for _, a := range came {
				if a[0].N != g[0].N+shift || len(a) != len(g) {
					continue
				}
				for i := range g {
					if w, n := clip(g[i].Text, 400), clip(a[i].Text, 400); edited(w, n) {
						fixes = append(fixes, fix{c.Path, w, n, a[i].N})
					}
				}
			}
			shift -= len(g)
			for _, a := range came {
				if a[0].N == g[0].N+shift+len(g) {
					shift += len(a)
				}
			}
		}
	}
	if len(fixes) == 0 || len(fixes) > 60 { // a sweep, or a new way of writing things
		return
	}
	for _, f := range fixes {
		var at []string
		for _, p := range k.now.Paths() {
			if !product(p) || tool.MatchString(p) || !strings.Contains(k.now.Read(p), strings.Fields(f.was)[0]) {
				continue
			}
			for i, l := range k.open(p).lines {
				if len(l) >= len(f.was) && clip(l, 400) == f.was {
					at = append(at, p+":"+fmt.Sprint(i+1))
				}
			}
		}
		if n := len(at); n > 0 && n <= 4 {
			k.say("half-fixed", model.Warn, f.file, f.line, "This line was changed here, and the same line is still at "+strings.Join(at, ", "), "It was: "+clip(f.was, 140), "Change it there too, if what was wrong here is wrong there.")
		}
	}
}

// blocks groups lines that follow each other.
func blocks(ls []gitx.Line) (out [][]gitx.Line) {
	for i, l := range ls {
		if i == 0 || l.N != ls[i-1].N+1 {
			out = append(out, nil)
		}
		out[len(out)-1] = append(out[len(out)-1], l)
	}
	return
}

var plain = regexp.MustCompile(`^(import|export \{|export \*|(export )?(default )?(async )?(function|class|interface|type|enum|def|func)\b|from|use|using|package|return;?$|[})\]]|<|//|\*|#|"|'|@|\.|\w+[,:]?$|[\w$]+: [\w$.'"]+,?$)`)

// edited says whether one line is a small correction of another, and one that
// means something by itself.
func edited(was, now string) bool {
	if was == now || len(was) < 28 || plain.MatchString(was) || !strings.ContainsAny(was, "(=<>&|") {
		return false
	}
	a, b := bits.FindAllString(was, -1), bits.FindAllString(now, -1)
	n := map[string]int{}
	for _, x := range a {
		n[x]++
	}
	both := 0
	for _, x := range b {
		if n[x] > 0 {
			n[x]--
			both++
		}
	}
	return len(a) >= 8 && both*10 >= len(a)*6 && strings.Join(a, "") != strings.Join(b, "")
}

// ---- Names of things that are not there ----

var (
	scripts  = regexp.MustCompile(`\b(?:npm|pnpm|yarn|bun)\s+(?:-[\w-]+\s+)*run\s+(?:-[\w-]+\s+)*([\w:.-]+)(/?)`)
	runsFile = regexp.MustCompile(`(?:^|[\s"'&;|(])(?:node|tsx|ts-node|bun|deno run|python3?|bash|sh)\s+(?:-[\w=-]+\s+)*((?:\./)?[\w@-][\w@./-]*\.(?:[cm]?[jt]s|py|sh))\b`)
	runner   = regexp.MustCompile(`(^|/)package\.json$|^\.github/workflows/[^/]+\.ya?ml$|(^|/)Dockerfile[^/]*$|(^|/)Makefile$|\.circleci/config\.yml$|\.gitlab-ci\.yml$`)
)

func (k *look) missing() {
	var known map[string]bool // every script of every package here
	learn := func() {
		known = map[string]bool{"install": true, "test": true, "start": true}
		for _, p := range k.now.Paths() {
			if path.Base(p) != "package.json" {
				continue
			}
			var j struct{ Scripts map[string]string }
			json.Unmarshal([]byte(k.now.Read(p)), &j)
			for n := range j.Scripts {
				known[n] = true
			}
		}
	}
	moved := map[string]string{} // old path to new, or to nothing
	for _, c := range k.all {
		if c.Old != "" && (c.Gone || c.Old != c.Path) && !k.now.Has(c.Old) && strings.Count(c.Old, "/") > 0 && len(c.Old) > 12 {
			to := c.Path
			if c.Gone {
				to = ""
			}
			moved[c.Old] = to
		}
	}
	for _, c := range k.every {
		if !runner.MatchString(c.Path) || regexp.MustCompile(`(^|/)(templates?|skills)/`).MatchString(c.Path) {
			continue
		}
		at := newLines(c).at
		dir := path.Dir(c.Path)
		if strings.HasPrefix(c.Path, ".") {
			dir = "."
		}
		text := k.now.Read(c.Path)
		for _, l := range c.Added {
			if !at[l.N] || strings.HasPrefix(strings.TrimSpace(l.Text), "#") {
				continue
			}
			for _, m := range scripts.FindAllStringSubmatch(l.Text, -1) {
				if known == nil {
					learn()
				}
				if !known[m[1]] && !strings.HasSuffix(m[1], ":") && m[2] == "" && !source.MatchString(m[1]) {
					k.say("no-such-script", model.Warn, c.Path, l.N, "Runs `"+m[1]+"`, and no package here has a script called that", "It stops there.", "Check the name, or add the script.")
				}
			}
			if strings.Contains(text, "working-directory") || strings.Contains(text, "WORKDIR") || strings.Contains(l.Text, "cd ") {
				continue // where it runs is not clear from the line
			}
			for _, m := range runsFile.FindAllStringSubmatch(l.Text, -1) {
				if at := regexp.MustCompile(`(?m)^\s*path:\s*['"]?(?:\./)?([\w.-]+)`).FindAllStringSubmatch(text, -1); at != nil && strings.HasPrefix(c.Path, ".github/") {
					for _, x := range at { // the folder a workflow puts the repository in
						m[1] = strings.TrimPrefix(strings.TrimPrefix(m[1], "./"), x[1]+"/")
					}
				}
				if f := path.Join(dir, m[1]); !k.now.Has(f) && !k.now.Has(path.Clean(m[1])) && !regexp.MustCompile(`(^|/)(dist|build|out|output|lib|target|node_modules|\.[\w-]+)/`).MatchString(f) && !strings.HasPrefix(f, "..") {
					k.say("no-such-file", model.Warn, c.Path, l.N, "Runs `"+m[1]+"`, which is not in the repository", "It stops there.", "Check the path, or add the file.")
				}
			}
		}
	}
	if len(moved) == 0 {
		return
	}
	for _, p := range k.now.Paths() {
		if unread.MatchString(p) || made.MatchString(p) || strings.HasSuffix(p, ".md") || strings.HasSuffix(p, ".mdx") || strings.HasSuffix(p, ".txt") || script.MatchString(p) && !tool.MatchString(p) {
			continue
		}
		s := k.now.Read(p)
		if s == "" {
			continue
		}
		for old, to := range moved {
			if !strings.Contains(s, old) {
				continue
			}
			for i, l := range strings.Split(s, "\n") {
				j := strings.Index(l, old)
				if j < 0 || j > 0 && (letter(l[j-1]) || l[j-1] == '/' || l[j-1] == '-') && !strings.HasPrefix(l[max(0, j-2):], "./") || regexp.MustCompile(`^\s*(#|//|--|\*)`).MatchString(l) {
					continue
				}
				where := "which this change removes"
				if to != "" {
					where = "which this change moves to " + to
				}
				k.say("old-path", model.Warn, p, i+1, "Still names "+old+", "+where, "`"+clip(l, 120)+"`", "Put the new path here, or take it out.")
				break
			}
		}
	}
}

// ---- Changes to a database that has data in it ----

var (
	migration = regexp.MustCompile(`(^|/)(migrations?|alembic/versions)/([^/]+/)*[^/]*\d[^/]*(\.(sql|py|rb|[jt]s)|/migration\.sql)$`)
	mustFill  = regexp.MustCompile(`(?is)\balter\s+table\s+(?:if\s+exists\s+)?(?:only\s+)?([\w."]+)\s+add\s+(?:column\s+)?(?:if\s+not\s+exists\s+)?([\w"]+)\s+[^,;]*\bnot\s+null\b[^,;]*`)
	throws    = regexp.MustCompile(`(?i)\bdrop\s+(table|column)\s+(?:if\s+exists\s+)?([\w."]+)`)
)

func (k *look) data() {
	for _, c := range k.every {
		if !migration.MatchString(c.Path) || tests.MatchString(c.Path) {
			continue
		}
		if c.Old != "" {
			strip := func(s string) string {
				return strings.Join(strings.Fields(regexp.MustCompile(`(?m)(--|#|//).*$`).ReplaceAllString(s, "")), " ")
			}
			if c.Old == c.Path && strip(k.was.Read(c.Old)) != strip(k.now.Read(c.Path)) && len(c.Added)+len(c.Removed) > 0 {
				n := 1
				if len(c.Added) > 0 {
					n = c.Added[0].N
				}
				k.say("edited-migration", model.Warn, c.Path, n, "Changes a migration that is already on the base branch", "A database that has run it will not run it again, so it never gets this.", "Put the change in a new migration.")
			}
			continue
		}
		if path.Ext(c.Path) != ".sql" {
			continue
		}
		up := k.now.Read(c.Path)
		if m := regexp.MustCompile(`(?im)^\s*--\s*(?:\+\s*)?(?:(?:migrate|goose|dbmate)\b[: ]*)?(?:down|rollback|revert)\b`).FindStringIndex(up); m != nil {
			up = up[:m[0]] // the rest takes it all back, and only runs when asked to
		}
		s := regexp.MustCompile(`--[^\n]*`).ReplaceAllStringFunc(up, func(s string) string { return strings.Repeat(" ", len(s)) })
		made := map[string]bool{}
		for _, m := range newTable.FindAllStringSubmatch(s, -1) {
			made[m[2]] = true
		}
		for _, m := range mustFill.FindAllStringSubmatchIndex(s, -1) {
			t := strings.ReplaceAll(s[m[2]:m[3]], `"`, "")
			if regexp.MustCompile(`(?i)\bdefault\b|\bgenerated\b`).MatchString(s[m[0]:m[1]]) || made[t[strings.LastIndex(t, ".")+1:]] {
				continue
			}
			k.say("needs-a-value", model.Warn, c.Path, lineAt(s, m[0]), "Fails on a `"+t+"` that already has rows", "They have nothing for `"+strings.ReplaceAll(s[m[4]:m[5]], `"`, "")+"`, and it may not be empty.", "Give it a default, or fill it in before making it required.")
		}
		for _, m := range throws.FindAllStringSubmatchIndex(s, -1) {
			k.say("drops-data", model.Warn, c.Path, lineAt(s, m[0]), "Throws away the "+strings.ToLower(s[m[2]:m[3]])+" `"+strings.ReplaceAll(s[m[4]:m[5]], `"`, "")+"` and what is in it", "There is no way back from this once it has run, and a version of the app that still reads it stops working.", "Ship the code that no longer needs it first, and keep a copy.")
		}
	}
}

// ---- Answers that are not looked at ----

var (
	fetched = regexp.MustCompile(`\b(?:const|let)\s+(\w+)\s*=\s*await\s+fetch\(`)
	unasked = regexp.MustCompile(`\brequests\.(?:get|post|put|patch|delete|head)\(`)
)

// tried says whether text ends inside the block of a try.
func tried(s string) bool {
	for d, i := 0, len(s)-1; i >= 0; i-- {
		if s[i] == '}' {
			d++
		} else if s[i] == '{' {
			if d--; d < 0 {
				return strings.HasSuffix(strings.TrimSpace(s[:i]), "try")
			}
		}
	}
	return false
}

func (k *look) unreadAnswers() {
	for _, c := range k.changes {
		if tool.MatchString(c.Path) {
			continue
		}
		g, at := k.open(c.Path), newLines(c).at
		if path.Ext(c.Path) == ".py" {
			for _, m := range unasked.FindAllStringIndex(g.bones, -1) {
				if e := closing(g.bones, m[1]-1); e > 0 && at[lineAt(g.bones, m[0])] && !strings.Contains(g.bones[m[0]:e], "timeout") {
					k.also("no-time-limit", c.Path, lineAt(g.bones, m[0]), "Waits for ever if the other side says nothing", clip(g.code[m[0]:e+1], 90), "requests has no time limit of its own.", "Pass timeout=.")
				}
			}
			continue
		}
		for _, m := range fetched.FindAllStringSubmatchIndex(g.bones, -1) {
			n, name := lineAt(g.bones, m[0]), g.bones[m[2]:m[3]]
			if !at[n] {
				continue
			}
			rest := g.bones[m[1]:]
			for d, i := 0, 0; i < len(rest); i++ { // it is known up to the end of its block
				if rest[i] == '{' {
					d++
				} else if rest[i] == '}' {
					if d--; d < 0 {
						rest = rest[:i]
					}
				}
			}
			if tried(g.bones[:m[0]]) && !regexp.MustCompile(`(\|\||\?\?)\s*(\[\]|\{\s*\}|0\b|null\b|''|"")`).MatchString(rest) {
				continue // an error page is not the data either, and that is caught
			}
			q := regexp.QuoteMeta(name)
			if regexp.MustCompile(`\b`+q+`\s*\.\s*json\(`).MatchString(rest) && !regexp.MustCompile(`\b`+q+`\s*\??\.\s*(ok|status|redirected|type)\b|\breturn\s+`+q+`\s*[;,)}\n]|\b(check\w*|assert\w*|ensure\w*|throw\w*|handle\w*|parse\w*)\s*\(\s*`+q+`\b|\{[^}]*\bok\b[^}]*\}\s*=\s*`+q+`\b`).MatchString(rest) && !g.explained(n) && !regexp.MustCompile(`\.\s*(success|ok|error|errors|message|status|detail)\b`).MatchString(rest) && !k.again("unread-answer", c.Path) {
				k.say("unread-answer", model.Warn, c.Path, n, "Reads the answer without looking whether the request worked", "fetch does not fail on a 404 or a 500, so an error page is read as if it were the data.", "Check "+name+".ok first.")
			}
		}
	}
}
