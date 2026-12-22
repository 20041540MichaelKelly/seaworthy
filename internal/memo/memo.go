// SPDX-License-Identifier: MIT

// Package memo keeps results on this machine, so that work whose inputs have
// not changed is not done again. A result is found only by a key made of
// everything it depends on, so there is nothing to invalidate.
package memo

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/tools"
)

// Store is where results are kept. A nil Store keeps nothing and finds nothing.
type Store struct {
	dir     string
	machine string
	fresh   bool
}

const keep = 3 * 24 * time.Hour

// Open returns the store for this machine. It returns nil in CI, where pull
// request code could leave a result behind for a later run to find, and when a
// tool has been swapped for a local copy, whose contents cannot be vouched for.
func Open() *Store {
	if on := os.Getenv("CI"); on != "" && on != "false" {
		return nil
	}
	for _, n := range tools.Names() {
		if tools.Overridden(n) {
			return nil
		}
	}
	m, err := machine()
	if err != nil {
		return nil
	}
	return At(filepath.Join(tools.Home(), "results"), m)
}

// At opens a store in a directory, for a machine described by a string.
func At(dir, machine string) *Store {
	if os.MkdirAll(dir, 0o700) != nil {
		return nil
	}
	s := &Store{dir: dir, machine: machine}
	es, _ := os.ReadDir(dir)
	for _, e := range es {
		if i, err := e.Info(); err == nil && time.Since(i.ModTime()) > keep {
			os.RemoveAll(filepath.Join(dir, e.Name()))
		}
	}
	return s
}

// Fresh is the same store, except that it finds nothing. What is worked out
// again takes the place of what was there.
func (s *Store) Fresh() *Store {
	if s == nil {
		return nil
	}
	c := *s
	c.fresh = true
	return &c
}

// machine describes what a result depends on besides the repository: this
// build of Seaworthy and its pinned tools, the languages it runs, and settings.
func machine() (string, error) {
	h := sha256.New()
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	if err := file(h, self); err != nil {
		return "", err
	}
	for _, n := range []string{"node", "npm", "pnpm", "yarn", "python3", "go", "google-chrome", "chromium"} {
		p, err := exec.LookPath(n)
		if err != nil {
			continue
		}
		if real, err := filepath.EvalSymlinks(p); err == nil {
			p = real
		}
		if st, err := os.Stat(p); err == nil {
			io.WriteString(h, "\x00"+p+st.ModTime().String())
		}
	}
	env := os.Environ()
	sort.Strings(env)
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		if k != "PATH" && k != "NODE_ENV" && k != "NODE_OPTIONS" && k != "TZ" && k != "LANG" && k != "PYTHONPATH" && k != "GOFLAGS" &&
			!strings.HasPrefix(k, "SEAWORTHY_") && !strings.HasPrefix(k, "CUSTOMS_") && !strings.HasPrefix(k, "WATERTIGHT_") {
			continue
		}
		io.WriteString(h, "\x00"+kv+"\x00")
		if st, err := os.Stat(v); err == nil && st.Mode().IsRegular() {
			file(h, v) // a setting that names a file means what the file says
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func file(w io.Writer, p string) error {
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(w, f)
	return err
}

// Folder describes a folder's contents, for use in a key.
func Folder(dir string) string {
	if dir == "" {
		return ""
	}
	h := sha256.New()
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			io.WriteString(h, err.Error())
			return nil
		}
		if d.Type().IsRegular() {
			io.WriteString(h, "\x00"+p+"\x00")
			file(h, p)
		}
		return nil
	})
	return hex.EncodeToString(h.Sum(nil))
}

// Packages describes what is installed in a node_modules folder. The package
// managers write down what they did, so the packages need not be read.
func Packages(dir string) string {
	if dir == "" {
		return ""
	}
	h := sha256.New()
	for _, f := range []string{".package-lock.json", ".modules.yaml", ".yarn-state.yml", ".yarn-integrity"} {
		file(h, filepath.Join(dir, f))
	}
	if st, err := os.Stat(dir); err == nil {
		io.WriteString(h, dir+st.ModTime().String())
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Key names a result by everything it depends on.
func (s *Store) Key(parts ...any) string {
	if s == nil {
		return ""
	}
	b, err := json.Marshal(append([]any{s.machine}, parts...))
	if err != nil {
		return ""
	}
	x := sha256.Sum256(b)
	return hex.EncodeToString(x[:])
}

// Get reads a result, and says whether there was one.
func (s *Store) Get(key string, into any) bool {
	if s == nil || s.fresh || key == "" {
		return false
	}
	b, err := os.ReadFile(filepath.Join(s.dir, key, "result.json"))
	return err == nil && json.Unmarshal(b, into) == nil
}

// Put keeps a result. fill, if given, adds files to the folder beside it. The
// result appears all at once, or not at all.
func (s *Store) Put(key string, v any, fill func(dir string) error) {
	if s == nil || key == "" {
		return
	}
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	tmp, err := os.MkdirTemp(s.dir, "new-")
	if err != nil {
		return
	}
	defer os.RemoveAll(tmp)
	if fill != nil && fill(tmp) != nil || os.WriteFile(filepath.Join(tmp, "result.json"), b, 0o600) != nil {
		return
	}
	at := filepath.Join(s.dir, key)
	os.RemoveAll(at)
	os.Rename(tmp, at)
}

// Dir is the folder a result was kept in.
func (s *Store) Dir(key string) string { return filepath.Join(s.dir, key) }
