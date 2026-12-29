// SPDX-License-Identifier: MIT

package main

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/tools"
)

// Under test this program is the test itself, which must not start another.
func TestMain(m *testing.M) {
	fetch = func(string) {}
	os.Exit(m.Run())
}

// project is a repository with a main branch, and stand-ins for the tools.
type project struct {
	*testing.T
	dir string
}

func newProject(t *testing.T, files ...string) project {
	t.Setenv("SEAWORTHY_HOME", t.TempDir())
	t.Setenv("CLAUDE_CODE_REMOTE", "")
	t.Setenv("SSH_CONNECTION", "")
	p := project{t, t.TempDir()}
	p.git("init", "-q", "-b", "main")
	p.git("config", "user.email", "ana@example.com")
	p.git("config", "user.name", "Ana")
	p.write("app.py", "x = 1\n")
	for _, f := range files {
		p.write(f, "{}")
	}
	p.git("add", "-A")
	p.git("commit", "-q", "-m", "one")
	bin := t.TempDir()
	for name, does := range map[string]string{
		"CUSTOMS":    `echo '{"findings":[]}'`,
		"WATERTIGHT": `echo x >> ` + bin + `/ran; while [ $# -gt 0 ]; do [ "$1" = --out ] && out=$2; shift; done; cp ` + bin + `/verdict "$out/report.json"`,
		"EXHIBIT":    `echo '[]'`,
	} {
		f := filepath.Join(bin, strings.ToLower(name))
		if err := os.WriteFile(f, []byte("#!/bin/sh\n"+does+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("SEAWORTHY_"+name, f)
	}
	os.WriteFile(filepath.Join(bin, "osv"), []byte("{}"), 0o644)
	t.Setenv("SEAWORTHY_OSV_FILE", filepath.Join(bin, "osv"))
	t.Setenv("BIN", bin)
	t.Setenv("TMPDIR", t.TempDir())
	p.tests(true)
	return p
}

func (p project) tests(pass bool) {
	b := `{"verdict":"pass","gates":[]}`
	if !pass {
		b = `{"verdict":"fail","gates":[{"id":"mutation","status":"fail","title":"t","failures":[{"what":"Tests still pass when this line is broken","path":"app.py","line":1}]}]}`
	}
	os.WriteFile(filepath.Join(os.Getenv("BIN"), "verdict"), []byte(b), 0o644)
}

func (p project) checks() int {
	b, _ := os.ReadFile(filepath.Join(os.Getenv("BIN"), "ran"))
	return strings.Count(string(b), "x")
}

func (p project) git(a ...string) {
	p.Helper()
	if b, err := exec.Command("git", append([]string{"-C", p.dir}, a...)...).CombinedOutput(); err != nil {
		p.Fatalf("%v: %s", a, b)
	}
}

func (p project) write(name, text string) {
	f := filepath.Join(p.dir, name)
	os.MkdirAll(filepath.Dir(f), 0o755)
	if err := os.WriteFile(f, []byte(text), 0o644); err != nil {
		p.Fatal(err)
	}
}

func (p project) commit(text string) {
	p.write("app.py", text)
	p.git("commit", "-qam", text)
}

// hook runs one the way Claude Code does, and returns what each side would see.
func (p project) hook(name string, more map[string]any) (code int, out, errs string) {
	p.Helper()
	in := map[string]any{"session_id": "s-1", "cwd": p.dir}
	for k, v := range more {
		in[k] = v
	}
	b, _ := json.Marshal(in)
	read := func(f **os.File) func() string {
		old := *f
		tmp, _ := os.CreateTemp(p.TempDir(), "")
		*f = tmp
		return func() string { *f = old; tmp.Seek(0, 0); b, _ := io.ReadAll(tmp); return string(b) }
	}
	given, _ := os.CreateTemp(p.TempDir(), "")
	given.Write(b)
	given.Seek(0, 0)
	was := os.Stdin
	os.Stdin = given
	o, e := read(&os.Stdout), read(&os.Stderr)
	code, err := hookCmd([]string{name})
	os.Stdin = was
	out, errs = o(), e()
	if err != nil {
		p.Fatalf("%s: %v", name, err)
	}
	return
}

func TestClaudeIsToldWhatToDoWithoutBeingAsked(t *testing.T) {
	p := newProject(t)
	_, say, _ := p.hook("start", nil)
	if !strings.Contains(say, "offer in one sentence") || strings.Contains(say, "precedent") || strings.Contains(say, "checked in the background once") {
		t.Errorf("not switched on, and nothing to rule on: %s", say)
	}
	p.write("a.ts", "") // not committed yet, and it still counts
	if _, say, _ = p.hook("start", nil); !strings.Contains(say, "seaworthy:precedent") {
		t.Errorf("there is TypeScript here: %s", say)
	}
	for prompt, want := range map[string]bool{"cap how often an ad is shown": true, "thanks": false, "/compact and keep the plan please": false, "<task-notification> one two three four": false} {
		if _, say, _ := p.hook("prompt", map[string]any{"prompt": prompt}); (say != "") != want {
			t.Errorf("%q: %q", prompt, say)
		}
	}
	// Turned down once, it does not come up again.
	was, _ := os.Getwd()
	defer os.Chdir(was)
	os.Chdir(p.dir)
	if _, err := initRepo([]string{"--no"}); err != nil {
		t.Fatal(err)
	}
	if _, say, _ = p.hook("start", nil); strings.Contains(say, "offer") {
		t.Errorf("asked again: %s", say)
	}
	p.write("seaworthy.json", "{}")
	if _, say, _ = p.hook("start", nil); !strings.Contains(say, "checked in the background once") || strings.Contains(say, "offer") {
		t.Errorf("switched on: %s", say)
	}
	if code, say, _ := p.hook("start", map[string]any{"cwd": t.TempDir()}); code != 0 || say != "" {
		t.Errorf("spoke up outside a repository: %s", say)
	}
}

func TestACommitIsCheckedByItself(t *testing.T) {
	p := newProject(t, "seaworthy.json")
	p.hook("start", nil)
	quiet := func(why string, n int) {
		t.Helper()
		if code, out, errs := p.hook("watch", nil); code != 0 || out != "" || errs != "" || p.checks() != n {
			t.Errorf("%s: exit %d, %d checks, %s%s", why, code, p.checks(), out, errs)
		}
	}
	quiet("nothing is committed", 0)
	p.git("switch", "-qc", "feature")
	p.commit("x = 2\n")
	quiet("a good commit", 1)
	if _, out, _ := p.hook("prompt", map[string]any{"prompt": "ok"}); !strings.Contains(out, "Seaworthy checked commit") || !strings.Contains(out, "Ready on its own") {
		t.Errorf("the good news did not arrive: %q", out)
	}
	if _, out, _ := p.hook("prompt", map[string]any{"prompt": "ok"}); out != "" {
		t.Errorf("said twice: %s", out)
	}
	quiet("the same commit again", 1)
	if left, _ := filepath.Glob(filepath.Join(os.TempDir(), "seaworthy-*")); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}

	// One that needs work wakes Claude, and gives up asking after three goes.
	p.tests(false)
	for i := 0; i < mostWakes; i++ {
		p.commit("x = 1" + strings.Repeat("0", i) + "\n")
		if code, _, errs := p.hook("watch", nil); code != 2 || !strings.Contains(errs, "app.py:1") || !strings.Contains(errs, "do not skip, delete or loosen") {
			t.Fatalf("go %d: %d %s", i+1, code, errs)
		}
	}
	p.commit("x = 5\n")
	if code, _, errs := p.hook("watch", nil); code != 2 || !strings.Contains(errs, "sent back 3 times") || strings.Contains(errs, "Fix this now") {
		t.Errorf("did not hand over to the person: %d %s", code, errs)
	}
	p.commit("x = 55\n")
	if code, _, _ := p.hook("watch", nil); code != 0 {
		t.Error("kept going")
	}
	p.tests(true)
	p.commit("x = 6\n")
	p.hook("watch", nil)
	p.tests(false)
	p.commit("x = 7\n")
	if code, _, _ := p.hook("watch", nil); code != 2 {
		t.Error("did not start counting again once it was right")
	}
	// Whether the rules may change is for a person, so it is passed on and nobody is woken.
	p.tests(true)
	p.write("seaworthy.json", `{"checks":{"tests":"off"}}`)
	p.git("commit", "-qam", "loosen")
	n := p.checks()
	quiet("it edits the rules", n+1)
	if _, out, _ := p.hook("prompt", nil); !strings.Contains(out, "For the person to look at") || !strings.Contains(out, "edits the rules") {
		t.Errorf("the person does not hear of it: %s", out)
	}
	n++
	t.Setenv("SEAWORTHY_AUTO", "off")
	p.commit("x = 8\n")
	quiet("switched off", n)
}

func TestNobodyElsesWorkIsChecked(t *testing.T) {
	p := newProject(t, "seaworthy.json")
	p.git("switch", "-qc", "old")
	t.Setenv("GIT_COMMITTER_DATE", time.Now().Add(-48*time.Hour).Format(time.RFC3339))
	p.commit("x = 2\n")
	os.Unsetenv("GIT_COMMITTER_DATE")
	p.hook("start", nil)
	for why, do := range map[string]func(){
		"made before the session": func() {},
		"made by someone else": func() {
			t.Setenv("GIT_COMMITTER_EMAIL", "ben@example.com")
			p.commit("x = 3\n")
			os.Unsetenv("GIT_COMMITTER_EMAIL")
		},
	} {
		do()
		if code, out, errs := p.hook("watch", nil); code != 0 || out+errs != "" || p.checks() != 0 {
			t.Errorf("%s: %d %s%s", why, code, out, errs)
		}
	}
	// Nor is anything run where nobody has switched it on.
	q := newProject(t)
	q.hook("start", nil)
	q.git("switch", "-qc", "feature")
	q.commit("x = 2\n")
	if code, out, errs := q.hook("watch", nil); code != 0 || out+errs != "" || q.checks() != 0 {
		t.Errorf("not switched on: %d %s%s", code, out, errs)
	}
}

func TestThePluginBringsTheExhibitItWasTestedWith(t *testing.T) {
	b, err := os.ReadFile("../../.claude-plugin/marketplace.json")
	if err != nil {
		t.Fatal(err)
	}
	if want := tools.Lock()["exhibit"].Commit; !strings.Contains(string(b), want) {
		t.Errorf("the marketplace does not offer Exhibit at %s, the commit in tools.lock.json", want)
	}
}

const draft = `{"task":"Cap it","file":"cap.mjs","function":"cap","gaps":[{"question":"What happens at the limit?","given":"3 of 3","args":[3],"words":{"true":"Show it","false":"Stop"},
"readings":[{"says":"The third is the last","code":"export const cap = (n) => n < 3;"},{"says":"A fourth is allowed","code":"export const cap = (n) => n < 4;"}]}]}`

func TestAPersonFarAwayIsAskedInTheChat(t *testing.T) {
	p := newProject(t)
	p.write("cap.mjs", "")
	p.write("package.json", `{"scripts":{"test":"node --test"}}`)
	f := filepath.Join(t.TempDir(), "draft.json")
	os.WriteFile(f, []byte(draft), 0o644)
	t.Setenv("CLAUDE_CODE_REMOTE", "true")
	if code, err := ruleCmd([]string{"--repo", p.dir, f}); code != 0 || err != nil {
		t.Fatal(code, err)
	}
	at := filepath.Join(p.dir, ".precedent", "RULING-1.json")
	if _, err := os.Stat(at); err == nil {
		t.Fatal("saved a ruling before anyone answered")
	}
	for _, bad := range [][]string{{"--picked", "a", "--picked", "b"}, {"--picked", "neither"}, {"--picked", "yes"}} {
		if _, err := ruleCmd(append(append([]string{"--repo", p.dir}, bad...), f)); err == nil {
			t.Errorf("took %v for an answer", bad)
		}
	}
	if code, err := ruleCmd([]string{"--repo", p.dir, f, "--picked", "b"}); code != 0 || err != nil {
		t.Fatal(code, err)
	}
	b, _ := os.ReadFile(at)
	for _, want := range []string{`"says": "A fourth is allowed"`, `"asked": "in the chat"`, `"by": "Ana"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("no %s in %s", want, b)
		}
	}
	if code, _, errs := p.hook("stop", nil); code != 2 || !strings.Contains(errs, "A fourth is allowed") {
		t.Errorf("let Claude finish with the ruling broken: %d %s", code, errs)
	}
	if code, _, _ := p.hook("stop", map[string]any{"stop_hook_active": true}); code != 0 {
		t.Error("held it up twice")
	}
}

// What takes seconds comes first, and is said once.
func TestTheQuickLookGoesFirst(t *testing.T) {
	p := newProject(t, "seaworthy.json")
	p.hook("start", nil)
	p.write("find.js", "exports.find = (db, id) => db.query(`select * from users where id = ${id}`);\n")
	p.git("add", "-A")
	p.git("checkout", "-q", "-b", "mine")
	p.git("commit", "-q", "-m", "find")
	code, _, say := p.hook("watch", nil)
	if code != 2 || !strings.Contains(say, "review: Builds a database query out of text") || !strings.Contains(say, "(find.js:1)") || !strings.Contains(say, "give the reason in a comment on that line") || !strings.Contains(say, "tests have not been run yet") {
		t.Errorf("code %d: %s", code, say)
	}
	if n := p.checks(); n != 0 {
		t.Errorf("its tests were run %d times on code that is about to change", n)
	}
	// Claude has been told. If it leaves that as it is, the rest goes on, and a person hears of it.
	p.commit("x = 2\n")
	if code, _, say = p.hook("watch", nil); code != 0 || p.checks() != 1 {
		t.Errorf("the second time: code %d, %d runs: %s", code, p.checks(), say)
	}
	if _, say, _ = p.hook("prompt", map[string]any{"prompt": "thanks"}); !strings.Contains(say, "For the person to look at") || !strings.Contains(say, "Builds a database query out of text") {
		t.Errorf("a person does not hear of it: %s", say)
	}
	// The same thing somewhere else is new.
	p.write("more.js", "exports.more = (db, id) => db.query(`select * from users where id = ${id}`);\n")
	p.git("add", "-A")
	p.git("commit", "-q", "-m", "more")
	if code, _, say = p.hook("watch", nil); code != 2 || !strings.Contains(say, "(more.js:1)") || strings.Contains(strings.Split(say, "For the person")[0], "find.js") {
		t.Errorf("another one: code %d: %s", code, say)
	}
}

func TestQuickRunsNothing(t *testing.T) {
	p := newProject(t, "seaworthy.json")
	p.git("checkout", "-q", "-b", "mine")
	p.write("key.js", "exports.key = 'AK"+"IAQWERTYUIOPASDFGH';\n")
	p.git("add", "-A")
	p.git("commit", "-q", "-m", "key")
	t.Setenv("GITHUB_ACTIONS", "true")
	read, write, _ := os.Pipe()
	was := os.Stdout
	os.Stdout = write
	code, err := check([]string{"--repo", p.dir, "--quick"})
	os.Stdout = was
	write.Close()
	b, _ := io.ReadAll(read)
	if err != nil || code != 1 || p.checks() != 0 {
		t.Errorf("code %d, %d runs, %v: %s", code, p.checks(), err, b)
	}
	if say := string(b); !strings.Contains(say, "::error file=key.js,line=1,title=Seaworthy%3A Holds an AWS key") || !strings.Contains(say, "This was the quick look") {
		t.Errorf("%s", say)
	}
}
