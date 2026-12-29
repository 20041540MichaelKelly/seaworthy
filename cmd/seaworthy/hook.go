// SPDX-License-Identifier: MIT

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/gitx"
	"github.com/20041540MichaelKelly/seaworthy/internal/model"
	"github.com/20041540MichaelKelly/seaworthy/internal/planner"
	"github.com/20041540MichaelKelly/seaworthy/internal/policy"
	"github.com/20041540MichaelKelly/seaworthy/internal/render"
	"github.com/20041540MichaelKelly/seaworthy/internal/tools"
)

// ---- What Claude Code runs by itself ----
//
// The plugin calls these; nobody types them. "start" and "prompt" tell Claude
// what is expected of it, "stop" holds it to what a person ruled, and "watch"
// checks each commit it makes, in the background.

type event struct {
	Session string `json:"session_id"`
	Cwd     string `json:"cwd"`
	Prompt  string `json:"prompt"`
	Active  bool   `json:"stop_hook_active"`
}

// mostWakes is how often one branch may be sent back in one session. After
// that it is for a person to say what happens next.
const mostWakes = 3

func hookCmd(args []string) (int, error) {
	if len(args) != 1 {
		return 2, errors.New("this is for the Claude Code plugin: seaworthy hook start|prompt|stop|watch")
	}
	var in event
	json.NewDecoder(io.LimitReader(os.Stdin, 8<<20)).Decode(&in)
	if in.Cwd == "" {
		in.Cwd = "."
	}
	root, err := top(in.Cwd)
	if err != nil {
		return 0, nil // not a repository, so none of its business
	}
	switch args[0] {
	case "start":
		return 0, hookStart(root, in)
	case "prompt":
		return 0, hookPrompt(root, in)
	case "stop":
		return heldTo(root, in.Active)
	case "watch":
		return watch(root, in)
	}
	return 2, fmt.Errorf("no hook called %q", args[0])
}

// switchedOn says whether this repository has asked for more than rulings.
// Checking runs the project's own code, so it never starts uninvited.
func switchedOn(root string) bool {
	if _, err := os.Stat(filepath.Join(root, policy.File)); err == nil {
		return true
	}
	b := trunk(root)
	if b == "" {
		return false
	}
	_, ok := (gitx.Repo{Dir: root}).Show(b, policy.File)
	return ok
}

// notes is where the hooks keep what they need to remember about a repository.
func notes(root string) (string, error) {
	d, err := lastDir(root, "hooks")
	if err != nil {
		return "", err
	}
	return d, os.MkdirAll(d, 0o700)
}

const askFirst = "If a request for new or changed behaviour leaves something open that the person, or a customer, would notice, use the seaworthy:precedent skill before you write any code. Do it without being asked. If nothing is open, start work and say nothing about this."

func hookStart(root string, in event) error {
	d, err := notes(root)
	if err != nil {
		return err
	}
	if f := began(d, in.Session); f != "" {
		if _, err := os.Stat(f); err != nil { // coming back to a session does not restart it
			os.WriteFile(f, nil, 0o600)
		}
	}
	old, _ := filepath.Glob(filepath.Join(d, "session-*"))
	for _, f := range old {
		if st, err := os.Stat(f); err == nil && time.Since(st.ModTime()) > 30*24*time.Hour {
			os.Remove(f)
		}
	}
	var say []string
	if ruleable(root) {
		say = append(say, askFirst)
	}
	switch _, no := os.Stat(filepath.Join(d, "declined")); {
	case switchedOn(root):
		say = append(say,
			"Each commit you make is checked in the background once you finish your turn. You are woken only if it needs work, with a list. Fix the code and commit again to the same branch; that is checked too. Never skip, delete or loosen a test, a ruling or an Exhibit case to get past it.",
			"Every pull request is judged on GitHub as it is opened and changed. Nothing here merges anything, and you should not either unless the person asks you to.")
		fetch(d)
	case no != nil: // nobody has turned it down
		say = append(say, "Seaworthy can also check every commit made here in the background, and judge every pull request on GitHub, but it is not switched on in this repository. Once, when you finish a piece of work here, offer in one sentence to switch it on. If they agree, run `seaworthy init`, commit what it writes on a branch of its own or with the work, and pass on what it lists for a person to do. If they do not want it, run `seaworthy init --no` and do not bring it up again.")
	}
	if len(say) == 0 {
		return nil
	}
	fmt.Printf("Seaworthy works by itself in this repository. The person does not type commands for it, so never ask them to.\n- %s\n", strings.Join(say, "\n- "))
	return nil
}

