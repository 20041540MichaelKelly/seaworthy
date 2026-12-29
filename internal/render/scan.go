// SPDX-License-Identifier: MIT

package render

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/20041540MichaelKelly/seaworthy/internal/model"
)

// ScanTitle is a scan in one sentence. It is also the issue's title, so it
// changes only when the count does.
func ScanTitle(s *model.Scan) string {
	t := vulnerable(s)
	switch n := s.Open(); {
	case n == 1:
		t += ", and 1 way in that does not ask who is calling"
	case n > 1:
		t += fmt.Sprintf(", and %d ways in that do not ask who is calling", n)
	}
	return t
}

func vulnerable(s *model.Scan) string {
	bad, rest := s.Count()
	n := func(k int) string {
		if k == 1 {
			return "1 known vulnerability"
		}
		return fmt.Sprintf("%d known vulnerabilities", k)
	}
	switch {
	case bad == 0 && rest == 0:
		return "No known vulnerabilities in the packages in use"
	case bad == 0:
		return n(rest) + " in the packages in use, none serious enough to block"
	case rest == 0:
		return n(bad) + " to fix in the packages in use"
	}
	return fmt.Sprintf("%s to fix in the packages in use, and %d less serious", n(bad), rest)
}

func looked(s *model.Scan) string {
	var ks, out []string
	for k := range s.Packages {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	for _, k := range ks {
		out = append(out, fmt.Sprintf("%d from %s", s.Packages[k], k))
	}
	if len(out) == 0 {
		return "No lockfiles were found, so there was nothing to look up."
	}
	return "Looked up " + strings.Join(out, ", ") + ", direct and indirect."
}

// ScanText writes a scan for a terminal.
func ScanText(w io.Writer, s *model.Scan, colour bool) {
	k := paint{colour}
	fmt.Fprintf(w, "\n%s\n  %s\n", k.c("1", ScanTitle(s)), k.c("2", looked(s)))
	for i, f := range s.Findings {
		m := k.c("33", "look")
		if f.Level == model.Block {
			m = k.c("1;31", "STOP")
		}
		if f.Waived != "" {
			m = k.c("2", "ok  ")
		}
		fmt.Fprintf(w, "\n  %s  %s  %s\n", m, f.Title, k.c("2", f.Rule))
		for _, x := range [][2]string{{"what", f.Detail}, {"at  ", strings.Join(s.Files[i], ", ")}, {"fix ", f.Fix}, {"accepted", f.Waived}} {
			if x[1] != "" {
				fmt.Fprintf(w, "        %s %s\n", x[0], x[1])
			}
		}
	}
	for _, f := range s.Doors {
		m := k.c("33", "look")
		if f.Waived != "" {
			m = k.c("2", "ok  ")
		}
		fmt.Fprintf(w, "\n  %s  %s\n        at   %s\n        why  %s\n        fix  %s\n", m, f.Title, at(f), f.Detail, f.Fix)
	}
	fmt.Fprintln(w)
}

// ScanMarkdown is a scan for an issue or a job summary. It carries no time, so
// an unchanged result leaves the issue alone.
func ScanMarkdown(s *model.Scan) string {
	var o strings.Builder
	fmt.Fprintf(&o, "## %s\n\n%s On %s.\n\n", ScanTitle(s), looked(s), code(s.Branch))
	var ok []string
	table := false
	for i, f := range s.Findings {
		if f.Waived != "" {
			ok = append(ok, fmt.Sprintf("- %s (%s): %s", md(f.Title), md(f.Rule), md(f.Waived)))
			continue
		}
		if !table {
			table = true
			o.WriteString("| | What | Where | Fix |\n|---|---|---|---|\n")
		}
		m := "⚠️"
		if f.Level == model.Block {
			m = "❌"
		}
		var at []string
		for _, x := range s.Files[i] {
			at = append(at, code(x))
		}
		fmt.Fprintf(&o, "| %s | **%s**. %s [%s](https://osv.dev/vulnerability/%s) | %s | %s |\n", m, md(f.Title), md(f.Detail), md(f.Rule), advisory(f.Rule), strings.Join(at, ", "), md(f.Fix))
	}
	if s.Open() > 0 {
		o.WriteString("\n### Ways in that do not ask who is calling\n\n")
	}
	for _, f := range s.Doors {
		if f.Waived != "" {
			ok = append(ok, fmt.Sprintf("- %s in %s: %s", md(f.Title), code(at(f)), md(f.Waived)))
			continue
		}
		fmt.Fprintf(&o, "- **%s** in %s. %s %s\n", md(f.Title), code(at(f)), md(f.Detail), md(f.Fix))
	}
	if len(ok) > 0 {
		fmt.Fprintf(&o, "\n### Accepted for now\n\n%s\n", strings.Join(ok, "\n"))
	}
	return o.String()
}

func advisory(id string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' {
			return r
		}
		return -1
	}, id)
}
