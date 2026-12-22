// SPDX-License-Identifier: MIT

package checks

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/20041540MichaelKelly/seaworthy/internal/model"
)

// ---- Screens: does it work for someone using it? ----

var (
	qaHead   = regexp.MustCompile(`(?m)^### (F-\w+):\s*(.+)$`)
	qaStatus = regexp.MustCompile(`Status:\s*(FAIL|SUSPICIOUS|SPEC-GAP|BLOCKED)`)
	qaSev    = regexp.MustCompile(`(?i)Severity[^:\n]*:\s*(S[1-4])`)
)

// screens joins what an exploratory run found (Edgehound, which needs Claude
// Code and a person) with what Watertight saw in a browser. If neither looked
// and something on screen changed, it says so.
func screens(e *evidence) model.Check {
	out := model.Check{}
	auto := e.proof.findings("screens")
	if e.QA == "" {
		for _, f := range auto {
			if strings.Contains(f.Title, "nothing opened the app in a browser") {
				f.Title = "Something on screen changed and nobody has opened it"
				f.Fix = "Run /edgehound:review-pr in Claude Code, or add the page to watertight.probes.json."
				f.Rule = "not-opened"
			}
			out.Findings = append(out.Findings, f)
		}
		if len(auto) == 0 {
			if seen(e.proof) {
				out.Summary = "opened in a browser, nothing wrong"
				return out
			}
			return model.Check{Status: model.Skipped, Summary: "nothing on screen changed"}
		}
		out.Summary = plural(len(auto), "finding")
		return out
	}
	p := e.QA
	if st, err := os.Stat(p); err == nil && st.IsDir() {
		p = filepath.Join(p, "findings.md")
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return failed("cannot read the QA run: %v", err)
	}
	for _, f := range auto { // someone has opened it, so only what the browser found still counts
		if !strings.Contains(f.Title, "nothing opened the app in a browser") {
			out.Findings = append(out.Findings, f)
		}
	}
	s := string(b)
	at := qaHead.FindAllStringSubmatchIndex(s, -1)
	for i, m := range at {
		end := len(s)
		if i+1 < len(at) {
			end = at[i+1][0]
		}
		body, status, sev := s[m[1]:end], "", ""
		if x := qaStatus.FindStringSubmatch(body); x != nil {
			status = x[1]
		}
		if x := qaSev.FindStringSubmatch(body); x != nil {
			sev = strings.ToUpper(x[1])
		}
		lv := model.Warn
		if status == "FAIL" && (sev == "S1" || sev == "S2") {
			lv = model.Block
		} else if status == "BLOCKED" {
			lv = model.Info
		}
		out.Findings = append(out.Findings, model.Finding{Rule: s[m[2]:m[3]], Level: lv, Title: strings.TrimSpace(s[m[4]:m[5]]), Detail: "Found by using it. " + strings.TrimSpace(status+" "+sev) + "."})
	}
	out.Summary = plural(len(out.Findings), "finding") + " from using it"
	return out
}

func seen(p *proof) bool {
	if p != nil {
		for _, g := range p.Gates {
			if belongs(g.ID) == "screens" && g.Status == "pass" {
				return true
			}
		}
	}
	return false
}
