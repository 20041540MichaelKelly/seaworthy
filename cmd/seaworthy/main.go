// SPDX-License-Identifier: MIT

// Command seaworthy answers one question about a repository: which open pull
// requests can merge right now, in what order, and what is stopping the rest?
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/brief"
	"github.com/20041540MichaelKelly/seaworthy/internal/checks"
	"github.com/20041540MichaelKelly/seaworthy/internal/criteria"
	"github.com/20041540MichaelKelly/seaworthy/internal/github"
	"github.com/20041540MichaelKelly/seaworthy/internal/gitx"
	"github.com/20041540MichaelKelly/seaworthy/internal/memo"
	"github.com/20041540MichaelKelly/seaworthy/internal/model"
	"github.com/20041540MichaelKelly/seaworthy/internal/planner"
	"github.com/20041540MichaelKelly/seaworthy/internal/policy"
	"github.com/20041540MichaelKelly/seaworthy/internal/render"
	"github.com/20041540MichaelKelly/seaworthy/internal/tools"
)

const help = `seaworthy: which pull requests can merge now, in what order, and what stops the rest

  seaworthy rule   DRAFT          before any code: run both readings of what a task leaves open, and ask you
  seaworthy rulings               every ruling made here, and whether the code keeps it
  seaworthy plan                  judge every open branch and work out what can merge
  seaworthy check  [--head REF]   judge one branch on its own; with --quick, in seconds and without running it
  seaworthy brief  BRANCH         write a ready-to-start task for a branch that cannot merge
  seaworthy effects COMMIT...     what past changes moved without editing it (or --head BRANCH)
  seaworthy scan                  look for known vulnerabilities in everything in use
  seaworthy tickets KEY...        read acceptance criteria from Jira and list what must be shown
  seaworthy board  PLAN.json...   one page for one repository, or for all of them
  seaworthy init                  add seaworthy.json and the GitHub workflows to this repo

Day to day: plan, then brief for a branch that cannot merge, then check once it is fixed.
Only what has changed since an earlier run today is run again; --fresh runs everything.

With the Claude Code plugin and the workflows in place, nobody needs to type any of this.
Used by those: hook, collect, post, setup. seaworthy version says which one this is. Add -h to any command for its flags.

Exit codes for check: 0 ready, 1 blocked, 2 not proven or could not run.
For scan: 0 nothing serious, 1 something to fix, 2 could not run.
Plan exits 0 when it finished, whatever it found, and 2 when it could not.`

func main() {
	checks.Self = func() string { p, _ := os.Executable(); return p }
	if len(os.Args) < 2 || os.Args[1] == "help" || os.Args[1] == "-h" || os.Args[1] == "--help" {
		fmt.Println(help)
		return
	}
	cmds := map[string]func([]string) (int, error){"setup": setup, "init": initRepo, "check": check, "plan": plan, "brief": briefCmd, "board": board, "collect": collect, "post": post, "tickets": ticketsCmd, "scan": scanCmd, "effects": effectsCmd, "rule": ruleCmd, "rulings": rulingsCmd, "hook": hookCmd, "prepare": prepareCmd, "version": versionCmd}
	f, ok := cmds[os.Args[1]]
	if !ok {
		fmt.Fprintf(os.Stderr, "seaworthy: no command called %q\n\n%s\n", os.Args[1], help)
		os.Exit(2)
	}
	if os.Args[1] != "rule" { // that one waits for a person, and says goodbye in its own way
		stop := make(chan os.Signal, 1)
		signal.Notify(stop, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
		go func() {
			s := <-stop
			gitx.Stop()
			n, _ := s.(syscall.Signal)
			os.Exit(128 + int(n))
		}()
	}
	go gitx.Sweep()
	code, err := f(os.Args[2:])
	gitx.Tidy()
	if errors.Is(err, flag.ErrHelp) {
		os.Exit(0)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "seaworthy:", err)
		os.Exit(2)
	}
	os.Exit(code)
}

