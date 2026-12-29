// SPDX-License-Identifier: MIT

package review

import (
	"path"
	"regexp"
	"strings"
)

var (
	script    = regexp.MustCompile(`\.([cm]?[jt]sx?|svelte|vue|astro)$`)
	screen    = regexp.MustCompile(`\.(svelte|vue|astro|tsx|jsx)$|\.svelte\.[jt]s$|(^|/)use[A-Z]\w*\.[jt]s$`)
	source    = regexp.MustCompile(`\.([cm]?[jt]sx?|svelte|vue|astro|py|go|rb|php|java|kt|cs|rs|swift)$`)
	tests     = regexp.MustCompile(`(?i)\.(test|spec|steps|e2e|cy|stories|story)\.|(^|/)(tests?|testing|testdata|e2e|bdd|spec|specs|cypress|playwright|__tests__|__mocks__|__fixtures__|[\w-]*fixtures?|mocks|examples?|demos?|samples?([-_]\w+)?|bench(marks?)?|evals?|test[-_]?(utils?|helpers?|support|setup))/|[-_.](fixtures?|mocks?|stubs?|fakes?|seed)\.[cm]?[jt]sx?$|_test\.(go|py)$|(^|/)_?tests?[-_][^/]*\.\w+$|(^|/)conftest\.py$|(^|/)[^/]*(example|sample|demo)[^/]*\.\w+$|(^|/)[\w-]*(e2e|test)[-_]\w[\w-]*/|(^|/)[\w-]+[-_](e2e|tests?)/`)
	made      = regexp.MustCompile(`(^|/)(node_modules|dist|build|out|coverage|vendor|vendored|third[-_]party|generated|__generated__|\.svelte-kit|\.next)/|\.min\.|\.d\.[cm]?ts$|\.(gen|generated|pb)\.|_pb2?\.`)
	hiddenDir = regexp.MustCompile(`(^|/)\.[\w-]+/`)      // settings of editors and agents
	taken     = regexp.MustCompile(`(^|/)components/ui/`) // where shadcn puts the ones it hands out
	tool      = regexp.MustCompile(`(^|/)(scripts?|tools?|tooling|bin|cli|hack|ci|templates?|\.[^/]+)/|\.config\.|(^|/)\.[^/]+$`)
)

// product says whether a file is part of what is shipped: not a test, not
// generated, and not somebody else's.
func product(p string) bool {
	return source.MatchString(p) && !hiddenDir.MatchString(p) && !trial(p) && !made.MatchString(p) && !taken.MatchString(p)
}

// trial says whether a file is only there to test with. A way into the app may
// well be called test-call, so of those only the folders above them count.
func trial(p string) bool {
	if m := regexp.MustCompile(`^(.*?/)??(?:src/)?(?:routes|app|pages)/`).FindString(p); m != "" && route.MatchString(p) {
		p = m
	}
	return tests.MatchString(p)
}

