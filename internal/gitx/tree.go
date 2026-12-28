// SPDX-License-Identifier: MIT

package gitx

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Reader hands out files of a repository through one git process. Starting a
// process for each would take minutes in a big one.
type Reader struct {
	repo Repo
	mu   sync.Mutex
	cmd  *exec.Cmd
	in   io.WriteCloser
	out  *bufio.Reader
	had  map[string]string // blob to its text
}

// Reader starts one. Close it when done.
func (r Repo) Reader() (*Reader, error) {
	c := exec.Command("git", "-C", r.Dir, "cat-file", "--batch")
	in, err := c.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := c.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := c.Start(); err != nil {
		return nil, err
	}
	return &Reader{repo: r, cmd: c, in: in, out: bufio.NewReaderSize(out, 1<<16), had: map[string]string{}}, nil
}

func (r *Reader) Close() {
	r.in.Close()
	r.cmd.Wait()
}

// biggest is the size of the largest file worth reading. Anything larger was
// not written by hand.
const biggest = 600 << 10

func (r *Reader) blob(id string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s, ok := r.had[id]; ok {
		return s
	}
	r.had[id] = ""
	if _, err := io.WriteString(r.in, id+"\n"); err != nil {
		return ""
	}
	head, err := r.out.ReadString('\n')
	f := strings.Fields(head)
	if err != nil || len(f) != 3 {
		return ""
	}
	n, err := strconv.Atoi(f[2])
	if err != nil {
		return ""
	}
	if n > biggest {
		io.CopyN(io.Discard, r.out, int64(n)+1)
		return ""
	}
	b := make([]byte, n+1)
	if _, err := io.ReadFull(r.out, b); err != nil {
		return ""
	}
	if b = b[:n]; bytes.IndexByte(b, 0) < 0 {
		r.had[id] = strings.ReplaceAll(string(b), "\r\n", "\n")
	}
	return r.had[id]
}

// Tree is every file in a commit, read when it is asked for.
type Tree struct {
	r     *Reader
	files map[string]string // path to blob
	paths []string
}

// Tree lists a commit's files.
func (r *Reader) Tree(sha string) (*Tree, error) {
	out, err := r.repo.Git("ls-tree", "-r", "-z", sha)
	if err != nil {
		return nil, err
	}
	t := &Tree{r: r, files: map[string]string{}}
	for _, l := range strings.Split(out, "\x00") {
		meta, p, ok := strings.Cut(l, "\t")
		if f := strings.Fields(meta); ok && len(f) == 3 && f[1] == "blob" && f[0] != "120000" {
			t.files[p] = f[2]
		}
	}
	return t, nil
}

func (t *Tree) Has(p string) bool { _, ok := t.files[p]; return ok }

// Read returns a file's text. It is empty for one that is not there, is not
// text, or is too big to have been written by hand.
func (t *Tree) Read(p string) string {
	if id, ok := t.files[p]; ok {
		return t.r.blob(id)
	}
	return ""
}

// Paths lists the files in order.
func (t *Tree) Paths() []string {
	if t.paths == nil {
		for p := range t.files {
			t.paths = append(t.paths, p)
		}
		sort.Strings(t.paths)
	}
	return t.paths
}

// With returns this tree with some files as they are in another. Those that
// are not in the other are left out.
func (t *Tree) With(o *Tree, paths []string) *Tree {
	n := &Tree{r: t.r, files: make(map[string]string, len(t.files)+len(paths))}
	for p, id := range t.files {
		n.files[p] = id
	}
	for _, p := range paths {
		if id, ok := o.files[p]; ok {
			n.files[p] = id
		} else {
			delete(n.files, p)
		}
	}
	return n
}

// Line is one line of a file, counted from 1.
type Line struct {
	N    int
	Text string
}

// Change is what happened to one file.
type Change struct {
	Path    string
	Old     string // what it was called, or empty when it is new
	Gone    bool
	Added   []Line
	Removed []Line
}

// Diff lists what changed between two commits, line by line.
func (r Repo) Diff(from, to string) ([]Change, error) {
	out, err := r.Git("-c", "core.quotePath=false", "diff", "-U0", "-M", "--no-color", "--no-ext-diff", "--no-textconv", "--src-prefix=a/", "--dst-prefix=b/", from, to)
	if err != nil {
		return nil, err
	}
	var all []Change
	var c *Change
	lines := strings.Split(out, "\n")
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		switch {
		case strings.HasPrefix(l, "diff --git "):
			all = append(all, Change{})
			c = &all[len(all)-1]
			if h := l[len("diff --git a/"):]; len(h)%2 == 1 && h[:len(h)/2-1] == h[len(h)/2+2:] { // the same name twice, for a file with no text in the diff
				c.Path, c.Old = h[:len(h)/2-1], h[:len(h)/2-1]
			}
		case c == nil:
		case strings.HasPrefix(l, "new file mode"):
			c.Old = ""
		case strings.HasPrefix(l, "deleted file mode"):
			c.Gone = true
		case strings.HasPrefix(l, "rename from "):
			c.Old = l[len("rename from "):]
		case strings.HasPrefix(l, "rename to "):
			c.Path = l[len("rename to "):]
		case strings.HasPrefix(l, "--- a/"):
			c.Old = strings.TrimSuffix(l[len("--- a/"):], "\t")
			if c.Path == "" {
				c.Path = c.Old
			}
		case strings.HasPrefix(l, "+++ b/"):
			c.Path = strings.TrimSuffix(l[len("+++ b/"):], "\t")
		case strings.HasPrefix(l, "@@ "):
			var a, b [2]int
			f := strings.Fields(l)
			if len(f) < 3 || !span(f[1], &a) || !span(f[2], &b) {
				return nil, fmt.Errorf("git diff: cannot read %q", l)
			}
			for n := 0; n < a[1] && i+1 < len(lines); i++ {
				if t := lines[i+1]; strings.HasPrefix(t, "-") {
					c.Removed = append(c.Removed, Line{a[0] + n, strings.TrimSuffix(t[1:], "\r")})
					n++
				}
			}
			for n := 0; n < b[1] && i+1 < len(lines); i++ {
				if t := lines[i+1]; strings.HasPrefix(t, "+") {
					c.Added = append(c.Added, Line{b[0] + n, strings.TrimSuffix(t[1:], "\r")})
					n++
				}
			}
		}
	}
	return all, nil
}

// span reads a place such as +12,3 as its first line and how many there are.
func span(s string, into *[2]int) bool {
	a, n, ok := strings.Cut(s[1:], ",")
	if into[1] = 1; ok {
		var err error
		if into[1], err = strconv.Atoi(n); err != nil {
			return false
		}
	}
	var err error
	into[0], err = strconv.Atoi(a)
	return err == nil
}
