// SPDX-License-Identifier: MIT

package render

import (
	_ "embed"
	"encoding/base64"
	"fmt"
	"html/template"
	"io"
	"strings"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/model"
)

//go:embed board.html
var boardHTML string

//go:embed fonts/b612-400.woff2
var font400 []byte

//go:embed fonts/b612-700.woff2
var font700 []byte

type column struct {
	Slot model.Slot
	PR   *model.PR
	Tied []tied
}
type tied struct {
	Slot model.Slot
	PR   *model.PR
}
type boardPlan struct {
	*model.Plan
	Headline, Proof string
	Columns         []column
	Loose, Fix      []tied
	Soft            []model.Conflict
	Checks          []string
	ID              int
}

// Board writes one page covering any number of repositories. It needs no
// network, so it can sit on an internal share.
func Board(w io.Writer, plans []*model.Plan) error {
	var bs []boardPlan
	total, now := 0, 0
	for i, p := range plans {
		b := boardPlan{Plan: p, Headline: Headline(p), Proof: Proof(p), ID: i}
		at := map[string]int{}
		for _, s := range p.In(model.Merge) {
			at[s.Name] = len(b.Columns)
			b.Columns = append(b.Columns, column{Slot: s, PR: p.PR(s.Name)})
		}
		for _, s := range p.In(model.Hold) {
			t := tied{s, p.PR(s.Name)}
			if c, ok := at[s.WaitFor]; ok {
				b.Columns[c].Tied = append(b.Columns[c].Tied, t)
			} else {
				b.Loose = append(b.Loose, t)
			}
		}
		for _, s := range p.In(model.Fix) {
			b.Fix = append(b.Fix, tied{s, p.PR(s.Name)})
		}
		for _, c := range p.Conflicts {
			if !c.Hard {
				b.Soft = append(b.Soft, c)
			}
		}
		b.Checks = Columns(p)
		total, now = total+len(p.PRs), now+len(b.Columns)
		bs = append(bs, b)
	}
	f4, f7 := Fonts()
	t, err := template.New("board").Funcs(template.FuncMap{
		"cell":  Cell,
		"title": func(s string) string { return strings.ToUpper(s[:1]) + s[1:] },
		"ask":   ask,
		"word": func(s model.Status) string {
			return map[model.Status]string{model.Pass: "Pass", model.Warned: "Look", model.Blocked: "Stop", model.Unknown: "Unproven", model.Skipped: "n/a", model.Waiting: "Wait"}[s]
		},
		"must": func(p *model.PR) []model.Finding { return p.Problems(model.Block) },
		"open": func(p *model.PR) []model.Finding { return p.Problems(model.Open) },
		"look": func(p *model.PR) []model.Finding { return p.Problems(model.Warn) },
		"at":   at,
		"num": func(p *model.PR) string {
			if p.Number > 0 {
				return fmt.Sprintf("#%d", p.Number)
			}
			return ""
		},
		"when":  func(t time.Time) string { return t.Format("2 January 2006, 15:04 MST") },
		"lines": func(s string) []string { return strings.Split(s, "\n") },
		"short": func(s string) string { return s[:min(7, len(s))] },
	}).Parse(boardHTML)
	if err != nil {
		return err
	}
	return t.Execute(w, map[string]any{"Plans": bs, "Total": total, "Now": now, "F4": template.CSS(f4), "F7": template.CSS(f7)})
}

// Fonts is the board's typeface, regular and bold, for use in a style sheet.
func Fonts() (regular, bold string) {
	uri := func(b []byte) string {
		return "url(data:font/woff2;base64," + base64.StdEncoding.EncodeToString(b) + ")"
	}
	return uri(font400), uri(font700)
}
