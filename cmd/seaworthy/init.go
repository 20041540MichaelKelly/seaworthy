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
)

//go:embed templates
var templates embed.FS

var (
	action = regexp.MustCompile(`^[\w.-]+/[\w.-]+@[\w./-]+$`)
	tag    = regexp.MustCompile(`^[\w.-]+$`)
	kubeRe = regexp.MustCompile(`^(1\.\d+):(1\.\d+)$`)
)

// scaffold writes the policy and the workflows. It never overwrites a policy.
func scaffold(root, from, runner, kube string) error {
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
	ship := map[string]any{"mode": "off"}
	if kube != "" {
		m := kubeRe.FindStringSubmatch(kube)
		if m == nil {
			return errors.New("--kubernetes needs CURRENT:TARGET, for example 1.35:1.36")
		}
		ship = map[string]any{"mode": "block", "current": m[1], "target": m[2], "paths": []string{"."}}
	}
	verify := []string{}
	if _, err := os.Stat(filepath.Join(root, "package.json")); err == nil {
		if _, err := os.Stat(filepath.Join(root, "package-lock.json")); err == nil {
			verify = append(verify, "npm ci --no-audit --no-fund")
		}
		verify = append(verify, "npm test")
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
		verify = append(verify, "go vet ./...", "go test ./...")
	}
	pol, err := json.MarshalIndent(map[string]any{
		"gates": map[string]any{"customs": map[string]string{"mode": "block"}, "watertight": map[string]string{"mode": "block"},
			"clash": map[string]string{"mode": "block"}, "shipshape": ship, "edgehound": map[string]string{"mode": "warn"}},
		"verify": verify, "waivers": []any{},
	}, "", "  ")
	if err != nil {
		return err
	}
	dst := filepath.Join(root, "seaworthy.json")
	if _, err := os.Stat(dst); err == nil {
		fmt.Println("kept     seaworthy.json")
	} else if err := os.WriteFile(dst, append(pol, '\n'), 0o644); err != nil {
		return err
	} else {
		fmt.Println("wrote    seaworthy.json")
	}
	dir := filepath.Join(root, ".github", "workflows")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, n := range []string{"seaworthy.yml", "seaworthy-plan.yml"} {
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
	if len(verify) == 0 {
		fmt.Println("\nAdd the commands that prove your project works to \"verify\" in seaworthy.json.")
	}
	fmt.Println("\nCommit these to your default branch, then require the \"seaworthy\" status in branch protection.")
	return nil
}