func began(dir, session string) string {
	id := regexp.MustCompile(`[^\w-]`).ReplaceAllString(session, "")
	if id == "" {
		return ""
	}
	return filepath.Join(dir, "session-"+id)
}

// fetch gets the tools ready behind the scenes, so the first check does not wait for them.
var fetch = func(dir string) {
	missing := false
	for _, n := range tools.Names() {
		if _, err := tools.Command(n); err != nil && !tools.Overridden(n) {
			missing = true
		}
	}
	self, err := os.Executable()
	if !missing || err != nil {
		return
	}
	log, err := os.Create(filepath.Join(dir, "setup.log"))
	if err != nil {
		return
	}
	defer log.Close()
	c := exec.Command(self, "setup")
	c.Stdout, c.Stderr = log, log
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if c.Start() == nil {
		c.Process.Release()
	}
}

// ruleable says whether there is code here that Precedent can work with.
func ruleable(root string) bool {
	args := []string{"ls-files", "-c", "-o", "--exclude-standard", "--"}
	for _, x := range []string{"js", "mjs", "cjs", "jsx", "ts", "mts", "cts", "tsx", "go"} {
		args = append(args, "*."+x)
	}
	out, err := (gitx.Repo{Dir: root}).Git(args...)
	return err == nil && out != ""
}

// hookPrompt passes on how the last commit did, and repeats the one instruction
// that is easily forgotten in a long session.
func hookPrompt(root string, in event) error {
	d, err := notes(root)
	if err != nil {
		return err
	}
	if b, err := os.ReadFile(news(d, in.Session)); err == nil && os.Remove(news(d, in.Session)) == nil {
		fmt.Printf("%s\n", b)
	}
	p := strings.TrimSpace(in.Prompt)
	if len(strings.Fields(p)) >= 4 && !strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "<") && ruleable(root) {
		fmt.Println("Seaworthy: " + askFirst)
	}
	return nil
}

// news is where a result waits when it is not worth waking Claude for.
func news(dir, session string) string { return began(dir, session) + "-news" }

// trunk is the branch that work here ends up on, as last fetched.
func trunk(root string) string {
	r := gitx.Repo{Dir: root}
	if b, err := r.Git("symbolic-ref", "-q", "--short", "refs/remotes/origin/HEAD"); err == nil && b != "" {
		return b
	}
	for _, b := range []string{"origin/main", "origin/master", "main", "master"} {
		if _, err := r.SHA(b); err == nil {
			return b
		}
	}
	return ""
}

// made says whether the commit was made here, in this session. Reading an old
// branch, or pulling someone else's work, is not a reason to run anything.
func made(root, dir string, in event) bool {
	r := gitx.Repo{Dir: root}
	from := time.Now().Add(-time.Hour)
	if st, err := os.Stat(began(dir, in.Session)); err == nil {
		from = st.ModTime()
	}
	who, err := r.Git("log", "-1", "--format=%ct %ce")
	if err != nil {
		return false
	}
	var at int64
	fmt.Sscan(who, &at)
	_, by, _ := strings.Cut(who, " ")
	me, _ := r.Git("config", "user.email")
	return at >= from.Unix() && (me == "" || strings.EqualFold(by, me))
}

type tally struct {
	Head, Branch, Session string
	Wakes                 int
	Nudged                bool     // told to write a case, which is said once
	Told                  []string // what a review pointed out, which is said once too
}

// told is how a finding is remembered. Its line is left out, because that moves.
func told(f model.Finding) string { return f.Rule + "\x00" + f.File + "\x00" + f.Title }

func (t *tally) heard(f model.Finding) bool {
	for _, x := range t.Told {
		if x == told(f) {
			return true
		}
	}
	return false
}

