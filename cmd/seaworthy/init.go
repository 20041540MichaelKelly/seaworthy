// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/gitx"
	"github.com/20041540MichaelKelly/seaworthy/internal/policy"
	"github.com/20041540MichaelKelly/seaworthy/internal/tools"
)

//go:embed templates
var templates embed.FS

var (
	action = regexp.MustCompile(`^[\w.-]+/[\w.-]+@[\w./-]+$`)
	commit = regexp.MustCompile(`^[0-9a-f]{40}$`)
	tag    = regexp.MustCompile(`^[\w.-]+$`)
	kubeRe = regexp.MustCompile(`^(1\.\d+):(1\.\d+)$`)
)

// scaffold writes the policy and the workflows. It never overwrites a policy.
func scaffold(root, from, runner, kube, projects string) error {
	if !action.MatchString(from) {
		return errors.New("--from needs OWNER/REPO@REF")
	}
	labels := strings.Split(runner, ",")
	for _, l := range labels {
		if !tag.MatchString(l) {
			return errors.New("--runner needs a label, or several separated by commas")
		}
	}
	run := labels[0]
	if len(labels) > 1 {
		run = "[" + strings.Join(labels, ", ") + "]"
	}
	// Nearly everything has a default, so the file says only what is particular to this repository.
	pol := map[string]any{"vulnerabilities": "high"}
	if kube != "" {
		m := kubeRe.FindStringSubmatch(kube)
		if m == nil {
			return errors.New("--kubernetes needs CURRENT:TARGET, for example 1.35:1.36")
		}
		pol["kubernetes"] = map[string]any{"from": m[1], "to": m[2]}
	}
	if projects != "" {
		pol["tickets"] = map[string]any{"projects": strings.Split(projects, ",")}
	}
	b, err := json.MarshalIndent(pol, "", "  ")
	if err != nil {
		return err
	}
	p, err := policy.Parse(b)
	if err != nil {
		return err
	}
	dst := filepath.Join(root, "seaworthy.json")
	if _, err := os.Stat(dst); err == nil {
		fmt.Println("kept     seaworthy.json")
	} else if err := os.WriteFile(dst, append(b, '\n'), 0o644); err != nil {
		return err
	} else {
		fmt.Println("wrote    seaworthy.json")
	}
	origin, _ := (gitx.Repo{Dir: root}).Git("remote", "get-url", "origin")
	hosted := origin == "" || strings.Contains(strings.ToLower(origin), "github")
	if hosted {
		from = pinned(from)
		if err := workflows(root, from, run); err != nil {
			return err
		}
	} else {
		fmt.Println("skipped  the workflows, because this repository is not on GitHub. Pull requests there are not judged; `seaworthy plan` still judges the branches here")
	}
	p.Detect(func(f string) ([]byte, bool) { b, err := os.ReadFile(filepath.Join(root, f)); return b, err == nil })
	if len(p.Verify) == 0 {
		fmt.Println("\nNo tests were recognised. Add the commands that prove your project works to \"verify\" in seaworthy.json.")
	} else {
		fmt.Println("\nAfter each merge it will run: " + strings.Join(p.Verify, ", then "))
	}
	if p.Results == nil {
		fmt.Println("Set \"results\" to a command that prints JUnit XML, so it can tell which test failed.")
	}
	fmt.Println("\nCommit these. They take effect once they are on the default branch.")
	if !hosted {
		return nil
	}
	fmt.Println("\nFor a person to do, once:\n  - Require the \"seaworthy\" status in branch protection, so that nothing merges without it.")
	var shut, unsure []string
	for _, n := range tools.Names() {
		switch private(tools.Lock()[n].Repo) {
		case "yes":
			shut = append(shut, n)
		case "unknown":
			unsure = append(unsure, n)
		}
	}
	if len(shut) > 0 {
		fmt.Printf("  - Add a read-only GitHub token as the repository secret SEAWORTHY_TOOLS_TOKEN. These parts are private: %s.\n", strings.Join(shut, ", "))
	} else if len(unsure) > 0 {
		fmt.Printf("  - If any of these parts are private, add a read-only GitHub token as the repository secret SEAWORTHY_TOOLS_TOKEN: %s. That could not be looked up from here.\n", strings.Join(unsure, ", "))
	}
	if at, _, _ := strings.Cut(from, "@"); private("https://github.com/"+at) == "yes" {
		fmt.Printf("  - Let this repository use %s, which is private: in its Settings, Actions, General, Access.\n", at)
	}
	return nil
}

func workflows(root, from, run string) error {
	dir := filepath.Join(root, ".github", "workflows")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, n := range []string{"seaworthy.yml", "seaworthy-plan.yml", "seaworthy-scan.yml"} {
		b, err := templates.ReadFile("templates/" + n)
		if err != nil {
			return err
		}
		s := strings.NewReplacer("__ACTION__", from, "__RUNNER__", run).Replace(string(b))
		if err := os.WriteFile(filepath.Join(dir, n), []byte(s), 0o644); err != nil {
			return err
		}
		fmt.Println("wrote    .github/workflows/" + n)
	}
	return nil
}

// pinned turns a branch or tag into the commit it is at now, so that what runs
// changes only when someone changes it. If that cannot be looked up it stays as it was.
func pinned(from string) string {
	repo, ref, _ := strings.Cut(from, "@")
	if commit.MatchString(ref) {
		return from
	}
	ctx, stop := context.WithTimeout(context.Background(), 20*time.Second)
	defer stop()
	c := exec.CommandContext(ctx, "git", "ls-remote", "https://github.com/"+repo, ref)
	c.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := c.Output()
	if sha, _, _ := strings.Cut(string(out), "\t"); err == nil && commit.MatchString(sha) {
		fmt.Printf("pinned   %s to %.7s\n", from, sha)
		return repo + "@" + sha + " # " + ref
	}
	return from
}

// private says whether a repository can only be read by signing in: yes, no or unknown.
func private(url string) string {
	res, err := (&http.Client{Timeout: 5 * time.Second}).Get(url)
	if err != nil {
		return "unknown"
	}
	res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
		return "no"
	case http.StatusNotFound:
		return "yes"
	}
	return "unknown"
}
