// SPDX-License-Identifier: MIT

package effects

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Answers are written down as text such as Invoice{lines: [1, 2], paid: false},
// cut off when they get long. Two long ones that differ in one word are hard to
// compare by eye, so this finds the word.

// node is one value in such a text.
type node struct {
	key   string // its name within what holds it
	name  string // the word before the bracket
	open  byte   // the bracket, or 0 for a plain value
	text  string
	items []*node
	cut   bool // the text ended before it did
}

type reader struct {
	s string
	i int
}

const brackets = "{[("

var closes = map[byte]byte{'{': '}', '[': ']', '(': ')'}

func (r *reader) skip() {
	for r.i < len(r.s) && r.s[r.i] == ' ' {
		r.i++
	}
}

// value reads one value, and what it reads makes up all of the text it covers.
func (r *reader) value(deep int) *node {
	r.skip()
	from, n := r.i, &node{}
	if deep > 60 {
		r.i = len(r.s)
	}
	for r.i < len(r.s) {
		switch c := r.s[r.i]; {
		case c == '\'' || c == '"' || c == '`':
			for r.i++; r.i < len(r.s) && r.s[r.i] != c; r.i++ {
				if r.s[r.i] == '\\' {
					r.i++
				}
			}
			r.i++
			n.cut = r.i > len(r.s)
			r.i = min(r.i, len(r.s))
		case strings.IndexByte(brackets, c) >= 0:
			if n.open != 0 { // f(1)(2): too odd to take apart
				r.i = len(r.s)
				n.cut = true
				break
			}
			n.name, n.open = r.s[from:r.i], c
			r.i++
			r.within(n, deep)
		case c == ',' || c == '}' || c == ']' || c == ')':
			n.text = r.s[from:r.i]
			return n
		case c == ':' && r.i+1 < len(r.s) && r.s[r.i+1] == ' ' && deep > 0:
			n.text = r.s[from:r.i]
			return n
		default:
			r.i++
		}
	}
	n.text = r.s[from:r.i]
	n.cut = n.cut || strings.HasSuffix(n.text, "…")
	return n
}

func (r *reader) within(n *node, deep int) {
	for {
		r.skip()
		if r.i >= len(r.s) {
			n.cut = true
			return
		}
		if r.s[r.i] == closes[n.open] {
			r.i++
			return
		}
		at := r.i
		v := r.value(deep + 1)
		if r.i < len(r.s) && r.s[r.i] == ':' {
			key := strings.TrimSpace(v.text)
			r.i++
			v = r.value(deep + 1)
			v.key = key
		}
		if r.i < len(r.s) && r.s[r.i] == ',' {
			r.i++
		} else if r.i == at { // a bracket that closes something else
			n.cut, r.i = true, len(r.s)
			return
		}
		if v.text == "…" {
			n.cut = true
			continue
		}
		n.items = append(n.items, v)
	}
}

// Difference is one place where two answers part.
type Difference struct{ At, Was, Is string } // Was or Is is empty where one has nothing there

// Differences finds where two answers part, if they are alike enough to say.
func Differences(before, after string) []Difference {
	a, b := (&reader{s: before}).value(0), (&reader{s: after}).value(0)
	if a.open == 0 || a.open != b.open || a.name != b.name {
		return nil
	}
	return apartAt("", a, b)
}

func apartAt(at string, a, b *node) (out []Difference) {
	if a.text == b.text {
		return nil
	}
	if a.open == 0 || a.open != b.open || a.name != b.name || keyed(a) != keyed(b) {
		if a.cut && b.cut && strings.TrimSuffix(a.text, "…") == strings.TrimSuffix(b.text, "…") {
			return nil
		}
		return []Difference{{at, a.text, b.text}}
	}
	if !keyed(a) {
		if !a.cut && !b.cut && len(a.items) != len(b.items) {
			return []Difference{{at, a.text, b.text}}
		}
		for i := 0; i < len(a.items) && i < len(b.items); i++ {
			out = append(out, apartAt(fmt.Sprintf("%s[%d]", at, i), a.items[i], b.items[i])...)
		}
		return out
	}
	had := map[string]*node{}
	for _, x := range a.items {
		had[x.key] = x
	}
	has := map[string]bool{}
	for _, y := range b.items {
		has[y.key] = true
		if x := had[y.key]; x != nil {
			out = append(out, apartAt(at+step(y.key), x, y)...)
		} else if !a.cut {
			out = append(out, Difference{At: at + step(y.key), Is: y.text})
		}
	}
	for _, x := range a.items {
		if !has[x.key] && !b.cut {
			out = append(out, Difference{At: at + step(x.key), Was: x.text})
		}
	}
	return out
}

func keyed(n *node) bool { return len(n.items) > 0 && n.items[0].key != "" }

var plainKey = regexp.MustCompile(`^['"]?([A-Za-z_$][\w$]*)['"]?$`)

func step(key string) string {
	if m := plainKey.FindStringSubmatch(key); m != nil {
		return "." + m[1]
	}
	return "[" + key + "]"
}

// balanced says whether a text can be read to its end.
func balanced(s string) bool {
	r := &reader{s: "(" + s + ")"}
	n := r.value(0)
	return n.open == '(' && !n.cut && r.i == len(r.s)
}

// Brief shortens one value: what a large object holds is left out, its name is kept.
func Brief(s string, most int) string {
	if utf8.RuneCountInString(s) <= most {
		return s
	}
	return brief((&reader{s: s}).value(0), most)
}

func brief(n *node, most int) string {
	if utf8.RuneCountInString(n.text) <= most && !n.cut {
		return n.text
	}
	if n.open != 0 && len(n.name) < most {
		return n.name + string(n.open) + "…" + string(closes[n.open])
	}
	r := []rune(strings.TrimSuffix(n.text, "…"))
	return string(r[:min(len(r), most-1)]) + "…"
}

// Arguments shortens what a function was given to something that can be read at
// a glance. The object a method belongs to goes without saying.
func Arguments(given string, method bool, most int) string {
	if utf8.RuneCountInString(given) <= most && !strings.HasSuffix(given, "…") && balanced(given) {
		return given
	}
	r := &reader{s: "(" + given + ")"}
	all := r.value(0)
	if all.open != '(' || r.i < len(r.s) {
		return Brief(given, most)
	}
	items := all.items
	if method && len(items) > 1 && items[0].open == '{' && items[0].name != "" {
		items = items[1:]
	}
	var parts []string
	n := 0
	for i, x := range items {
		p := brief(x, 40)
		if x.key != "" {
			p = x.key + ": " + p
		}
		if n += utf8.RuneCountInString(p) + 2; n > most && i > 0 {
			return strings.Join(append(parts, "…"), ", ")
		}
		parts = append(parts, p)
	}
	if all.cut && len(parts) > 0 && !strings.HasSuffix(parts[len(parts)-1], "…") {
		parts = append(parts, "…")
	}
	return strings.Join(parts, ", ")
}