// blank returns a file twice, each the same length as the original so that
// places in one are places in the other. The first has its comments blanked
// out. The second has the inside of its strings blanked out too.
func blank(p, s string) (code, bones string) {
	a, b := []byte(s), []byte(s)
	wipe := func(x []byte, i, j int) {
		for ; i < j && i < len(x); i++ {
			if x[i] != '\n' {
				x[i] = ' '
			}
		}
	}
	both := func(i, j int) { wipe(a, i, j); wipe(b, i, j) }
	ext := path.Ext(p)
	hash := ext == ".py" || ext == ".rb"
	page := ext == ".svelte" || ext == ".vue" || ext == ".astro" || ext == ".html"
	var held []int // braces still open in each ${ } of a template, which holds code again
	last, word := byte(0), ""
	end := func(i int, q string) int { // past the end of a string that starts at i and is closed by q
		for j := i; j < len(s); j++ {
			switch {
			case s[j] == '\\':
				j++
			case strings.HasPrefix(s[j:], q):
				return j + len(q)
			case s[j] == '\n' && len(q) == 1:
				return j
			}
		}
		return len(s)
	}
	var tpl func(i int) int
	tpl = func(i int) int { // from inside a template to its end, or to the code in its next ${ }
		for j := i; j < len(s); j++ {
			switch {
			case s[j] == '\\':
				j++
			case s[j] == '`':
				wipe(b, i, j)
				return j + 1
			case strings.HasPrefix(s[j:], "${"):
				wipe(b, i, j)
				held = append(held, 0)
				return j + 2
			}
		}
		wipe(b, i, len(s))
		return len(s)
	}
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case hash && c == '#', !hash && strings.HasPrefix(s[i:], "//") && (i == 0 || s[i-1] != ':'):
			j := i
			for j < len(s) && s[j] != '\n' {
				j++
			}
			both(i, j)
			i = j
			continue
		case !hash && strings.HasPrefix(s[i:], "/*"):
			j := len(s)
			if n := strings.Index(s[i+2:], "*/"); n >= 0 {
				j = i + n + 4
			}
			both(i, j)
			i = j
			continue
		case page && strings.HasPrefix(s[i:], "<!--"):
			j := len(s)
			if n := strings.Index(s[i:], "-->"); n >= 0 {
				j = i + n + 3
			}
			both(i, j)
			i = j
			continue
		case hash && (strings.HasPrefix(s[i:], `"""`) || strings.HasPrefix(s[i:], "'''")):
			j := end(i+3, s[i:i+3])
			wipe(b, i+3, j-3)
			i, last, word = j, c, ""
			continue
		case c == '"' || c == '\'' && !(page && letter(last) && i > 0 && letter(s[i-1])): // the apostrophe in a page's own words
			j := end(i+1, string(c))
			wipe(b, i+1, j-1)
			i, last, word = j, c, ""
			continue
		case c == '`' && !hash:
			if ext == ".go" {
				j := i + 1
				for j < len(s) && s[j] != '`' {
					j++
				}
				wipe(b, i+1, j)
				i = j + 1
			} else {
				i = tpl(i + 1)
			}
			last, word = c, ""
			continue
		case c == '/' && !hash && ext != ".go" && pattern(last, word):
			j, class := i+1, false
			for ; j < len(s) && s[j] != '\n' && (s[j] != '/' || class); j++ {
				switch s[j] {
				case '\\':
					j++
				case '[':
					class = true
				case ']':
					class = false
				}
			}
			if j < len(s) && s[j] == '/' {
				wipe(b, i+1, j)
				i, last, word = j+1, c, ""
				continue
			}
		case c == '{' && len(held) > 0:
			held[len(held)-1]++
		case c == '}' && len(held) > 0:
			if held[len(held)-1]--; held[len(held)-1] < 0 {
				held = held[:len(held)-1]
				i = tpl(i + 1)
				last, word = '`', ""
				continue
			}
		}
		if c > ' ' {
			if letter(c) && i > 0 && letter(s[i-1]) {
				word += string(c)
			} else {
				word = string(c)
			}
			last = c
		}
		i++
	}
	return string(a), string(b)
}

