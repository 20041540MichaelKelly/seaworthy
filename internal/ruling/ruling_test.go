// SPDX-License-Identifier: MIT

package ruling

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func git(t *testing.T, dir string, a ...string) {
	t.Helper()
	c := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=T", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, a...)...)
	if b, err := c.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %s", a, b)
	}
}

// project makes a repository out of path, contents, path, contents...
func project(t *testing.T, files ...string) string {
	t.Helper()
	d := t.TempDir()
	git(t, d, "init", "-q", "-b", "main")
	for i := 0; i < len(files); i += 2 {
		if err := put(d, files[i], []byte(files[i+1])); err != nil {
			t.Fatal(err)
		}
	}
	git(t, d, "add", "-A")
	git(t, d, "commit", "-qm", "start", "--allow-empty")
	return d
}

func draft(t *testing.T, s string) *Draft {
	t.Helper()
	d, err := ReadDraft([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// one is a draft with a single gap in src/f.ts.
func one(args, a, b string) string {
	j, _ := json.Marshal(map[string]any{"task": "T", "file": "src/f.ts", "function": "f", "gaps": []any{map[string]any{"question": "Q?", "given": "G", "args": json.RawMessage(args),
		"words": map[string]string{"true": "Yes", "refuses": "An error"}, "readings": []any{map[string]string{"says": "A", "code": a}, map[string]string{"says": "B", "code": b}}}}})
	return string(j)
}

const pkg = `{"type":"module","scripts":{"test":"node --experimental-strip-types --test"}}`

func TestOnlyRealDifferencesAreAsked(t *testing.T) {
	d := project(t, "package.json", pkg, "src/help.ts", "export const twice = (n: number): number => n * 2;\n")
	for _, c := range []struct{ name, args, a, b, dropped, saysA, saysB string }{
		{"different", `[true]`, "export const f = (x: boolean) => x;", "export const f = (x: boolean) => !x;", "", "Yes", "false"},
		{"the same", `[1]`, "export const f = (x) => x + 1;", "export const f = (x) => 1 + x;", "both versions give the same answer: 2", "", ""},
		{"the same, in another order", `[1]`, "export const f = () => ({ a: 1, b: 2 });", "export const f = () => ({ b: 2, a: 1 });", "both versions give the same answer", "", ""},
		{"both refuse", `[1]`, "export const f = () => { throw new Error('x'); };", "export const f = async () => { throw new TypeError('y'); };", "both versions give the same answer: An error", "", ""},
		{"one refuses", `[1]`, "export const f = () => { throw new Error('x'); };", "export const f = async (x) => x;", "", "An error", "1"},
		{"never the same twice", `[1]`, "export const f = () => Math.random();", "export const f = () => 1;", "gives a different answer each time", "", ""},
		{"does not run", `[1]`, "export const f = (", "export const f = () => 1;", "could not be run", "", ""},
		{"not exported", `[1]`, "const f = () => 1;", "export const f = () => 1;", "does not export a function called f", "", ""},
		{"a class nobody can compare", `[1]`, "export const f = () => new (class Price {})();", "export const f = () => 1;", "cannot be compared", "", ""},
		{"values JSON has no way to write", `[{"$":"date","v":"2026-01-02T00:00:00.000Z"}]`, "export const f = (d: Date) => new Map([['d', d.getUTCDate()]]);", "export const f = () => undefined;", "", "new Map([['d', 2]])", "undefined"},
		{"uses the code around it, and prints", `[4]`, "import { twice } from './help.ts';\nconsole.log('hello');\nexport const f = twice;", "export const f = (n) => n;", "", "8", "4"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := Try(d, draft(t, one(c.args, c.a, c.b)))
			if err != nil {
				t.Fatal(err)
			}
			g := got[0]
			if c.dropped == "" != (g.Dropped == "") || !strings.Contains(g.Dropped, c.dropped) {
				t.Fatalf("dropped %q, want %q", g.Dropped, c.dropped)
			}
			if c.dropped == "" && (g.Answers[0].In(g.Words) != c.saysA || g.Answers[1].In(g.Words) != c.saysB) {
				t.Errorf("%s, %s", g.Answers[0].In(g.Words), g.Answers[1].In(g.Words))
			}
		})
	}
	if b, _ := exec.Command("git", "-C", d, "status", "--porcelain").Output(); len(b) > 0 {
		t.Errorf("trying left something behind: %s", b)
	}
}

func TestBadDraftsAreRefused(t *testing.T) {
	good := one(`[1]`, "a", "b")
	for name, s := range map[string]string{
		"a path outside":   strings.Replace(good, "src/f.ts", "../f.ts", 1),
		"into git":         strings.Replace(good, "src/f.ts", ".git/f.ts", 1),
		"not a name":       strings.Replace(good, `"function":"f"`, `"function":"f;x"`, 1),
		"not a language":   strings.Replace(good, "src/f.ts", "src/f.py", 1),
		"a misspelt key":   strings.Replace(good, `"given"`, `"givn"`, 1),
		"no task":          strings.Replace(good, `"task":"T"`, `"task":" "`, 1),
		"no input":         strings.Replace(good, `"args":[1],`, ``, 1),
		"an empty choice":  strings.Replace(good, `"says":"B"`, `"says":""`, 1),
		"another's number": strings.Replace(good, `"says":"B"`, `"says":"[ADS-12.1] B"`, 1),
	} {
		if s == good {
			t.Fatalf("%s: nothing was changed", name)
		}
		if _, err := ReadDraft([]byte(s)); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

// rule answers a draft and saves it.
func rule(t *testing.T, dir, key, s string, picks ...string) *Set {
	t.Helper()
	d := draft(t, s)
	tried, err := Try(dir, d)
	if err != nil {
		t.Fatal(err)
	}
	var ps []Pick
	for _, p := range picks {
		ps = append(ps, Pick{Pick: p, Note: "say"})
	}
	set, _, err := Decide(key, d, tried, ps, "Mia", time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Save(dir, set); err != nil {
		t.Fatal(err)
	}
	return set
}

func state(t *testing.T, dir string) (string, []string) {
	t.Helper()
	held, restored, err := Hold(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, h := range held {
		w := "broken"
		if h.OK {
			w = "kept"
		}
		if h.By != "" {
			w = "replaced by " + h.By
		}
		out = append(out, h.ID+" "+w)
	}
	return strings.Join(out, ", "), restored
}

func TestARulingHoldsTheCodeToIt(t *testing.T) {
	d := project(t, "package.json", pkg)
	rule(t, d, "RULING-1", one(`[2]`, "export const f = (n) => n > 2;", "export const f = (n) => n >= 2;"), "b")
	see := func(want string) []string {
		t.Helper()
		got, restored := state(t, d)
		if got != want {
			t.Errorf("%s, want %s", got, want)
		}
		return restored
	}
	see("RULING-1.1 broken") // nothing is written yet
	put(d, "src/f.ts", []byte("export const f = (n: number): boolean => n >= 2;\n"))
	see("RULING-1.1 kept")
	put(d, "src/f.ts", []byte("export const f = (n: number): boolean => n > 2;\n"))
	test := filepath.Join(d, "src/f.ruling-1.test.ts")
	b, _ := os.ReadFile(test)
	os.WriteFile(test, []byte(strings.Replace(string(b), ", true)", ", false)", 1)), 0o644)
	if r := see("RULING-1.1 broken"); len(r) != 1 || r[0] != "src/f.ruling-1.test.ts" {
		t.Errorf("an edited test was not put back: %v", r)
	}
	// Decided again, the other way.
	again := strings.Replace(one(`[2]`, "export const f = (n) => n > 2;", "export const f = (n) => n >= 2;"), `"question"`, `"replaces":"RULING-1.1","question"`, 1)
	rule(t, d, "RULING-2", again, "a")
	see("RULING-1.1 replaced by RULING-2.1, RULING-2.1 kept")
	if _, err := os.Stat(test); err == nil {
		t.Error("the replaced ruling's test is still there")
	}
}

func TestAnswersThatAreNotRulings(t *testing.T) {
	d := draft(t, one(`[2]`, "a", "b"))
	tried := []Tried{{Gap: d.Gaps[0], Answers: [2]Answer{{Gives: json.RawMessage("1")}, {Gives: json.RawMessage("2")}}}}
	s, again, err := Decide("RULING-1", d, tried, []Pick{{Pick: "either"}}, "Mia", time.Now())
	if err != nil || len(s.Rulings) != 0 || len(again) != 0 || len(s.Assumed) != 1 || s.Assumed[0].Says != "A" {
		t.Errorf("%+v %v %v", s, again, err)
	}
	s, again, err = Decide("RULING-1", d, tried, []Pick{{Pick: "neither", Note: "ask Jo"}}, "Mia", time.Now())
	if err != nil || len(s.Rulings)+len(s.Assumed) != 0 || len(again) != 1 || again[0] != "Q? ask Jo" {
		t.Errorf("%+v %v %v", s, again, err)
	}
	for _, p := range [][]Pick{nil, {{Pick: "c"}}, {{Pick: "neither", Note: " "}}} {
		if _, _, err := Decide("RULING-1", d, tried, p, "Mia", time.Now()); err == nil {
			t.Errorf("%v was accepted", p)
		}
	}
}

func TestGo(t *testing.T) {
	d := project(t, "go.mod", "module example.com/x\n\ngo 1.22\n", "money/split.go", "package money\n\n// split shares cents between n people.\nfunc split(cents, n int) ([]int, error) { return nil, nil }\n")
	s := `{"task":"Share a bill","file":"money/split.go","function":"split","gaps":[
{"question":"Who pays the odd cent?","given":"$1 between 3","args":[100,3],"readings":[
 {"says":"The first","code":"func split(c, n int) ([]int, error) { return []int{34, 33, 33}, nil }"},
 {"says":"The last","code":"package money\nfunc split(c, n int) ([]int, error) { return []int{33, 33, 34}, nil }"}]},
{"question":"And between nobody?","given":"$1 between 0","args":[100,0],"readings":[
 {"says":"Nothing to pay","code":"func split(c, n int) ([]int, error) { return nil, nil }"},
 {"says":"An error","code":"import \"errors\"\nfunc split(c, n int) ([]int, error) { return nil, errors.New(\"nobody\") }"}]}]}`
	rule(t, d, "RULING-3", s, "b", "b")
	if got, _ := state(t, d); got != "RULING-3.1 broken, RULING-3.2 broken" {
		t.Error(got)
	}
	put(d, "money/split.go", []byte("package money\n\nimport \"errors\"\n\nfunc split(cents, n int) ([]int, error) {\n\tif n == 0 {\n\t\treturn nil, errors.New(\"nobody to pay\")\n\t}\n\treturn []int{33, 33, 34}, nil\n}\n"))
	if got, _ := state(t, d); got != "RULING-3.1 kept, RULING-3.2 kept" {
		t.Error(got)
	}
	if b, err := exec.Command("gofmt", "-l", d).CombinedOutput(); err != nil || len(b) > 0 {
		t.Errorf("not formatted: %s %v", b, err)
	}
}

func TestTestsSuitTheProject(t *testing.T) {
	set := func(p Place) *Set {
		return &Set{Key: "RULING-1", Task: "T", Place: p, Rulings: []Ruling{
			{N: 1, Says: "It's\nfine", Given: "g", Shown: "s", Args: []json.RawMessage{json.RawMessage(`{"a-b":1.50,"c":[null]}`)}, Answer: Answer{Gives: json.RawMessage(`{"$":"undefined"}`)}},
			{N: 2, Says: "It refuses", Given: "g", Shown: "s", Args: []json.RawMessage{}, Answer: Answer{Refuses: "no"}}}}
	}
	for _, c := range []struct {
		name, pkg string
		place     Place
		file      string
		want      []string
	}{
		{"node", pkg, Place{File: "src/f.ts", Function: "f"}, "src/f.ruling-1.test.ts", []string{"// @ts-nocheck", "from './f.ts'", `test('[RULING-1.1] It\'s fine'`, "assert.deepEqual(await f({ 'a-b': 1.50, c: [null] }), undefined)", "assert.rejects(async () => f())"}},
		{"vitest", `{"devDependencies":{"vitest":"3"}}`, Place{File: "src/f.ts", Function: "f"}, "src/f.ruling-1.test.ts", []string{"from 'vitest'", "from './f'", "toStrictEqual(undefined)", "rejects.toThrow()"}},
		{"jest, with tests kept apart", `{"scripts":{"test":"jest"}}`, Place{File: "src/a/f.js", Function: "f", Tests: "test"}, "test/f.ruling-1.test.js", []string{"from '../src/a/f.js'", "expect(await f("}},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := t.TempDir()
			put(d, "package.json", []byte(c.pkg))
			got := Tests(Disk(d), []*Set{set(c.place)})
			for _, w := range c.want {
				if !strings.Contains(got[c.file], w) {
					t.Errorf("%s has no %q:\n%s", c.file, w, got[c.file])
				}
			}
		})
	}
}

func TestTwoFunctionsOfOneName(t *testing.T) {
	d := t.TempDir()
	put(d, "package.json", []byte(pkg))
	s := &Set{Key: "RULING-1", Place: Place{Tests: "test"}, Rulings: []Ruling{
		{N: 1, Says: "a", Answer: Answer{Gives: json.RawMessage("1")}, Place: Place{File: "a/f.js", Function: "f"}},
		{N: 2, Says: "b", Answer: Answer{Gives: json.RawMessage("2")}, Place: Place{File: "b/f.js", Function: "f"}}}}
	put(d, "a/f.js", []byte("export const f = () => 1;"))
	put(d, "b/f.js", []byte("export const f = () => 2;"))
	if _, err := Save(d, s); err != nil {
		t.Fatal(err)
	}
	if got, _ := state(t, d); got != "RULING-1.1 kept, RULING-1.2 kept" {
		t.Error(got)
	}
}

func TestNumbersAreNotUsedTwice(t *testing.T) {
	d := project(t, "package.json", pkg)
	git(t, d, "checkout", "-q", "-b", "other")
	put(d, ".precedent/RULING-6.json", []byte("{}"))
	git(t, d, "add", "-A")
	git(t, d, "commit", "-qm", "x")
	git(t, d, "checkout", "-q", "main")
	if n := Next(d); n != 7 {
		t.Errorf("next is %d", n)
	}
}

func TestThePageIsAnsweredOnceByItsReader(t *testing.T) {
	saved := 0
	at := make(chan string, 1)
	end := make(chan error, 1)
	go func() {
		end <- Ask(context.Background(), "</script><script>alert(1)</script>", []Card{{Question: "Q?", Options: []Option{{Pick: "a"}, {Pick: "b"}}}}, "", "", func(u string) { at <- u },
			func([]Pick) (Said, error) { saved++; return Said{Title: "Saved"}, nil })
	}()
	u := <-at
	get := func(url, host string) (int, string) {
		r, _ := http.NewRequest("GET", url, nil)
		r.Host = host
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	post := func(body string) int {
		res, err := http.Post(u+"answer", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if c, b := get(u, ""); c != 200 || strings.Contains(b, "<script>alert") {
		t.Errorf("page: %d, or a task can run script", c)
	}
	if c, _ := get(u[:strings.LastIndex(strings.TrimSuffix(u, "/"), "/")+1], ""); c != 404 {
		t.Errorf("without its secret the page answers %d", c)
	}
	if c, _ := get(u, "evil.example"); c != 403 {
		t.Errorf("under another name the page answers %d", c)
	}
	for _, bad := range []string{`[]`, `[{"pick":""}]`, `[{"pick":"neither"}]`, `x`} {
		if c := post(bad); c != 400 {
			t.Errorf("%s: %d", bad, c)
		}
	}
	if c := post(`[{"pick":"a"}]`); c != 200 || saved != 1 {
		t.Errorf("answer: %d, saved %d times", c, saved)
	}
	if err := <-end; err != nil {
		t.Error(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Ask(ctx, "T", nil, "", "", func(string) {}, nil); err == nil {
		t.Error("silence was taken for an answer")
	}
}