// sendsBack says whether the quick look alone gives Claude something to do.
func (t *tally) sendsBack(pr *model.PR) bool {
	for _, f := range append(pr.Problems(model.Block), pr.Problems(model.Warn)...) {
		if f.Check == "review" && !t.heard(f) || f.Level == model.Block && f.Check != "rules" {
			return true
		}
	}
	return false
}

// watch checks the commit just made. It exits 2 to wake Claude with what needs
// work. Claude Code drops anything else a background hook says, so good news is
// left for the next prompt to pick up.
func watch(root string, in event) (int, error) {
	if os.Getenv("SEAWORTHY_AUTO") == "off" || !switchedOn(root) {
		return 0, nil
	}
	r := gitx.Repo{Dir: root}
	head, err := r.SHA("HEAD")
	base := trunk(root)
	if err != nil || base == "" || r.Ancestor(head, base) {
		return 0, nil // nothing that is not on the main branch already
	}
	dir, err := notes(root)
	if err != nil || !made(root, dir, in) {
		return 0, err
	}
	// One check at a time. Of any that are waiting, only the newest commit matters.
	newest, state := filepath.Join(dir, "newest"), filepath.Join(dir, "state.json")
	if err := os.WriteFile(newest, []byte(head), 0o600); err != nil {
		return 0, err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return 0, err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return 0, err
	}
	current := func() bool {
		b, _ := os.ReadFile(newest)
		now, _ := r.SHA("HEAD")
		return string(b) == head && now == head
	}
	var before tally
	b, _ := os.ReadFile(state)
	json.Unmarshal(b, &before)
	if !current() || before.Head == head {
		return 0, nil
	}
	branch, err := r.Git("symbolic-ref", "-q", "--short", "HEAD")
	if err != nil || branch == "" {
		branch = "HEAD"
	}
	// Closing a session cuts its check off, so each one clears up after the last.
	scratch := filepath.Join(dir, "scratch")
	if b, err := os.ReadFile(scratch); err == nil && strings.HasPrefix(filepath.Base(string(b)), "seaworthy-watch-") {
		os.RemoveAll(string(b))
	}
	tmp, err := os.MkdirTemp("", "seaworthy-watch-")
	if err != nil {
		return 0, err
	}
	os.WriteFile(scratch, []byte(tmp), 0o600)
	was := os.TempDir()
	os.Setenv("TMPDIR", tmp)
	defer func() { os.Setenv("TMPDIR", was); os.RemoveAll(tmp) }()
	syscall.Setpriority(syscall.PRIO_PROCESS, 0, 10) // the person is still working on this machine
	now := tally{Head: head, Branch: branch, Session: in.Session}
	if before.Branch == branch && before.Session == in.Session {
		now.Wakes, now.Nudged, now.Told = before.Wakes, before.Nudged, before.Told
	}
	// What takes seconds comes first. If that already sends the work back, the
	// tests would only be run on code that is about to change.
	pr, err := judge(root, base, head, branch, true)
	if err == nil && !now.sendsBack(pr) {
		pr, err = judge(root, base, head, branch, false)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "seaworthy: the last commit could not be checked:", err)
		return 1, nil
	}
	if !current() {
		return 0, nil // it has moved on, and the new commit gets a check of its own
	}
	_, err = os.Stat(filepath.Join(root, ".exhibit", "app.json"))
	text, wake := now.report(pr, err == nil)
	if b, err := json.Marshal(now); err == nil {
		os.WriteFile(state, b, 0o600)
	}
	if wake {
		os.Remove(news(dir, in.Session)) // about an earlier commit
		fmt.Fprintln(os.Stderr, text)
		return 2, nil
	}
	return 0, os.WriteFile(news(dir, in.Session), []byte(text), 0o600)
}

func judge(root, base, head, branch string, quick bool) (*model.PR, error) {
	keep, err := last(root, "watch")
	if err != nil {
		return nil, err
	}
	o, err := (&common{dir: root, base: base, jobs: 1}).options()
	if err != nil {
		return nil, err
	}
	o.Evidence, o.Quick = keep, quick
	s, done, err := planner.Open(o)
	if err != nil {
		return nil, err
	}
	defer done()
	pr := &model.PR{Name: branch, Head: head}
	if err := s.Describe(pr); err != nil {
		return nil, err
	}
	return pr, s.Check(pr)
}