func letter(c byte) bool {
	return c == '_' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// pattern says whether a slash after this starts a regular expression.
func pattern(last byte, word string) bool {
	switch word {
	case "return", "typeof", "case", "in", "of", "delete", "do", "else", "throw", "new", "yield", "await":
		return true
	}
	return last == 0 || strings.IndexByte("=(,:[!&|?{};+-*%~^>", last) >= 0
}

// closing finds the bracket that closes the one at i, in text without strings.
func closing(bones string, i int) int {
	if i < 0 || i >= len(bones) {
		return -1
	}
	open := bones[i]
	shut := map[byte]byte{'(': ')', '{': '}', '[': ']'}[open]
	d := 0
	for j := i; j < len(bones); j++ {
		switch bones[j] {
		case open:
			d++
		case shut:
			if d--; d == 0 {
				return j
			}
		}
	}
	return -1
}

// opening finds the brace that the one at i closes. It is 0 when there is none.
func opening(bones string, i int) int {
	d := 0
	for j := i; j >= 0; j-- {
		switch bones[j] {
		case '}':
			d++
		case '{':
			if d--; d == 0 {
				return j
			}
		}
	}
	return 0
}

// within returns what is between the braces that open at or after i, and where
// they close.
func within(code, bones string, i int) (string, int) {
	n := strings.IndexByte(bones[i:], '{')
	if n < 0 {
		return "", -1
	}
	e := closing(bones, i+n)
	if e < 0 {
		return "", -1
	}
	return code[i+n+1 : e], e
}

func lineAt(s string, i int) int { return 1 + strings.Count(s[:i], "\n") }

// function is one named function: where it is, and its text without comments.
type function struct {
	name  string
	line  int
	body  string
	async bool
}

var (
	jsFunc = regexp.MustCompile(`(?m)^[ \t]{0,4}(?:export[ \t]+)?(?:default[ \t]+)?(?:(async)[ \t]+)?function\*?[ \t]+([\w$]+)[ \t]*[<(]|^[ \t]{0,4}(?:export[ \t]+)?(?:const|let)[ \t]+([\w$]+)[ \t]*(?::[^=\n]+)?=[ \t]*(?:(async)[ \t]*)?(?:\(|function\b|[\w$]+[ \t]*=>|<)`)
	goFunc = regexp.MustCompile(`(?m)^func (?:\([^)\n]*\) )?(\w+)`)
	pyFunc = regexp.MustCompile(`(?m)^([ \t]*)(async[ \t]+)?def[ \t]+(\w+)`)
	arrow  = regexp.MustCompile(`=>[ \t\n]*`)
)

// functions lists the named functions in a file.
func functions(p, s string) []function {
	code, bones := blank(p, s)
	var out []function
	add := func(name string, from, to int, async bool) {
		if to > from && to <= len(code) {
			out = append(out, function{name, lineAt(s, from), code[from:to], async})
		}
	}
	switch ext := path.Ext(p); {
	case ext == ".go":
		for _, m := range goFunc.FindAllStringSubmatchIndex(bones, -1) {
			n := strings.Index(bones[m[1]:], "{")
			if n < 0 {
				continue
			}
			add(bones[m[2]:m[3]], m[0], closing(bones, m[1]+n)+1, false)
		}
	case ext == ".py":
		for _, m := range pyFunc.FindAllStringSubmatchIndex(bones, -1) {
			depth, to := m[3]-m[2], len(bones)
			at := m[1]
			if n := strings.IndexByte(bones[at:], '('); n >= 0 {
				if e := closing(bones, at+n); e > 0 {
					at = e
				}
			}
			for at < len(bones) {
				n := strings.IndexByte(bones[at:], '\n')
				if n < 0 {
					break
				}
				at += n + 1
				l := bones[at:]
				if e := strings.IndexByte(l, '\n'); e >= 0 {
					l = l[:e]
				}
				if t := strings.TrimLeft(l, " \t"); t != "" && len(l)-len(t) <= depth {
					to = at
					break
				}
			}
			add(bones[m[6]:m[7]], m[0], to, m[4] >= 0)
		}
	case script.MatchString(p):
		for _, m := range jsFunc.FindAllStringSubmatchIndex(bones, -1) {
			if m[4] >= 0 { // function name(...) {...}
				o := strings.IndexByte(bones[m[5]:], '(')
				if o < 0 {
					continue
				}
				c := closing(bones, m[5]+o)
				if c < 0 {
					continue
				}
				_, e := within(code, bones, c)
				add(bones[m[4]:m[5]], m[0], e+1, m[2] >= 0)
				continue
			}
			from := m[1] - 1
			if bones[from] == '(' {
				if from = closing(bones, from); from < 0 {
					continue
				}
			}
			a := arrow.FindStringIndex(bones[max(from-2, 0):])
			if a == nil || strings.HasSuffix(bones[m[0]:m[1]], "function") {
				_, e := within(code, bones, from)
				add(bones[m[6]:m[7]], m[0], e+1, m[8] >= 0)
				continue
			}
			at := max(from-2, 0) + a[1]
			if at < len(bones) && bones[at] == '{' {
				add(bones[m[6]:m[7]], m[0], closing(bones, at)+1, m[8] >= 0)
				continue
			}
			d, e := 0, at
			for ; e < len(bones); e++ {
				if c := bones[e]; c == '(' || c == '{' || c == '[' {
					d++
				} else if c == ')' || c == '}' || c == ']' {
					d--
				} else if d == 0 && (c == ';' || c == '\n' && !strings.HasPrefix(strings.TrimLeft(bones[e:], " \t\n"), ".") && !strings.HasPrefix(strings.TrimLeft(bones[e:], " \t\n"), "?") && !strings.HasPrefix(strings.TrimLeft(bones[e:], " \t\n"), ":")) {
					break
				}
			}
			add(bones[m[6]:m[7]], m[0], e, m[8] >= 0)
		}
	}
	return out
}

var importing = regexp.MustCompile(`\bimport\s+(type\s+)?(?:([\w$]+)\s*,?\s*)?(?:\{([^}]*)\}\s*)?(?:\*\s+as\s+([\w$]+)\s*)?from\s*['"]([^'"\n]+)['"]`)

// imports lists what a script brings in: the name it uses here, the name it
// has there, and where from. Types are left out, because nothing of them runs.
func imports(code string) map[string][2]string {
	out := map[string][2]string{}
	for _, m := range importing.FindAllStringSubmatch(code, -1) {
		if m[1] != "" {
			continue
		}
		if m[2] != "" {
			out[m[2]] = [2]string{"default", m[5]}
		}
		if m[4] != "" {
			out[m[4]] = [2]string{"*", m[5]}
		}
		for _, x := range strings.Split(m[3], ",") {
			f := strings.Fields(x)
			switch {
			case len(f) == 1:
				out[f[0]] = [2]string{f[0], m[5]}
			case len(f) == 3 && f[1] == "as":
				out[f[2]] = [2]string{f[0], m[5]}
			}
		}
	}
	return out
}
