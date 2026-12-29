// SPDX-License-Identifier: MIT

// Package review reads a change the way a careful reviewer does: against the
// code around it. It runs nothing, asks no model and takes about a second, so
// it can look at every push. Each thing it says is a fact about the code that
// can be checked by opening the line it names.
package review

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/20041540MichaelKelly/seaworthy/internal/gitx"
	"github.com/20041540MichaelKelly/seaworthy/internal/model"
)

// Report is what one look at a change found.
type Report struct {
	Findings []model.Finding
	Files    int      // how many files of the product it changes
	Blind    []string // what could not be looked at
}

// page is one file, read once.
type page struct {
	path, text  string
	code, bones string   // see blank
	lines, bare []string // as written, and without comments
	funcs       []function
	cut         bool // funcs is filled in
	brings      map[string][2]string
}

type look struct {
	was, now *gitx.Tree
	changes  []gitx.Change // files of the product that are new or different
	every    []gitx.Change // and all the others
	all      []gitx.Change // and those that are gone
	pages    map[string]*page
	net      *graph
	kin      map[string][]door  // by app
	spread   map[string]*spread // what was found in more than one file
	out      []model.Finding
}

// The rules, in the order their findings are listed.
var rules = []struct {
	name string
	do   func(*look)
}{
	{"secrets", (*look).secrets},
	{"doors", (*look).doors},
	{"tables", (*look).tables},
	{"data", (*look).data},
	{"risks", (*look).risks},
	{"places", (*look).places},
	{"waiting", (*look).waiting},
	{"failures", (*look).failures},
	{"slips", (*look).slips},
	{"answers", (*look).unreadAnswers},
	{"corrections", (*look).halfway},
	{"calls", (*look).calls},
	{"names", (*look).missing},
	{"lists", (*look).lists},
	{"languages", (*look).languages},
	{"versions", (*look).versions},
	{"screens", (*look).screens},
	{"unfinished", (*look).unfinished},
	{"unused", (*look).unused},
	{"copies", (*look).copies},
}

// Look reads what changed between base and head. today is where the base
// branch is now, if that has moved on: the change is held against the code it
// will be merged into, not the code it was written against.
func Look(repo gitx.Repo, base, head, today string) (*Report, error) {
	r, err := repo.Reader()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	k := &look{pages: map[string]*page{}}
	if k.was, err = r.Tree(base); err != nil {
		return nil, err
	}
	if k.now, err = r.Tree(head); err != nil {
		return nil, err
	}
	all, err := repo.Diff(base, head)
	if err != nil {
		return nil, err
	}
	if today != "" && today != base {
		t, err := r.Tree(today)
		if err != nil {
			return nil, err
		}
		var mine []string
		for _, c := range all {
			mine = append(mine, c.Path)
			if c.Old != "" {
				mine = append(mine, c.Old)
			}
		}
		k.now = t.With(k.now, mine)
	}
	k.all = all
	for _, c := range all {
		if c.Gone || c.Path == "" {
			continue
		}
		k.every = append(k.every, c)
		if product(c.Path) {
			k.changes = append(k.changes, c)
		}
	}
	rep := &Report{Files: len(k.changes)}
	for _, x := range rules {
		k.try(x.name, x.do, rep)
	}
	for _, s := range k.spread {
		if len(s.more) == 0 {
			continue
		}
		for i, f := range k.out {
			if f.Rule == s.rule && f.File == s.first && strings.Contains(f.Title, s.what) {
				k.out[i].Detail = strings.TrimSpace(f.Detail + " The same is in " + some(s.more, 4) + ".")
			}
		}
	}
	rep.Findings = k.out
	return rep, nil
}

// spread is one thing that stands in several files. A secret in three files is
// one secret, and one address of somebody's own machine is one mistake.
type spread struct {
	rule, what, first string
	more              []string
}

func (k *look) elsewhere(rule, what, file string) bool {
	if k.spread == nil {
		k.spread = map[string]*spread{}
	}
	s := k.spread[rule+" "+what]
	if s == nil || strings.HasPrefix(what, "-----") { // every private key starts like that
		k.spread[rule+" "+what] = &spread{rule, what[:min(4, len(what))], file, nil}
		return false
	}
	if s.first != file && !slices.Contains(s.more, file) {
		s.more = append(s.more, file)
	}
	return s.first != file
}

// try keeps a mistake in one rule from hiding what the others see. It is
// reported, because silence would look like a pass.
func (k *look) try(name string, do func(*look), rep *Report) {
	defer func() {
		if p := recover(); p != nil {
			rep.Blind = append(rep.Blind, fmt.Sprintf("the review of %s stopped: %v", name, p))
		}
	}()
	from := len(k.out)
	do(k)
	mine := k.out[from:]
	sort.SliceStable(mine, func(i, j int) bool {
		if mine[i].File != mine[j].File {
			return mine[i].File < mine[j].File
		}
		return mine[i].Line < mine[j].Line
	})
}

func (k *look) say(rule string, level model.Level, file string, line int, title, detail, fix string) {
	for _, f := range k.out {
		if f.Rule == rule && f.File == file && (f.Line == line || f.Title == title) {
			return
		}
	}
	k.out = append(k.out, model.Finding{Rule: rule, Level: level, File: file, Line: line, Title: title, Detail: detail, Fix: fix})
}

