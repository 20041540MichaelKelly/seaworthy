// SPDX-License-Identifier: MIT

// Package rename works out what a change renamed, so a test written before the
// change can still be run after it. Only names are carried over. What the test
// checks is never touched.
package rename

import (
	"path"
	"regexp"
	"sort"
	"strings"
)

// Rename is one name that became another.
type Rename struct {
	Old, New string
	File     string // where it is declared now
}

// File is one source file before and after. Either side may be empty.
type File struct {
	Path, OldPath string // OldPath differs when the file moved
	Before, After string
}

// Sources is everything Find needs to know about a change.
type Sources struct {
	Changed []File            // changed source files, not tests
	Tests   map[string]string // the original tests, by path
	Edited  []File            // tests the change edited: they show how names were replaced
	// Callers returns every other source file that used a name before the change,
	// with its text now. A rename only counts if those files follow it.
	Callers func(name string) []File
}

var decls = map[string][]*regexp.Regexp{
	"js": {
		regexp.MustCompile(`(?m)^[ \t]*(?:export[ \t]+)?(?:default[ \t]+)?(?:async[ \t]+)?function\*?[ \t]+([A-Za-z_$][\w$]*)`),
		regexp.MustCompile(`(?m)^[ \t]*(?:export[ \t]+)?(?:const|let|var)[ \t]+([A-Za-z_$][\w$]*)[ \t]*(?::[^=\n]+)?=`),
		regexp.MustCompile(`(?m)^[ \t]*(?:export[ \t]+)?(?:default[ \t]+)?(?:abstract[ \t]+)?class[ \t]+([A-Za-z_$][\w$]*)`),
		regexp.MustCompile(`(?m)^[ \t]+(?:(?:public|private|protected|static|async|override|readonly)[ \t]+)*([A-Za-z_$][\w$]*)[ \t]*\([^()\n]*\)[ \t]*(?::[^{\n]+)?\{`),
	},
	"py": {regexp.MustCompile(`(?m)^[ \t]*(?:async[ \t]+)?def[ \t]+(\w+)`), regexp.MustCompile(`(?m)^class[ \t]+(\w+)`), regexp.MustCompile(`(?m)^([A-Za-z_]\w*)[ \t]*(?::[^=\n]+)?=[^=]`)},
	"go": {regexp.MustCompile(`(?m)^func[ \t]+(?:\([^)\n]*\)[ \t]*)?(\w+)`), regexp.MustCompile(`(?m)^type[ \t]+(\w+)`), regexp.MustCompile(`(?m)^(?:const|var)[ \t]+(\w+)`)},
}

var keyword = regexp.MustCompile(`^(if|for|while|switch|catch|return|function|constructor|do|else|try|with|new|await)$`)

func lang(p string) string {
	switch path.Ext(p) {
	case ".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs", ".mts", ".cts":
		return "js"
	case ".py":
		return "py"
	case ".go":
		return "go"
	}
	return ""
}

type decl struct{ name, body, file string }

func declared(file, text string) map[string]decl {
	out := map[string]decl{}
	type hit struct {
		at   int
		name string
	}
	var hits []hit
	for _, r := range decls[lang(file)] {
		for _, m := range r.FindAllStringSubmatchIndex(text, -1) {
			if n := text[m[2]:m[3]]; !keyword.MatchString(n) {
				hits = append(hits, hit{m[0], n})
			}
		}
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].at < hits[j].at })
	for i, h := range hits {
		end := len(text)
		if i+1 < len(hits) {
			end = hits[i+1].at
		}
		if _, dup := out[h.name]; !dup {
			out[h.name] = decl{h.name, text[h.at:min(end, h.at+6000)], file}
		}
	}
	return out
}

func word(name string) *regexp.Regexp {
	return regexp.MustCompile(`(^|[^\w$])` + regexp.QuoteMeta(name) + `($|[^\w$])`)
}

// Uses reports whether text mentions name as a whole word.
func Uses(text, name string) bool { return word(name).MatchString(text) }

