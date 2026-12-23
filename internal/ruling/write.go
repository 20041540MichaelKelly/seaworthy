// SPDX-License-Identifier: MIT

package ruling

import (
	"encoding/json"
	"fmt"
	"go/format"
	"path"
	"regexp"
	"sort"
	"strings"
)

// Runner is a test framework a ruling's test can be written for.
type Runner string

const (
	NodeTest Runner = "node"
	Vitest   Runner = "vitest"
	Jest     Runner = "jest"
	GoTest   Runner = "go"
)

// Home finds the project a file belongs to, and how that project runs tests.
func Home(t Tree, file string) (dir string, r Runner) {
	want := "package.json"
	if strings.HasSuffix(file, ".go") {
		want = "go.mod"
	}
	for d := path.Dir(file); ; d = path.Dir(d) {
		b, ok := t.Show(path.Join(d, want))
		if ok && want == "go.mod" {
			return d, GoTest
		}
		if ok {
			var pkg struct {
				Scripts                       map[string]string
				Dependencies, DevDependencies map[string]string
			}
			json.Unmarshal(b, &pkg)
			for _, r := range []Runner{Vitest, Jest} {
				n := string(r)
				if pkg.DevDependencies[n] != "" || pkg.Dependencies[n] != "" || regexp.MustCompile(`\b`+n+`\b`).MatchString(pkg.Scripts["test"]) {
					return d, r
				}
			}
			if pkg.Scripts["test"] != "" || d == "." {
				return d, NodeTest
			}
		}
		if d == "." || d == "/" {
			if want == "go.mod" {
				return ".", GoTest
			}
			return ".", NodeTest
		}
	}
}

// TestFile is where a ruling's test goes.
func (s *Set) TestFile(p Place) string {
	n, dir := number(s.Key), path.Dir(p.File)
	if strings.HasSuffix(p.File, ".go") {
		return path.Join(dir, fmt.Sprintf("ruling_%d_test.go", n))
	}
	if p.Tests != "" {
		dir = p.Tests
	}
	ext := path.Ext(p.File)
	return path.Join(dir, strings.TrimSuffix(path.Base(p.File), ext)+fmt.Sprintf(".ruling-%d.test%s", n, ext))
}

// Tests writes the tests for every ruling still in force: path to contents.
func Tests(t Tree, sets []*Set) map[string]string {
	ended, out := Ended(sets), map[string]string{}
	for _, s := range sets {
		by := map[string][]Ruling{}
		for _, r := range s.Rulings {
			if ended[s.ID(r)] == "" {
				f := s.TestFile(s.At(r))
				by[f] = append(by[f], r)
			}
		}
		for f, rs := range by {
			if strings.HasSuffix(f, ".go") {
				out[f] = s.goTest(t, rs)
			} else {
				out[f] = s.jsTest(t, f, rs)
			}
		}
	}
	return out
}

const note = "Written by `seaworthy rule` from %s/%s.json. Edits here are put back:\n// if the ruling is wrong, a person has to make a new one that replaces it."

func (s *Set) jsTest(t Tree, file string, rs []Ruling) string {
	_, runner := Home(t, s.At(rs[0]).File)
	var b strings.Builder
	ts := regexp.MustCompile(`\.[cm]?tsx?$`).MatchString(file)
	if ts {
		b.WriteString("// @ts-nocheck\n")
	}
	fmt.Fprintf(&b, "// "+note+"\n", Dir, s.Key)
	switch runner {
	case Vitest:
		b.WriteString("import { expect, test } from 'vitest';\n")
	case NodeTest:
		b.WriteString("import { test } from 'node:test';\nimport assert from 'node:assert/strict';\n")
	}
	from, local, taken := map[string][]string{}, map[string]string{}, map[string]bool{}
	var files []string
	for _, r := range rs {
		p := s.At(r)
		k := p.File + " " + p.Function
		if local[k] != "" {
			continue
		}
		if from[p.File] == nil {
			files = append(files, p.File)
		}
		name, as := p.Function, p.Function
		for i := 2; taken[name]; i++ { // two files can each have a function of this name
			name = fmt.Sprintf("%s%d", p.Function, i)
			as = p.Function + " as " + name
		}
		taken[name], local[k] = true, name
		from[p.File] = append(from[p.File], as)
	}
	for _, f := range files {
		way := relative(path.Dir(file), f)
		if runner != NodeTest {
			way = regexp.MustCompile(`\.tsx?$`).ReplaceAllString(way, "")
		}
		fmt.Fprintf(&b, "import { %s } from '%s';\n", strings.Join(from[f], ", "), way)
	}
	for _, r := range rs {
		var args []string
		for _, a := range r.Args {
			args = append(args, js(a))
		}
		p := s.At(r)
		call := local[p.File+" "+p.Function] + "(" + strings.Join(args, ", ") + ")"
		fmt.Fprintf(&b, "\ntest(%s, async () => {\n  // %s: %s\n", quote("["+s.ID(r)+"] "+r.Says), oneLine(r.Given), oneLine(r.Shown))
		switch {
		case r.Refuses != "" && runner == NodeTest:
			fmt.Fprintf(&b, "  await assert.rejects(async () => %s);\n", call)
		case r.Refuses != "":
			fmt.Fprintf(&b, "  await expect((async () => %s)()).rejects.toThrow();\n", call)
		case runner == NodeTest:
			fmt.Fprintf(&b, "  assert.deepEqual(await %s, %s);\n", call, js(r.Gives))
		default:
			fmt.Fprintf(&b, "  expect(await %s).toStrictEqual(%s);\n", call, js(r.Gives))
		}
		b.WriteString("});\n")
	}
	return b.String()
}

