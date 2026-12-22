// SPDX-License-Identifier: MIT

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/gitx"
	"github.com/20041540MichaelKelly/seaworthy/internal/tools"
)

// live says what is happening while it happens. In a terminal the last line
// keeps itself up to date; anywhere else only finished things are written.
type live struct {
	mu    sync.Mutex
	on    bool
	doing map[string]string // what each pull request is on
	from  time.Time
	stop  chan struct{}
}

func follow() *live {
	st, err := os.Stderr.Stat()
	l := &live{on: err == nil && st.Mode()&os.ModeCharDevice != 0 && os.Getenv("TERM") != "dumb", doing: map[string]string{}, from: time.Now(), stop: make(chan struct{})}
	if l.on {
		go func() {
			t := time.NewTicker(time.Second)
			defer t.Stop()
			for {
				select {
				case <-l.stop:
					return
				case <-t.C:
					l.mu.Lock()
					l.draw()
					l.mu.Unlock()
				}
			}
		}()
	}
	return l
}

func (l *live) line() string {
	var out []string
	for pr, c := range l.doing {
		out = append(out, pr+" "+c)
	}
	sort.Strings(out)
	s := strings.Join(out, ", ")
	if r := []rune(s); len(r) > 66 {
		s = string(r[:65]) + "…"
	}
	return fmt.Sprintf("  %3ds  %s", int(time.Since(l.from).Seconds()), s)
}

func (l *live) draw() {
	if l.on && len(l.doing) > 0 {
		fmt.Fprintf(os.Stderr, "\r\x1b[K%s", l.line())
	}
}

func (l *live) step(pr, check string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.doing[pr] = check
	l.draw()
}

// log writes a finished thing. Its last word but any note is the pull request's name.
func (l *live) log(f string, a ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := fmt.Sprintf(f, a...)
	for pr := range l.doing {
		if strings.HasSuffix(strings.TrimSuffix(s, ", unchanged"), "  "+pr) {
			delete(l.doing, pr)
		}
	}
	if l.on {
		fmt.Fprint(os.Stderr, "\r\x1b[K")
	}
	fmt.Fprintln(os.Stderr, "  "+s)
	l.draw()
}

func (l *live) end() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.on {
		l.on = false
		close(l.stop)
		fmt.Fprint(os.Stderr, "\r\x1b[K")
	}
}

// lastDir is where the last result for a repository is kept: outside the
// repository, so that looking at it never leaves anything in it.
func lastDir(repo, what string) (string, error) {
	top, err := (gitx.Repo{Dir: repo}).Git("rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	s := sha256.Sum256([]byte(top))
	return filepath.Join(tools.Home(), "last", filepath.Base(top)+"-"+hex.EncodeToString(s[:4]), what), nil
}

// last empties that place, ready for a new result.
func last(repo, what string) (string, error) {
	d, err := lastDir(repo, what)
	if err != nil {
		return "", err
	}
	if err := os.RemoveAll(d); err != nil {
		return "", err
	}
	return d, os.MkdirAll(d, 0o700)
}