func flags(name string) *flag.FlagSet {
	return flag.NewFlagSet("seaworthy "+name, flag.ContinueOnError)
}

func colour() bool {
	st, err := os.Stdout.Stat()
	return os.Getenv("NO_COLOR") == "" && (os.Getenv("CLICOLOR_FORCE") == "1" || err == nil && st.Mode()&os.ModeCharDevice != 0)
}

func setup(args []string) (int, error) {
	fs := flags("setup")
	if err := fs.Parse(args); err != nil {
		return 2, err
	}
	bad := 0
	names := tools.Names()
	errs := make([]error, len(names))
	var wg sync.WaitGroup
	for i, n := range names {
		wg.Add(1)
		go func() { defer wg.Done(); errs[i] = tools.Install(n) }()
	}
	wg.Wait()
	for i, n := range names {
		t := tools.Lock()[n]
		if err := errs[i]; err != nil {
			bad++
			fmt.Printf("  missing  %-11s %v\n", n, err)
			continue
		}
		fmt.Printf("  ready    %-11s %.7s  %s\n", n, t.Commit, t.Licence)
	}
	if bad > 0 {
		return 2, fmt.Errorf("%d tool(s) could not be installed. Their checks will report \"not proven\" until they are", bad)
	}
	return 0, nil
}

type common struct {
	dir, base, org, now, tickets string
	jobs                         int
	fresh                        bool
}

func (c *common) add(fs *flag.FlagSet) {
	fs.StringVar(&c.dir, "repo", ".", "path to the repository")
	fs.StringVar(&c.base, "base", "main", "branch the others merge into")
	fs.StringVar(&c.org, "company-policy", "", "policy file every repository must meet or exceed")
	fs.StringVar(&c.tickets, "tickets", "", "ticket file, from `seaworthy tickets` or your own tracker")
	fs.StringVar(&c.now, "now", "", "pretend it is this time, RFC 3339 (for repeatable demos)")
	fs.IntVar(&c.jobs, "j", min(runtime.NumCPU(), runtime.NumCPU()/2+1), "pull requests to judge at once; use 1 if two copies of your tests cannot run together")
	fs.BoolVar(&c.fresh, "fresh", false, "run everything, even for what has not changed since an earlier run today")
}

func (c *common) options() (planner.Options, error) {
	if c.base == "main" { // nobody said, and some repositories call it something else
		if _, err := (gitx.Repo{Dir: c.dir}).SHA(c.base); err != nil {
			if b := trunk(c.dir); b != "" {
				c.base = b
			}
		}
	}
	o := planner.Options{Dir: c.dir, Base: c.base, Workers: c.jobs, Now: time.Now(), QA: map[string]string{}, Memo: memo.Open()}
	if c.fresh {
		o.Memo = o.Memo.Fresh()
	}
	if c.now != "" {
		t, err := time.Parse(time.RFC3339, c.now)
		if err != nil {
			return o, err
		}
		o.Now = t
	}
	if c.tickets != "" {
		var err error
		if o.Tickets, err = criteria.Load(c.tickets); err != nil {
			return o, err
		}
	}
	if c.org != "" {
		b, err := os.ReadFile(c.org)
		if err != nil {
			return o, err
		}
		if o.Org, err = policy.Parse(b); err != nil {
			return o, fmt.Errorf("company policy: %w", err)
		}
	}
	return o, nil
}