func (s *Set) goTest(t Tree, rs []Ruling) string {
	p := s.At(rs[0])
	dir, pkg := path.Dir(p.File), ""
	look := append([]string{path.Base(p.File)}, t.List(dir)...)
	for _, f := range look {
		if pkg != "" || !strings.HasSuffix(f, ".go") || strings.HasSuffix(f, "_test.go") {
			continue
		}
		if b, ok := t.Show(path.Join(dir, f)); ok {
			pkg = strings.TrimPrefix(packageLine.FindString(string(b)), "package ")
		}
	}
	if pkg = strings.TrimSpace(pkg); pkg == "" {
		if pkg = regexp.MustCompile(`\W`).ReplaceAllString(path.Base(dir), ""); pkg == "" {
			pkg = "main"
		}
	}
	name := fmt.Sprintf("ruling%d", number(s.Key))
	var b strings.Builder
	fmt.Fprintf(&b, "// "+note+"\n\npackage %s\n\nimport (\n\t\"bytes\"\n\t\"encoding/json\"\n\t\"fmt\"\n\t\"reflect\"\n\t\"strings\"\n\t\"testing\"\n)\n", Dir, s.Key, pkg)
	for _, r := range rs {
		a, _ := json.Marshal(r.Args)
		want, refuse := string(tidy(r.Gives)), r.Refuses != ""
		if refuse {
			want = ""
		}
		fmt.Fprintf(&b, "\n// %s\nfunc TestRULING_%d_%d(t *testing.T) {\n\t// %s: %s\n\t%sHolds(t, %s, %s, %s, %t)\n}\n", oneLine(r.Says), number(s.Key), r.N, oneLine(r.Given), oneLine(r.Shown), name, s.At(r).Function, raw(string(tidy(a))), raw(want), refuse)
	}
	fmt.Fprintf(&b, `
func %[1]sHolds(t *testing.T, fn any, args, want string, refuses bool) {
	t.Helper()
	got, no, err := %[1]sCall(fn, args)
	if err != nil {
		t.Fatal(err)
	}
	switch {
	case refuses && no == "":
		t.Fatalf("gave %%s, and the ruling is that it refuses", got)
	case !refuses && no != "":
		t.Fatalf("refused with %%q, and the ruling is %%s", strings.TrimSpace(no), want)
	}
	var a, b any
	if !refuses && (json.Unmarshal([]byte(got), &a) != nil || json.Unmarshal([]byte(want), &b) != nil || !reflect.DeepEqual(a, b)) {
		t.Fatalf("gave %%s, and the ruling is %%s", got, want)
	}
}

%[2]s`, name, strings.ReplaceAll(callGo, "CALL", name+"Call"))
	if tidy, err := format.Source([]byte(b.String())); err == nil {
		return string(tidy)
	}
	return b.String()
}

// relative is the way from a folder to a file, as an import says it.
func relative(dir, file string) string {
	a, b := split(dir), split(file)
	for len(a) > 0 && len(b) > 1 && a[0] == b[0] {
		a, b = a[1:], b[1:]
	}
	up := strings.Repeat("../", len(a))
	if up == "" {
		up = "./"
	}
	return up + strings.Join(b, "/")
}

func split(p string) []string {
	if p = path.Clean(p); p == "." {
		return nil
	}
	return strings.Split(p, "/")
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func raw(s string) string {
	if strings.ContainsAny(s, "`\r") {
		return string(encode(s))
	}
	return "`" + s + "`"
}

func quote(s string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`, "\n", " ", "\r", " ", "\u2028", " ", "\u2029", " ").Replace(s) + "'"
}

// js writes a stored value as JavaScript.
func js(b json.RawMessage) string {
	var v any
	if json.Unmarshal(tidy(b), &v) != nil {
		return string(b)
	}
	return literal(v, b)
}

func literal(v any, was json.RawMessage) string {
	switch x := v.(type) {
	case []any:
		var raw []json.RawMessage
		json.Unmarshal(was, &raw)
		var out []string
		for i := range x {
			out = append(out, literal(x[i], raw[i]))
		}
		return "[" + strings.Join(out, ", ") + "]"
	case map[string]any:
		var raw map[string]json.RawMessage
		json.Unmarshal(was, &raw)
		if k, ok := x["$"].(string); ok {
			s, _ := x["v"].(string)
			switch k {
			case "undefined":
				return "undefined"
			case "number":
				return map[string]string{"NaN": "NaN", "Infinity": "Infinity", "-Infinity": "-Infinity"}[s]
			case "bigint":
				return regexp.MustCompile(`[^\d-]`).ReplaceAllString(s, "") + "n"
			case "date":
				return "new Date(" + quote(s) + ")"
			case "map":
				return "new Map(" + js(raw["v"]) + ")"
			case "set":
				return "new Set(" + js(raw["v"]) + ")"
			}
		}
		var out []string
		var ks []string
		for k := range x {
			ks = append(ks, k)
		}
		sort.Strings(ks)
		for _, k := range ks {
			n := k
			if !jsName.MatchString(k) || k == "__proto__" {
				n = quote(k)
			}
			out = append(out, n+": "+literal(x[k], raw[k]))
		}
		if len(out) == 0 {
			return "{}"
		}
		return "{ " + strings.Join(out, ", ") + " }"
	case string:
		if strings.ContainsAny(x, "\n\r\u2028\u2029") {
			return string(encode(x))
		}
		return quote(x)
	}
	return string(tidy(was)) // numbers keep every digit
}

// Plain shows a stored value to a person.
func Plain(b json.RawMessage) string { return js(b) }
