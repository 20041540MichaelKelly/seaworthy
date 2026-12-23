// SPDX-License-Identifier: MIT

package ruling

import (
	"bufio"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

//go:embed ask.html
var askPage string

// Pick is what the person said about one gap.
type Pick struct {
	Pick string `json:"pick"` // a, b, either or neither
	Note string `json:"note"` // what should happen instead, for neither
}

// Card is one question as it is shown.
type Card struct {
	Question string   `json:"question"`
	Given    string   `json:"given"`
	Call     string   `json:"call"`
	Over     string   `json:"over,omitempty"` // the earlier ruling this would replace
	Options  []Option `json:"options"`
}

// Option is one reading and what it really did.
type Option struct {
	Pick  string `json:"pick"`
	Says  string `json:"says"`
	Shown string `json:"shown"`
	Raw   string `json:"raw,omitempty"` // the value itself, when Shown is only what it means
}

// Cards puts what was tried in front of a person. The draft's first reading is
// the one the agent would have taken, so which comes first is mixed up.
func Cards(ts []Tried, sets []*Set) (out []Card) {
	for _, t := range ts {
		var args []string
		for _, a := range t.Args {
			args = append(args, js(a))
		}
		c := Card{Question: t.Question, Given: t.Given, Call: t.Function + "(" + strings.Join(args, ", ") + ")"}
		for _, s := range sets {
			for _, r := range s.Rulings {
				if s.ID(r) == t.Replaces {
					c.Over = fmt.Sprintf("%s: %s (%s, %s)", s.ID(r), r.Says, r.By, r.On)
				}
			}
		}
		for i, r := range t.Readings {
			o := Option{Pick: string(rune('a' + i)), Says: r.Says, Shown: t.Answers[i].In(t.Words)}
			if p := Plain(t.Answers[i].Gives); t.Answers[i].Refuses == "" && p != o.Shown {
				o.Raw = p
			}
			c.Options = append(c.Options, o)
		}
		if sha256.Sum256([]byte(t.Question + t.Given))[0]&1 == 1 {
			c.Options[0], c.Options[1] = c.Options[1], c.Options[0]
		}
		out = append(out, c)
	}
	return
}

func check(ps []Pick, n int) error {
	if len(ps) != n {
		return fmt.Errorf("%d answers for %d questions", len(ps), n)
	}
	for i, p := range ps {
		switch p.Pick {
		case "a", "b", "either":
		case "neither":
			if strings.TrimSpace(p.Note) == "" {
				return fmt.Errorf("question %d: say what should happen instead", i+1)
			}
		default:
			return fmt.Errorf("question %d is not answered", i+1)
		}
	}
	return nil
}

// Said is what the page shows once the answers are in.
type Said struct {
	Title string      `json:"title"`
	Next  string      `json:"next"`
	Lines [][2]string `json:"lines"`
}

// Ask serves one page on this machine only, and waits for it to be answered.
// The address holds a secret, so no other page or person can answer instead.
func Ask(ctx context.Context, task string, cards []Card, f4, f7 string, open func(url string), save func([]Pick) (Said, error)) error {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	at := "/" + token() + "/"
	data, err := json.Marshal(map[string]any{"task": task, "cards": cards}) // Marshal escapes < and >
	if err != nil {
		return err
	}
	page := strings.NewReplacer("__F4__", f4, "__F7__", f7, "__DATA__", string(data)).Replace(askPage)
	done := make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+at+"{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; font-src data:; connect-src 'self'; frame-ancestors 'none'")
		io.WriteString(w, page)
	})
	var mu sync.Mutex
	answered := false
	mux.HandleFunc("POST "+at+"answer", func(w http.ResponseWriter, r *http.Request) {
		var ps []Pick
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&ps); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := check(ps, len(cards)); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if answered {
			http.Error(w, "these were answered already", http.StatusConflict)
			return
		}
		s, err := save(ps)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		answered = true
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(s)
		close(done)
	})
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != l.Addr().String() { // a name that was pointed at this machine
			http.Error(w, "not here", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})}
	go srv.Serve(l)
	open("http://" + l.Addr().String() + at)
	select {
	case <-done:
	case <-ctx.Done():
		srv.Close()
		return errors.New("nobody answered, so nothing was saved")
	}
	end, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return srv.Shutdown(end)
}

// AskHere puts the same questions in a terminal.
func AskHere(in io.Reader, out io.Writer, task string, cards []Card) ([]Pick, error) {
	sc := bufio.NewScanner(in)
	line := func(prompt string) (string, error) {
		fmt.Fprint(out, prompt)
		if !sc.Scan() {
			return "", errors.New("nobody answered, so nothing was saved")
		}
		return strings.TrimSpace(sc.Text()), nil
	}
	fmt.Fprintf(out, "%s\n", task)
	var ps []Pick
	for _, c := range cards {
		fmt.Fprintf(out, "\n%s\n  tried: %s\n         %s\n", c.Question, c.Given, c.Call)
		if c.Over != "" {
			fmt.Fprintf(out, "  this would replace %s\n", c.Over)
		}
		for i, o := range c.Options {
			fmt.Fprintf(out, "  %d  %s\n     %s\n", i+1, o.Shown, o.Says)
		}
		fmt.Fprint(out, "  3  I don't mind\n  4  Neither\n")
		for {
			s, err := line("> ")
			if err != nil {
				return nil, err
			}
			p := Pick{}
			switch s {
			case "1", "2":
				p.Pick = c.Options[s[0]-'1'].Pick
			case "3":
				p.Pick = "either"
			case "4":
				p.Pick = "neither"
				for p.Note == "" {
					if p.Note, err = line("What should happen instead? "); err != nil {
						return nil, err
					}
				}
			default:
				fmt.Fprintln(out, "Type 1, 2, 3 or 4.")
				continue
			}
			ps = append(ps, p)
			break
		}
	}
	return ps, nil
}

// Decide turns the answers into a set. Notes are what the agent has to draft again.
func Decide(key string, d *Draft, asked []Tried, ps []Pick, by string, on time.Time) (s *Set, again []string, err error) {
	if err := check(ps, len(asked)); err != nil {
		return nil, nil, err
	}
	s = &Set{Key: key, Task: d.Task, Place: d.Place}
	for i, t := range asked {
		switch p := ps[i]; p.Pick {
		case "either":
			s.Assumed = append(s.Assumed, Assumed{t.Question, t.Readings[0].Says})
		case "neither":
			again = append(again, t.Question+" "+strings.TrimSpace(p.Note))
		default:
			n := int(p.Pick[0] - 'a')
			r := Ruling{N: len(s.Rulings) + 1, Question: t.Question, Says: t.Readings[n].Says, Given: t.Given, Args: t.Args, Answer: t.Answers[n],
				Shown: t.Answers[n].In(t.Words), Not: t.Readings[1-n].Says, By: by, On: on.Format("2006-01-02"), Replaces: t.Replaces}
			if t.Place != d.Place {
				r.Place = t.Place
			}
			s.Rulings = append(s.Rulings, r)
		}
	}
	return s, again, nil
}
