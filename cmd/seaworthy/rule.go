// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/gitx"
	"github.com/20041540MichaelKelly/seaworthy/internal/render"
	"github.com/20041540MichaelKelly/seaworthy/internal/ruling"
)

func top(dir string) (string, error) {
	t, err := (gitx.Repo{Dir: dir}).Git("rev-parse", "--show-toplevel")
	if err != nil {
		return "", errors.New("run this inside a git repository")
	}
	return t, nil
}

// ruleCmd takes a draft of what a task leaves open, runs both readings of each
// gap, asks a person which result they want, and keeps the answers as tests.
func ruleCmd(args []string) (int, error) {
	fs := flags("rule")
	dir := fs.String("repo", ".", "path to the repository")
	try := fs.Bool("try", false, "only run the readings and say what came out; ask nobody")
	term := fs.Bool("terminal", false, "ask here instead of on a page")
	quiet := fs.Bool("no-open", false, "print the page's address without opening it")
	most := fs.Int("max", 3, "most questions to ask; the rest are listed as assumed")
	chat := fs.Bool("chat", away(), "list the questions for a coding agent to ask in the chat (default when this is not the person's own machine)")
	var picked list
	fs.Var(&picked, "picked", "what the person picked in the chat, one for each question in order: a, b, either, or \"neither: what they said\" (repeatable)")
	wait := fs.Duration("wait", 30*time.Minute, "how long to wait for an answer")
	if err := fs.Parse(args); err != nil {
		return 2, err
	}
	draft, more := fs.Arg(0), fs.Args()
	if len(more) > 0 { // flags can come after it, too
		if err := fs.Parse(more[1:]); err != nil {
			return 2, err
		}
	}
	if draft == "" || fs.NArg() > 0 {
		return 2, errors.New("give it one draft: seaworthy rule DRAFT.json (or - to read it from standard input)")
	}
	b, err := os.ReadFile(draft)
	if draft == "-" {
		b, err = io.ReadAll(os.Stdin)
	}
	if err != nil {
		return 2, err
	}
	d, err := ruling.ReadDraft(b)
	if err != nil {
		return 2, err
	}
	root, err := top(*dir)
	if err != nil {
		return 2, err
	}
	sets, bad := ruling.Load(ruling.Disk(root))
	if len(bad) > 0 {
		return 2, errors.Join(bad...)
	}
	tried, err := ruling.Try(root, d)
	if err != nil {
		return 2, err
	}
	var ask, left []ruling.Tried
	for _, t := range tried {
		switch {
		case t.Dropped != "":
			fmt.Printf("dropped  %s\n         %s\n", t.Question, t.Dropped)
		case len(ask) < *most:
			ask = append(ask, t)
		default:
			left = append(left, t)
		}
	}
	for _, t := range ask {
		fmt.Printf("splits   %s\n         %s\n", t.Question, t.Given)
		for i, r := range t.Readings {
			fmt.Printf("           %s: %s\n", r.Says, t.Answers[i].In(t.Words))
		}
	}
	if len(ask) == 0 {
		fmt.Println("Nothing here for a person to rule on.")
		return 0, nil
	}
	if *try {
		return 0, nil
	}
	key := fmt.Sprintf("%s-%d", ruling.Project, ruling.Next(root))
	by, _ := gitx.Repo{Dir: root}.Git("config", "user.name")
	if by == "" {
		by = "someone here"
	}
	var set *ruling.Set
	var again, wrote []string
	save := func(ps []ruling.Pick) (ruling.Said, error) {
		if set, again, err = ruling.Decide(key, d, ask, ps, by, time.Now()); err != nil {
			return ruling.Said{}, err
		}
		for i := range set.Rulings {
			if len(picked) > 0 {
				set.Rulings[i].Asked = "in the chat"
			}
		}
		for _, t := range left {
			set.Assumed = append(set.Assumed, ruling.Assumed{Question: t.Question, Says: t.Readings[0].Says})
		}
		if len(set.Rulings) > 0 {
			if wrote, err = ruling.Save(root, set); err != nil {
				return ruling.Said{}, err
			}
		}
		out := ruling.Said{Title: "Saved", Next: "You can close this page. Each ruling is now a test.", Lines: [][2]string{}}
		if len(set.Rulings) == 0 {
			out.Title, out.Next = "Noted", "You can close this page. There was nothing to turn into a test."
		}
		for _, r := range set.Rulings {
			out.Lines = append(out.Lines, [2]string{set.ID(r), r.Says})
		}
		for _, a := range again {
			out.Lines = append(out.Lines, [2]string{"To draft again:", a})
		}
		return out, nil
	}
	cards := ruling.Cards(ask, sets)
	if len(picked) > 0 {
		var ps []ruling.Pick
		for _, p := range picked {
			what, note, _ := strings.Cut(p, ":")
			ps = append(ps, ruling.Pick{Pick: strings.TrimSpace(what), Note: strings.TrimSpace(note)})
		}
		if _, err := save(ps); err != nil {
			return 2, err
		}
	} else if *chat && !*term {
		putInChat(draft, cards)
		return 0, nil
	} else if *term {
		ps, err := ruling.AskHere(os.Stdin, os.Stdout, d.Task, cards)
		if err != nil {
			return 2, err
		}
		if _, err := save(ps); err != nil {
			return 2, err
		}
	} else {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		ctx, cancel := context.WithTimeout(ctx, *wait)
		defer cancel()
		f4, f7 := render.Fonts()
		if err := ruling.Ask(ctx, d.Task, cards, f4, f7, func(url string) {
			fmt.Printf("\nWaiting for your answer: %s\n", url)
			if !*quiet {
				browse(url)
			}
		}, save); err != nil {
			return 2, err
		}
	}
	report(set, again, wrote)
	return 0, nil
}

