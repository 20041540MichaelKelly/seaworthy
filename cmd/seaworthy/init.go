// SPDX-License-Identifier: MIT

package main

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/20041540MichaelKelly/seaworthy/internal/policy"
)

//go:embed templates
var templates embed.FS

var (
	action = regexp.MustCompile(`^[\w.-]+/[\w.-]+@[\w./-]+$`)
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
	p.Detect(func(f string) ([]byte, bool) { b, err := os.ReadFile(filepath.Join(root, f)); return b, err == nil })
	if len(p.Verify) == 0 {
		fmt.Println("\nNo tests were recognised. Add the commands that prove your project works to \"verify\" in seaworthy.json.")
	} else {
		fmt.Println("\nAfter each merge it will run: " + strings.Join(p.Verify, ", then "))
	}
	if p.Results == nil {
		fmt.Println("Set \"results\" to a command that prints JUnit XML, so it can tell which test failed.")
	}
	fmt.Println("\nCommit these to your default branch, then require the \"seaworthy\" status in branch protection.")
	return nil
}