func check(args []string) (int, error) {
	fs, c := flags("check"), common{}
	c.add(fs)
	head := fs.String("head", "HEAD", "branch or commit to judge")
	qa := fs.String("qa", "", "a run made on your own machine: an Exhibit evidence folder, or a findings.md written up by hand")
	about := fs.String("about", "", "branch name and title, to find the ticket when --head is a commit")
	out := fs.String("out", "", "also write report.json and report.md to this directory")
	quick := fs.Bool("quick", false, "only what takes seconds: its packages, conflicts, and a review of the code. Nothing of it is run")
	if err := fs.Parse(args); err != nil {
		return 2, err
	}
	o, err := c.options()
	if err != nil {
		return 2, err
	}
	o.Quick = *quick
	o.Evidence = filepath.Join(*out, "evidence")
	if *out == "" {
		if o.Evidence, err = last(c.dir, "check"); err != nil {
			return 2, err
		}
	}
	live := follow()
	o.Step = live.step
	defer live.end()
	s, done, err := planner.Open(o)
	if err != nil {
		return 2, err
	}
	defer done()
	pr := model.PR{Name: *head, Title: *about}
	if pr.Head, err = (gitx.Repo{Dir: c.dir}).Resolve(*head); err != nil {
		return 2, err
	}
	s.QA[pr.Name] = *qa
	if err := s.Describe(&pr); err != nil {
		return 2, err
	}
	if err := s.Check(&pr); err != nil {
		return 2, err
	}
	live.end()
	render.OneText(os.Stdout, &pr, colour())
	if os.Getenv("GITHUB_ACTIONS") == "true" {
		render.Annotate(os.Stdout, &pr, !*quick && os.Getenv("SEAWORTHY_LOOKED") == "1")
	}
	for _, n := range s.Notes {
		fmt.Println("Note:", n)
	}
	if *out != "" {
		if err := os.MkdirAll(*out, 0o755); err != nil {
			return 2, err
		}
		if err := writeJSON(filepath.Join(*out, "report.json"), model.Report{Schema: 2, Base: s.BaseSHA, Policy: s.Policy.Hash(), At: s.Now.UTC(), PR: pr}); err != nil {
			return 2, err
		}
		if err := os.WriteFile(filepath.Join(*out, "report.md"), []byte(render.One(&pr)), 0o644); err != nil {
			return 2, err
		}
	}
	if err := summary(render.One(&pr)); err != nil {
		return 2, err
	}
	switch {
	case pr.Ready():
		return 0, nil
	case pr.Verdict == model.Blocked:
		return 1, nil
	}
	return 2, nil
}

type list []string

func (l *list) String() string     { return strings.Join(*l, ",") }
func (l *list) Set(s string) error { *l = append(*l, s); return nil }

func plan(args []string) (int, error) {
	fs, c := flags("plan"), common{}
	c.add(fs)
	var first, qa list
	fs.Var(&first, "first", "branch that should go first if it is ready (repeatable)")
	fs.Var(&qa, "qa", "BRANCH=DIR, a run made on your own machine: Exhibit's evidence, or a findings.md (repeatable)")
	prs := fs.String("prs", "", "JSON list of pull requests, from `seaworthy collect` (default: every local branch)")
	results := fs.String("results", "", "directory of earlier check results, from `seaworthy collect`")
	name := fs.String("name", "", "repository name to show")
	out := fs.String("out", "", "write plan.json, plan.md, board.html and summary.html to this directory")
	if err := fs.Parse(args); err != nil {
		return 2, err
	}
	o, err := c.options()
	if err != nil {
		return 2, err
	}
	o.First, o.Results, o.Name = first, *results, *name
	shown := *out == "" // where it went is worth saying only when nobody chose the place
	if shown {
		if *out, err = last(c.dir, "plan"); err != nil {
			return 2, err
		}
	}
	o.Evidence = filepath.Join(*out, "evidence")
	live := follow()
	o.Log, o.Step = live.log, live.step
	defer live.end()
	for _, x := range qa {
		b, d, ok := strings.Cut(x, "=")
		if !ok {
			return 2, errors.New("--qa needs BRANCH=DIR")
		}
		o.QA[b] = d
	}
	if o.Name == "" {
		abs, err := filepath.Abs(c.dir)
		if err != nil {
			return 2, err
		}
		o.Name = filepath.Base(abs)
	}
	var p *model.Plan
	if *prs != "" {
		b, err := os.ReadFile(*prs)
		if err != nil {
			return 2, err
		}
		if err := json.Unmarshal(b, &o.PRs); err != nil {
			return 2, fmt.Errorf("%s: %w", *prs, err)
		}
		if len(o.PRs) == 0 { // an empty list means none are open, not "use local branches"
			p = &model.Plan{Schema: 2, Repo: o.Name, Base: o.Base, At: o.Now.UTC()}
			if p.BaseSHA, err = (gitx.Repo{Dir: c.dir}).Resolve(o.Base); err != nil {
				return 2, err
			}
		}
	}
	if p == nil {
		s, done, err := planner.Open(o)
		if err != nil {
			return 2, err
		}
		defer done()
		if p, err = s.Plan(); err != nil {
			return 2, err
		}
	}
	live.end()
	render.Text(os.Stdout, p, colour())
	if err := os.MkdirAll(*out, 0o755); err != nil {
		return 2, err
	}
	if err := writeJSON(filepath.Join(*out, "plan.json"), p); err != nil {
		return 2, err
	}
	if err := os.WriteFile(filepath.Join(*out, "plan.md"), []byte(render.Markdown(p)), 0o644); err != nil {
		return 2, err
	}
	if err := writePage(filepath.Join(*out, "board.html"), []*model.Plan{p}, render.Board); err != nil {
		return 2, err
	}
	if err := writePage(filepath.Join(*out, "summary.html"), []*model.Plan{p}, render.Summary); err != nil {
		return 2, err
	}
	if n := render.Next(p); n != "" {
		fmt.Println("Next:", n)
	}
	if shown {
		fmt.Println("Page:", filepath.Join(*out, "board.html"))
		fmt.Println("In plain words:", filepath.Join(*out, "summary.html"))
	}
	return 0, summary(render.Markdown(p))
}