// open reads a file as it is now, and before as it was.
func (k *look) open(p string) *page { return k.read(k.now, "+", p) }

func (k *look) before(c gitx.Change) *page {
	if c.Old == "" {
		return &page{path: c.Path}
	}
	return k.read(k.was, "-", c.Old)
}

func (k *look) read(t *gitx.Tree, tag, p string) *page {
	if g := k.pages[tag+p]; g != nil {
		return g
	}
	g := &page{path: p, text: t.Read(p)}
	g.code, g.bones = blank(p, g.text)
	g.lines = strings.Split(g.text, "\n")
	k.pages[tag+p] = g
	return g
}

func (g *page) imports() map[string][2]string {
	if g.brings == nil {
		g.brings = imports(g.code)
	}
	return g.brings
}

func (g *page) functions() []function {
	if !g.cut {
		g.funcs, g.cut = functions(g.path, g.text), true
	}
	return g.funcs
}

// within says whether a line is part of a named function.
func (g *page) within(n int) bool {
	for _, f := range g.functions() {
		if n > f.line && n <= f.line+strings.Count(f.body, "\n") {
			return true
		}
	}
	return false
}

// Around names the function that a line of a file is in, or nothing.
func Around(p, text string, line int) string {
	if d := (&page{path: p, text: text}).around(line); d != nil {
		return d.name
	}
	return ""
}

// around finds the function a line is in: the innermost, if several are.
func (g *page) around(n int) *function {
	var in *function
	for i, f := range g.functions() {
		if n >= f.line && n <= f.line+strings.Count(f.body, "\n") && (in == nil || f.line >= in.line) {
			in = &g.funcs[i]
		}
	}
	return in
}

// tested says whether what a line reads is looked at in the next few.
func (g *page) tested(n int) bool {
	m := regexp.MustCompile(`\b(?:const|let|var)?\s*(\w+)\s*(?::[^=]+)?=`).FindStringSubmatch(g.lines[n-1])
	if m == nil {
		return false
	}
	return regexp.MustCompile(`\bif\b[^\n]*\b` + regexp.QuoteMeta(m[1]) + `\b`).MatchString(strings.Join(g.lines[n:min(n+4, len(g.lines))], "\n"))
}

func (g *page) function(name string) *function {
	for i, f := range g.functions() {
		if f.name == name {
			return &g.funcs[i]
		}
	}
	return nil
}

var reason = regexp.MustCompile(`(?i)\b(because|since|so (that|the|we|it|a|an|as)|on purpose|deliberate\w*|intentional\w*|expected|harmless|safe(ly)?|fine|best[- ]effort|optional|fatal|critical|matter|no need|falls? ?back|treat(ed|s)?|means|rather than|instead|until|already|trusted|sanitised|sanitized|never|only|must|may|can|cannot|can't|without|even if|even when|unless|otherwise|is enough|not an? (error|problem))\b`)

// explained says whether a comment on a line, or right beside it, gives a
// reason. Whoever wrote one meant what the code does. One that only says what
// the code says already is no reason.
func (g *page) explained(n int) bool {
	return reason.MatchString(g.comments(n-3, n+1))
}

// comments returns the comments between two lines, counted from 0.
func (g *page) comments(from, to int) string {
	if g.bare == nil {
		g.bare = strings.Split(g.code, "\n")
	}
	var b strings.Builder
	for i := max(from, 0); i < to && i < len(g.lines); i++ {
		if g.lines[i] == g.bare[i] {
			continue
		}
		for j := 0; j < len(g.lines[i]); j++ {
			if g.lines[i][j] != g.bare[i][j] || g.lines[i][j] == ' ' {
				b.WriteByte(g.lines[i][j])
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// added maps the new line numbers of a change, and says whether the text of a
// line was there before, only somewhere else.
type fresh struct {
	at  map[int]bool
	had map[string]bool
}

func newLines(c gitx.Change) fresh {
	f := fresh{at: map[int]bool{}, had: map[string]bool{}}
	for _, l := range c.Removed {
		f.had[strings.TrimSpace(l.Text)] = true
	}
	for _, l := range c.Added {
		if !f.had[strings.TrimSpace(l.Text)] {
			f.at[l.N] = true
		}
	}
	return f
}

// home is the folder of the package a file belongs to.
func home(t *gitx.Tree, p string) string {
	for d := path.Dir(p); ; d = path.Dir(d) {
		for _, x := range []string{"package.json", "pyproject.toml", "setup.py", "requirements.txt", "go.mod", "manage.py"} {
			if t.Has(path.Join(d, x)) {
				return d
			}
		}
		if d == "." || d == "/" {
			return "."
		}
	}
}

func inside(dir, p string) bool { return dir == "." || strings.HasPrefix(p, dir+"/") }

func plural(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	switch {
	case strings.HasSuffix(one, "y"):
		one = strings.TrimSuffix(one, "y") + "ie"
	case strings.HasSuffix(one, "s"):
		one += "e"
	}
	return fmt.Sprintf("%d %ss", n, one)
}

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