// Find returns the renames it is sure of, and the old names that vanished
// without a clear successor.
func Find(s Sources) (sure []Rename, lost []string) {
	before, after := map[string]decl{}, map[string]decl{}
	for _, f := range s.Changed {
		for n, d := range declared(f.OldPath, f.Before) {
			before[n] = d
		}
		for n, d := range declared(f.Path, f.After) {
			after[n] = d
		}
	}
	still := func(n string) bool { // re-exported under the old name, or declared elsewhere
		if _, ok := after[n]; ok {
			return true
		}
		alias := regexp.MustCompile(`\bas\s+` + regexp.QuoteMeta(n) + `\b`)
		for _, f := range s.Changed {
			if alias.MatchString(f.After) {
				return true
			}
		}
		return false
	}
	tested := func(n string) bool {
		for _, t := range s.Tests {
			if Uses(t, n) {
				return true
			}
		}
		return false
	}
	var names []string
	for n := range before {
		if !still(n) && tested(n) {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	taken := map[string]bool{}
	for _, old := range names {
		type cand struct {
			name  string
			score float64
		}
		var cs []cand
		for n, d := range after {
			if _, had := before[n]; had || taken[n] || lang(d.file) != lang(before[old].file) {
				continue
			}
			like := similar(tokens(before[old].body, old), tokens(d.body, n))
			follows := followed(append(append([]File(nil), s.Changed...), s.Edited...), old, n)
			if like >= 0.85 || like >= 0.5 && follows > 0 {
				cs = append(cs, cand{n, like + follows})
			}
		}
		sort.Slice(cs, func(i, j int) bool {
			return cs[i].score > cs[j].score || cs[i].score == cs[j].score && cs[i].name < cs[j].name
		})
		if len(cs) == 0 || len(cs) > 1 && cs[0].score-cs[1].score < 0.15 || !callersFollow(s, old, cs[0].name) {
			lost = append(lost, old)
			continue
		}
		taken[cs[0].name] = true
		sure = append(sure, Rename{old, cs[0].name, after[cs[0].name].file})
	}
	return
}

// callersFollow guards against a decoy: a copy of the old function under a new
// name, kept only to satisfy the test, while real code calls something else.
func callersFollow(s Sources, old, name string) bool {
	if s.Callers == nil {
		return true
	}
	for _, f := range s.Callers(old) {
		if f.After != "" && !Uses(f.After, name) {
			return false
		}
	}
	return true
}

// followed is the share of lines using the old name that reappear with only
// the name changed.
func followed(files []File, old, name string) float64 {
	n, hit := 0, 0
	re := word(old)
	for _, f := range files {
		now := map[string]bool{}
		for _, l := range strings.Split(f.After, "\n") {
			now[strings.TrimSpace(l)] = true
		}
		for _, l := range strings.Split(f.Before, "\n") {
			if !re.MatchString(l) {
				continue
			}
			n++
			if now[strings.TrimSpace(swap(l, old, name))] {
				hit++
			}
		}
	}
	if n == 0 {
		return 0
	}
	return float64(hit) / float64(n)
}

func swap(s, old, name string) string {
	re := word(old)
	for i := 0; i < 2; i++ { // twice, because neighbours share a separator
		s = re.ReplaceAllString(s, "${1}"+strings.ReplaceAll(name, "$", "$$")+"${2}")
	}
	return s
}

var token = regexp.MustCompile(`[A-Za-z_$][\w$]*|\d+(?:\.\d+)?|[^\s\w]`)

func tokens(body, self string) []string {
	t := token.FindAllString(body, 400)
	for i := range t {
		if t[i] == self {
			t[i] = "\x00"
		}
	}
	return t
}

// similar is twice the longest common subsequence over the total length.
func similar(a, b []string) float64 {
	if len(a)+len(b) == 0 {
		return 0
	}
	row := make([]int, len(b)+1)
	for i := range a {
		diag := 0
		for j := range b {
			up := row[j+1]
			if a[i] == b[j] {
				row[j+1] = diag + 1
			} else {
				row[j+1] = max(up, row[j])
			}
			diag = up
		}
	}
	return 2 * float64(row[len(b)]) / float64(len(a)+len(b))
}

// Carry rewrites an original test so it can find the code again: renamed names,
// and imports of files that moved. Text inside quotes is left alone, so neither
// a test's title nor an expected value can change.
func Carry(file, text string, rs []Rename, moved map[string]string) string {
	text = imports(file, text, moved)
	if len(rs) == 0 {
		return text
	}
	to := map[string]string{}
	for _, r := range rs {
		to[r.Old] = r.New
	}
	var o strings.Builder
	py := lang(file) == "py"
	for i := 0; i < len(text); {
		c := text[i]
		switch {
		case c == '"' || c == '\'' || c == '`':
			j := closing(text, i, py)
			o.WriteString(text[i:j])
			i = j
		case ident(c) && (i == 0 || !ident(text[i-1])):
			j := i
			for j < len(text) && ident(text[j]) {
				j++
			}
			w := text[i:j]
			if n, ok := to[w]; ok {
				w = n
			}
			o.WriteString(w)
			i = j
		default:
			o.WriteByte(c)
			i++
		}
	}
	return o.String()
}

func ident(c byte) bool {
	return c == '_' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func closing(s string, i int, py bool) int {
	q := s[i]
	if py && strings.HasPrefix(s[i:], strings.Repeat(string(q), 3)) {
		if k := strings.Index(s[i+3:], strings.Repeat(string(q), 3)); k >= 0 {
			return i + k + 6
		}
		return len(s)
	}
	for j := i + 1; j < len(s); j++ {
		switch {
		case s[j] == '\\':
			j++
		case s[j] == q:
			return j + 1
		case s[j] == '\n' && q != '`':
			return j // an apostrophe in a comment, not a string
		}
	}
	return len(s)
}

var relative = regexp.MustCompile(`(['"])(\.{1,2}/[^'"\n]+)(['"])`)

func imports(file, text string, moved map[string]string) string {
	if len(moved) == 0 {
		return text
	}
	switch lang(file) {
	case "js":
		return relative.ReplaceAllStringFunc(text, func(m string) string {
			spec := m[1 : len(m)-1]
			at := path.Join(path.Dir(file), spec)
			for old, now := range moved {
				bare := strings.TrimSuffix(old, path.Ext(old))
				keep := at == old
				if !keep && at != bare && at != strings.TrimSuffix(bare, "/index") {
					continue
				}
				if !keep {
					now = strings.TrimSuffix(strings.TrimSuffix(now, path.Ext(now)), "/index")
				}
				return m[:1] + rel(path.Dir(file), now) + m[len(m)-1:]
			}
			return m
		})
	case "py":
		for old, now := range moved {
			a, b := dotted(old), dotted(now)
			for a != "" {
				text = regexp.MustCompile(`\b(from|import)([ \t]+)`+regexp.QuoteMeta(a)+`\b`).ReplaceAllString(text, "${1}${2}"+b)
				_, x, ok1 := strings.Cut(a, ".")
				_, y, ok2 := strings.Cut(b, ".")
				if !ok1 || !ok2 || strings.SplitN(a, ".", 2)[0] != strings.SplitN(b, ".", 2)[0] {
					break
				}
				a, b = x, y
			}
		}
	}
	return text
}

func dotted(p string) string { return strings.ReplaceAll(strings.TrimSuffix(p, ".py"), "/", ".") }

func rel(from, to string) string {
	if from == "." {
		return "./" + to
	}
	a, b := strings.Split(from, "/"), strings.Split(to, "/")
	i := 0
	for i < len(a) && i < len(b)-1 && a[i] == b[i] {
		i++
	}
	up := strings.Repeat("../", len(a)-i)
	if up == "" {
		up = "./"
	}
	return up + strings.Join(b[i:], "/")
}
