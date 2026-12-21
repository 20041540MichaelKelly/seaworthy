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
	Gates           []string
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
		seen := map[string]bool{"policy": true}
		for _, pr := range p.PRs {
			for _, g := range pr.Gates {
				if !seen[g.Name] {
					seen[g.Name] = true
					b.Gates = append(b.Gates, g.Name)
				}
			}
		}
		total, now = total+len(p.PRs), now+len(b.Columns)
		bs = append(bs, b)
	}
	uri := func(b []byte) template.CSS {
		return template.CSS("url(data:font/woff2;base64," + base64.StdEncoding.EncodeToString(b) + ")")
	}
	t, err := template.New("board").Funcs(template.FuncMap{
		"gate": func(p *model.PR, name string) model.Gate {
			for _, g := range p.Gates {
				if g.Name == name {
					return g
				}
			}
			return model.Gate{Name: name, Status: model.Skipped, Summary: "off"}
		},
		"word": func(s model.Status) string {
			return map[model.Status]string{model.Pass: "Pass", model.Warned: "Look", model.Blocked: "Stop", model.Unknown: "Unproven", model.Skipped: "n/a"}[s]
		},
		"must": func(p *model.PR) []model.Finding { return p.Problems(model.Block) },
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
	return t.Execute(w, map[string]any{"Plans": bs, "Total": total, "Now": now, "F4": uri(font400), "F7": uri(font700)})
}
