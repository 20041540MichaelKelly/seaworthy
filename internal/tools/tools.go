// SPDX-License-Identifier: MIT

// Package tools installs and locates the tools Seaworthy drives. Each one is
// pinned to a commit in tools.lock.json and runs as a separate program.
package tools

import (
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

//go:embed tools.lock.json
var lockfile []byte

// Tool is one pinned dependency.
type Tool struct {
	Repo    string `json:"repo"`
	Commit  string `json:"commit"`
	Build   string `json:"build,omitempty"`   // Go package to build
	Script  string `json:"script,omitempty"`  // or Node entry point
	Package string `json:"package,omitempty"` // an npm package it can use, at an exact version
	Licence string `json:"licence"`
}

// Lock returns every pinned tool.
func Lock() map[string]Tool {
	var m map[string]Tool
	if err := json.Unmarshal(lockfile, &m); err != nil {
		panic(err)
	}
	return m
}

// Names lists the tools in a stable order.
func Names() []string {
	var out []string
	for n := range Lock() {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Home is where Seaworthy keeps what it can fetch or work out again.
func Home() string {
	if d := os.Getenv("SEAWORTHY_HOME"); d != "" {
		return d
	}
	c, err := os.UserCacheDir()
	if err != nil {
		c = os.TempDir()
	}
	return filepath.Join(c, "seaworthy")
}

func dirFor(name string) string {
	return filepath.Join(Home(), "tools", name+"-"+Lock()[name].Commit[:12])
}

// Command returns the argv prefix that runs a tool. SEAWORTHY_<TOOL> overrides
// the pinned copy with a program or script of your own.
func Command(name string) ([]string, error) {
	t, ok := Lock()[name]
	if !ok {
		return nil, fmt.Errorf("unknown tool %q", name)
	}
	p := override(name)
	if p == "" {
		p = filepath.Join(dirFor(name), "bin", name)
		if t.Script != "" {
			p = filepath.Join(dirFor(name), t.Script)
		}
	}
	if _, err := os.Stat(p); err != nil {
		return nil, fmt.Errorf("%s is not installed; run: seaworthy setup", name)
	}
	if strings.HasSuffix(p, ".mjs") || strings.HasSuffix(p, ".js") {
		return []string{"node", "--no-warnings", p}, nil
	}
	return []string{p}, nil
}

var fetching sync.Map // one lock for each tool

// Ready returns the command for a tool, fetching it first if this is the first
// time it is needed. An override that points nowhere is an error, not a cue to fetch.
func Ready(name string) ([]string, error) {
	cmd, err := Command(name)
	if err == nil || override(name) != "" {
		return cmd, err
	}
	l, _ := fetching.LoadOrStore(name, &sync.Mutex{})
	l.(*sync.Mutex).Lock()
	defer l.(*sync.Mutex).Unlock()
	if err := Install(name); err != nil {
		return nil, err
	}
	return Command(name)
}

// Overridden says whether a tool of your own is used in place of the pinned one.
func Overridden(name string) bool { return override(name) != "" }

func override(name string) string {
	return os.Getenv("SEAWORTHY_" + strings.ToUpper(strings.ReplaceAll(name, "-", "_")))
}

// Install fetches one tool at its pinned commit and builds it if needed.
func Install(name string) error {
	t := Lock()[name]
	if _, err := Command(name); err == nil {
		return nil
	}
	dst := dirFor(name)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dst), name+"-tmp-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	env := os.Environ()
	if tok := os.Getenv("SEAWORTHY_TOOLS_TOKEN"); tok != "" {
		// Passed through the environment so it is never written to disk or shown in argv.
		auth := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + tok))
		env = append(env, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.https://github.com/.extraheader", "GIT_CONFIG_VALUE_0=AUTHORIZATION: basic "+auth)
	}
	run := func(cmd string, args ...string) error {
		c := exec.Command(cmd, args...)
		c.Dir, c.Env = tmp, append(env, "GIT_TERMINAL_PROMPT=0", "GOWORK=off", "GOFLAGS=")
		if out, err := c.CombinedOutput(); err != nil {
			if strings.Contains(string(out), "could not read Username") {
				return fmt.Errorf("%s is in a private repository that cannot be read from here. Give SEAWORTHY_TOOLS_TOKEN a read-only GitHub token; in a workflow, that is a repository secret of the same name", name)
			}
			return fmt.Errorf("%s: %s %s failed: %s", name, cmd, args[0], strings.TrimSpace(string(out)))
		}
		return nil
	}
	steps := [][]string{{"git", "init", "-q"}, {"git", "fetch", "-q", "--depth", "1", t.Repo, t.Commit}, {"git", "checkout", "-q", "FETCH_HEAD"}}
	if t.Build != "" {
		steps = append(steps, []string{"go", "build", "-trimpath", "-o", filepath.Join("bin", name), t.Build})
	}
	for _, s := range steps {
		if err := run(s[0], s[1:]...); err != nil {
			return err
		}
	}
	if t.Package != "" {
		// Only part of what it does needs this, and it says so itself when it is missing.
		run("npm", "install", "--no-save", "--no-package-lock", "--ignore-scripts", "--no-audit", "--no-fund", t.Package)
	}
	os.RemoveAll(dst)
	return os.Rename(tmp, dst)
}