func readPlan(path string) (*model.Plan, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	p := &model.Plan{}
	if err := json.Unmarshal(b, p); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if p.Schema != 2 {
		return nil, fmt.Errorf("%s is not a plan this version can read", path)
	}
	for _, s := range p.Slots {
		if p.PR(s.Name) == nil {
			return nil, fmt.Errorf("%s: slot %q has no pull request", path, s.Name)
		}
	}
	return p, nil
}

func briefCmd(args []string) (int, error) {
	fs := flags("brief")
	dir := fs.String("repo", ".", "path to the repository")
	file := fs.String("plan", "", "plan to read (default: the last one made here)")
	budget := fs.Int("budget", 1500, "tokens of code to include")
	var name string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		name, args = args[0], args[1:]
	}
	if err := fs.Parse(args); err != nil {
		return 2, err
	}
	if name == "" {
		name = fs.Arg(0)
	}
	if name == "" {
		return 2, errors.New("name the branch: seaworthy brief BRANCH")
	}
	if *file == "" {
		d, err := lastDir(*dir, "plan")
		if err != nil {
			return 2, err
		}
		*file = filepath.Join(d, "plan.json")
		if _, err := os.Stat(*file); err != nil {
			return 2, errors.New("there is no plan for this repository yet; run: seaworthy plan")
		}
	}
	p, err := readPlan(*file)
	if err != nil {
		return 2, err
	}
	if pr := p.PR(name); pr != nil { // a brief about code that has since changed would mislead
		if now, err := (gitx.Repo{Dir: *dir}).Resolve(name); err == nil && now != pr.Head {
			return 2, fmt.Errorf("%s has moved since that plan was made; run: seaworthy plan (what has not changed is not run again)", name)
		}
	}
	s, err := brief.Write(*dir, p, name, *budget)
	if err != nil {
		return 2, err
	}
	fmt.Print(s)
	return 0, nil
}

func board(args []string) (int, error) {
	fs := flags("board")
	out := fs.String("o", "", "page to write (default: board.html, or summary.html with --plain)")
	plain := fs.Bool("plain", false, "write the page for people who do not read code")
	if err := fs.Parse(args); err != nil {
		return 2, err
	}
	if fs.NArg() == 0 {
		return 2, errors.New("give it at least one plan.json")
	}
	var ps []*model.Plan
	for _, f := range fs.Args() {
		p, err := readPlan(f)
		if err != nil {
			return 2, err
		}
		ps = append(ps, p)
	}
	page, name := render.Board, "board.html"
	if *plain {
		page, name = render.Summary, "summary.html"
	}
	if *out == "" {
		*out = name
	}
	if err := writePage(*out, ps, page); err != nil {
		return 2, err
	}
	fmt.Println("wrote", *out)
	return 0, nil
}