// report says how the commit did, and whether that is worth waking Claude for.
// A check that could not run is not: there is nothing in the code to fix.
func (t *tally) report(pr *model.PR, starts bool) (string, bool) {
	var fix, look []model.Finding
	for _, f := range append(pr.Problems(model.Block), pr.Problems(model.Open)...) {
		if f.Check == "rules" { // whether the rules may change is not for the one being judged to settle
			look = append(look, f)
		} else {
			fix = append(fix, f)
		}
	}
	nudge, review := false, false
	for _, f := range pr.Problems(model.Warn) {
		if f.Check == "review" && !t.heard(f) {
			fix, review = append(fix, f), true
			t.Told = append(t.Told, told(f))
		} else if (f.Rule == "not-tried" || f.Rule == "not-started") && !t.Nudged {
			fix, nudge = append(fix, f), true
		} else {
			look = append(look, f)
		}
	}
	var o strings.Builder
	fmt.Fprintf(&o, "Seaworthy checked commit %.7s on %s. %s\n", pr.Head, t.Branch, render.Verdict(pr))
	list := func(title string, fs []model.Finding, most int) {
		if len(fs) == 0 {
			return
		}
		fmt.Fprintf(&o, "\n%s\n", title)
		for i, f := range fs {
			if i == most {
				fmt.Fprintf(&o, "- And %d more.\n", len(fs)-i)
				break
			}
			where := ""
			if f.File != "" {
				where = " (" + f.File
				if f.Line > 0 {
					where += fmt.Sprintf(":%d", f.Line)
				}
				where += ")"
			}
			line := "- " + f.Check + ": " + f.Title + where + "."
			for _, s := range []string{f.Detail, f.Fix} {
				if s != "" && f.Rule != "new-problem" { // its title says it all
					if line += " " + short(s); !strings.ContainsAny(line[len(line)-1:], ".!?") {
						line += "."
					}
				}
			}
			o.WriteString(line + "\n")
		}
	}
	list("Needs work:", fix, 8)
	list("For the person to look at. Mention these when you hand over:", look, 5)
	var blind []string
	for _, c := range pr.Checks {
		if c.Status == model.Unknown && len(c.Findings) == 0 {
			blind = append(blind, "- "+c.Name+": "+short(c.Summary))
		}
		for _, d := range c.Evidence {
			blind = append(blind, "- The evidence, with pictures: "+filepath.Join(d, "report.html"))
		}
	}
	if len(blind) > 0 {
		fmt.Fprintf(&o, "\nAlso:\n%s\n", strings.Join(blind, "\n"))
	}
	switch {
	case len(fix) == 0:
		t.Wakes, t.Nudged = 0, false
		return o.String(), false
	case t.Wakes >= mostWakes:
		t.Wakes++
		fmt.Fprintf(&o, "\nThis branch has been sent back %d times. Do not change anything more by yourself: tell the person what is left, and what you would do about it.\n", mostWakes)
		return o.String(), t.Wakes == mostWakes+1 // the person hears of it once
	}
	t.Wakes++
	t.Nudged = t.Nudged || nudge
	o.WriteString("\nFix this now and commit it to the same branch, which is then checked by itself. Change the code, never the check: do not skip, delete or loosen a test, a ruling or a case.")
	if review {
		o.WriteString(" The points under review come from the shape of the code, so look at each before you act on it: one may be meant, or wrong. Leave that one as it is. Where a reader would ask the same, say why in a comment on that line.")
	}
	if pr.Quick {
		o.WriteString(" Its tests have not been run yet: that follows once this is settled.")
	}
	if nudge {
		o.WriteString(" To show that it works when it runs, write a case with the exhibit:prove-fix skill and commit it.")
		if !starts {
			o.WriteString(" If it is clear how this project starts, also add .exhibit/app.json, such as {\"serve\":{\"command\":\"npm start\"}} with a command that listens on $PORT. From then on every change is opened in a browser and compared with the old version.")
		}
	}
	o.WriteString(" If something on the list is the person's to decide, ask them instead of guessing.\n")
	return o.String(), true
}

func short(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 600 {
		return strings.ToValidUTF8(s[:600], "") + "…"
	}
	return s
}