// away says whether a page on this machine would open where nobody is looking.
func away() bool {
	return os.Getenv("CLAUDE_CODE_REMOTE") == "true" || os.Getenv("SSH_CONNECTION") != ""
}

func putInChat(draft string, cards []ruling.Card) {
	fmt.Print("\nNothing is saved yet. A page here would not reach the person, so ask them in the chat, with your question tool if you have one.\nShow what was tried and both results in these words, and offer \"I don't mind\" and \"Neither\" as well. Do not say which you prefer, and do not answer for them.\n")
	for i, c := range cards {
		fmt.Printf("\n%d. %s\n   Tried: %s\n", i+1, c.Question, c.Given)
		if c.Over != "" {
			fmt.Printf("   This would replace %s\n", c.Over)
		}
		for _, o := range c.Options {
			fmt.Printf("   %s  %s (%s)\n", o.Pick, o.Shown, o.Says)
		}
	}
	fmt.Printf("\nThen save what they said, in this order: seaworthy rule %s%s\nEach is a, b, either, or \"neither: what should happen instead\".\n", draft, strings.Repeat(" --picked ...", len(cards)))
}

func report(s *ruling.Set, again, wrote []string) {
	fmt.Println()
	if len(s.Rulings) > 0 {
		fmt.Printf("%s  %s\n", s.Key, s.Task)
	}
	for _, r := range s.Rulings {
		fmt.Printf("  [%s] %s\n      %s: %s\n", s.ID(r), r.Says, r.Given, r.Shown)
	}
	for i, a := range s.Assumed {
		if i == 0 {
			fmt.Println("Assumed. Say so when you hand the work over:")
		}
		fmt.Printf("  %s %s\n", a.Question, a.Says)
	}
	for i, a := range again {
		if i == 0 {
			fmt.Println("Neither reading was right. Draft these again from what the person said:")
		}
		fmt.Printf("  %s\n", a)
	}
	if len(wrote) > 0 {
		fmt.Printf("Wrote %s\n", strings.Join(wrote, ", "))
		fmt.Println("Now write the code. These tests fail until it does what was ruled.")
	}
}

func browse(url string) {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	if c := exec.Command(name, url); c.Start() == nil {
		go c.Wait()
	}
}

// rulingsCmd lists the rulings here and whether the code keeps them.
func rulingsCmd(args []string) (int, error) {
	fs := flags("rulings")
	dir := fs.String("repo", ".", "path to the repository")
	old := fs.Bool("hook", false, "the earlier name of `hook stop`, for a plugin that has not been updated")
	if err := fs.Parse(args); err != nil {
		return 2, err
	}
	if *old {
		return hookCmd([]string{"stop"})
	}
	root, err := top(*dir)
	if err != nil {
		return 2, err
	}
	held, restored, err := ruling.Hold(root)
	if err != nil {
		return 2, err
	}
	if len(held) == 0 {
		fmt.Println("No rulings here yet.")
		return 0, nil
	}
	broken := 0
	was := ""
	for _, h := range held {
		if h.Set.Key != was {
			was = h.Set.Key
			fmt.Printf("%s  %s\n", h.Set.Key, h.Set.Task)
		}
		word, asked := "kept    ", ""
		if h.Rule.Asked != "" {
			asked = ", " + h.Rule.Asked
		}
		switch {
		case h.By != "":
			word = "replaced"
		case !h.OK:
			word = "BROKEN  "
			broken++
		}
		fmt.Printf("  %s [%s] %s\n               %s: %s (%s, %s%s)\n", word, h.ID, h.Rule.Says, h.Rule.Given, h.Rule.Shown, h.Rule.By, h.Rule.On, asked)
		if h.By != "" {
			fmt.Printf("               by %s\n", h.By)
		} else if !h.OK && h.Why != "" {
			fmt.Printf("               now: %s\n", h.Why)
		}
	}
	for _, f := range restored {
		fmt.Println("Put back as ruled:", f)
	}
	if broken > 0 {
		return 1, nil
	}
	return 0, nil
}

// heldTo keeps a coding agent from finishing while a ruling is broken. It asks
// once: an agent that has been sent back already is let go.
func heldTo(root string, again bool) (int, error) {
	if again {
		return 0, nil
	}
	if st, err := os.Stat(root + "/" + ruling.Dir); err != nil || !st.IsDir() {
		return 0, nil
	}
	held, _, err := ruling.Hold(root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "seaworthy: the rulings could not be checked:", err)
		return 1, nil // shown to the person, and does not hold the agent up
	}
	var bad []string
	for _, h := range held {
		if h.By == "" && !h.OK {
			why := h.Why
			if why != "" {
				why = " Now: " + why
			}
			bad = append(bad, fmt.Sprintf("- %s, ruled by %s: %s. %s: %s.%s", h.ID, h.Rule.By, h.Rule.Says, h.Rule.Given, h.Rule.Shown, why))
		}
	}
	if len(bad) == 0 {
		return 0, nil
	}
	fmt.Fprintf(os.Stderr, "The code does not do what a person ruled:\n%s\nFix the code, not the test and not the ruling. If the ruling itself has to change, ask the person first, with a new draft whose gap says \"replaces\".\n", strings.Join(bad, "\n"))
	return 2, nil
}