func collect(args []string) (int, error) {
	fs := flags("collect")
	repo, base := fs.String("github", "", "OWNER/REPO (default: GITHUB_REPOSITORY)"), fs.String("base", "main", "base branch")
	out := fs.String("out", ".seaworthy", "directory for prs.json and results/")
	if err := fs.Parse(args); err != nil {
		return 2, err
	}
	c, err := github.FromEnv(*repo)
	if err != nil {
		return 2, err
	}
	prs, forks, err := c.Open(*base)
	if err != nil {
		return 2, err
	}
	if os.Getenv("JIRA_BASE_URL") != "" {
		j, err := criteria.FromEnv()
		if err != nil {
			return 2, err
		}
		b, err := c.File(policy.File, *base)
		if err != nil {
			return 2, err
		}
		pol, err := policy.Parse(b)
		if err != nil {
			return 2, err
		}
		f, err := github.Tickets(j, prs, pol.Projects())
		if err != nil {
			return 2, err
		}
		if err := writeJSON(filepath.Join(*out, "tickets.json"), f); err != nil {
			return 2, err
		}
	}
	n, err := c.Fetch(prs, filepath.Join(*out, "results"))
	if err != nil {
		return 2, err
	}
	if prs == nil {
		prs = []model.PR{}
	}
	fmt.Printf("%d open and ready, %d already judged, %d from forks left out\n", len(prs), n, forks)
	return 0, writeJSON(filepath.Join(*out, "prs.json"), prs)
}

func post(args []string) (int, error) {
	fs := flags("post")
	repo, file := fs.String("github", "", "OWNER/REPO (default: GITHUB_REPOSITORY)"), fs.String("plan", ".seaworthy/plan.json", "plan to post")
	link := fs.String("link", "", "where the status should link to")
	if err := fs.Parse(args); err != nil {
		return 2, err
	}
	c, err := github.FromEnv(*repo)
	if err != nil {
		return 2, err
	}
	p, err := readPlan(*file)
	if err != nil {
		return 2, err
	}
	return 0, c.Post(p, *link)
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

func writePage(path string, ps []*model.Plan, page func(io.Writer, []*model.Plan) error) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := page(f, ps); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func summary(md string) error {
	p := os.Getenv("GITHUB_STEP_SUMMARY")
	if p == "" {
		return nil
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.WriteString(f, md+"\n")
	return err
}

func initRepo(args []string) (int, error) {
	fs := flags("init")
	from := fs.String("from", "20041540MichaelKelly/seaworthy@main", "OWNER/REPO@REF the workflows should run; pin it to a commit")
	runner := fs.String("runner", "ubuntu-latest", "runner label, or several separated by commas")
	kube := fs.String("kubernetes", "", "CURRENT:TARGET versions, for example 1.35:1.36, to turn the cluster check on")
	projects := fs.String("tickets", "", "ticket prefixes separated by commas, for example ADS,WEB, to hold changes to their acceptance criteria")
	no := fs.Bool("no", false, "remember, on this machine only, that this repository does not want it, so Claude Code stops offering")
	if err := fs.Parse(args); err != nil {
		return 2, err
	}
	top, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return 2, errors.New("run this inside a git repository")
	}
	if *no {
		d, err := notes(strings.TrimSpace(string(top)))
		if err != nil {
			return 2, err
		}
		fmt.Println("Noted. `seaworthy init` switches it on if you change your mind.")
		return 0, os.WriteFile(filepath.Join(d, "declined"), nil, 0o600)
	}
	return 0, scaffold(strings.TrimSpace(string(top)), *from, *runner, *kube, *projects)
}
