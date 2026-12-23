// SPDX-License-Identifier: MIT

package ruling

import (
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/gitx"
)

//go:embed run.mjs
var runJS []byte

//go:embed call.go.txt
var callGo string

// Tried is one gap after both of its readings were run.
type Tried struct {
	Gap
	Answers [2]Answer
	Dropped string // why it is not worth asking about, if it is not
}

// Try runs both readings of every gap, each in a throwaway copy of the
// repository. It runs them twice: an answer that changes by itself settles nothing.
func Try(root string, d *Draft) ([]Tried, error) {
	dir, done, err := scratch(root)
	if err != nil {
		return nil, err
	}
	defer done()
	out := make([]Tried, len(d.Gaps))
	sem, wg := make(chan struct{}, 2), sync.WaitGroup{}
	for i, g := range d.Gaps {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			out[i] = try(dir, i, g)
		}()
	}
	wg.Wait()
	return out, nil
}

func try(dir string, n int, g Gap) Tried {
	t := Tried{Gap: g}
	for i, r := range g.Readings {
		name := fmt.Sprintf("zz_precedent_%d%c", n+1, 'a'+i)
		var last Answer
		for again := range 2 {
			a, err := run(dir, name, g.Place, r.Code, g.Args)
			if err != nil {
				t.Dropped = fmt.Sprintf("the version for \"%s\" could not be run: %v", r.Says, err)
				return t
			}
			if again > 0 && !a.Same(last) {
				t.Dropped = fmt.Sprintf("the version for \"%s\" gives a different answer each time, so pass in whatever varies, such as the time", r.Says)
				return t
			}
			last = a
		}
		t.Answers[i] = last
	}
	if t.Answers[0].Same(t.Answers[1]) {
		t.Dropped = "both versions give the same answer: " + t.Answers[0].In(g.Words)
	}
	return t
}

const limit = 60 * time.Second // the first Go build is slow

var packageLine = regexp.MustCompile(`(?m)^package\s+\w+`)

func run(dir, name string, p Place, code string, args []json.RawMessage) (Answer, error) {
	at := filepath.Join(dir, filepath.Dir(filepath.FromSlash(p.File)))
	if strings.HasSuffix(p.File, ".go") {
		return runGo(filepath.Join(at, name), p.Function, code, args)
	}
	file := filepath.Join(at, name+filepath.Ext(p.File))
	if err := os.MkdirAll(at, 0o755); err != nil {
		return Answer{}, err
	}
	if err := os.WriteFile(file, []byte(code), 0o644); err != nil {
		return Answer{}, err
	}
	caller := filepath.Join(at, name+"_run.mjs")
	if err := os.WriteFile(caller, runJS, 0o644); err != nil {
		return Answer{}, err
	}
	in := filepath.Join(at, name+".json")
	mark := token()
	b, _ := json.Marshal(map[string]any{"file": file, "fn": p.Function, "args": args, "mark": mark})
	if err := os.WriteFile(in, b, 0o644); err != nil {
		return Answer{}, err
	}
	res, err := gitx.Run(dir, limit, []string{"TZ=UTC"}, "sh", "-c", `exec node --no-warnings --experimental-strip-types "$0" < "$1"`, caller, in)
	return heard(res, err, mark)
}

func runGo(at, fn, code string, args []json.RawMessage) (Answer, error) {
	if err := os.MkdirAll(at, 0o755); err != nil {
		return Answer{}, err
	}
	if packageLine.MatchString(code) {
		code = packageLine.ReplaceAllString(code, "package main")
	} else {
		code = "package main\n\n" + code
	}
	if err := os.WriteFile(filepath.Join(at, "reading.go"), []byte(code), 0o644); err != nil {
		return Answer{}, err
	}
	a, _ := json.Marshal(args)
	mark := token()
	main := "package main\n\nimport (\n\t\"bytes\"\n\t\"encoding/json\"\n\t\"fmt\"\n\t\"reflect\"\n\t\"strings\"\n)\n\n" + strings.ReplaceAll(callGo, "CALL", "precedentCall") + fmt.Sprintf(`
func main() {
	g, r, err := precedentCall(%s, %q)
	out := map[string]any{}
	switch {
	case err != nil:
		out["error"] = err.Error()
	case r != "":
		out["refuses"] = strings.TrimSpace(r)
	default:
		out["gives"] = json.RawMessage(g)
	}
	b, _ := json.Marshal(out)
	fmt.Printf("\n%%s%%s\n", %q, b)
}
`, fn, a, mark)
	if err := os.WriteFile(filepath.Join(at, "main.go"), []byte(main), 0o644); err != nil {
		return Answer{}, err
	}
	res, err := gitx.Run(at, limit, []string{"TZ=UTC", "GOFLAGS=-mod=mod"}, "go", "run", ".")
	return heard(res, err, mark)
}

// heard finds the marked line among whatever else the code printed.
func heard(res gitx.Result, err error, mark string) (Answer, error) {
	if err != nil {
		return Answer{}, err
	}
	if res.TimedOut {
		return Answer{}, fmt.Errorf("it did not finish within %s", limit)
	}
	for _, l := range strings.Split(res.Out, "\n") {
		if rest, ok := strings.CutPrefix(l, mark); ok {
			var a struct {
				Answer
				Error string `json:"error"`
			}
			if err := json.Unmarshal([]byte(rest), &a); err != nil {
				return Answer{}, err
			}
			if a.Error != "" {
				return Answer{}, errors.New(a.Error)
			}
			return a.Answer, nil
		}
	}
	return Answer{}, errors.New(gist(res.Err))
}

// gist finds the line that says what went wrong.
func gist(s string) string {
	first := ""
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") || strings.HasPrefix(l, "exit status") {
			continue
		}
		if strings.Contains(l, "Error") || strings.Contains(l, ".go:") {
			return l
		}
		if first == "" {
			first = l
		}
	}
	if first == "" {
		return "it ended without an answer"
	}
	return first
}

func token() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// scratch copies the repository so a reading can use the code around it. A
// folder with no commits yet gets an empty one.
func scratch(root string) (string, func(), error) {
	r := gitx.Repo{Dir: root}
	if sha, err := r.SHA("HEAD"); err == nil {
		if s, done, err := gitx.Scratch(root); err == nil {
			if _, err := s.Git("checkout", "-q", "--detach", sha); err == nil {
				return s.Dir, done, nil
			}
			done()
		}
	}
	tmp, err := os.MkdirTemp("", "seaworthy-")
	if err != nil {
		return "", nil, err
	}
	if b, err := os.ReadFile(filepath.Join(root, "go.mod")); err == nil {
		err = os.WriteFile(filepath.Join(tmp, "go.mod"), b, 0o644)
		if err != nil {
			return "", nil, err
		}
	}
	return tmp, func() { os.RemoveAll(tmp) }, nil
}
