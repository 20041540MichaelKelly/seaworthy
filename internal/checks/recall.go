// SPDX-License-Identifier: MIT

package checks

import (
	"os"
	"path/filepath"

	"github.com/20041540MichaelKelly/seaworthy/internal/memo"
	"github.com/20041540MichaelKelly/seaworthy/internal/model"
)

// ---- What was already worked out ----

// key names this pull request's answers by everything they depend on, other
// than security, which is never recalled. The day is part of it because
// waivers run out, and so that nothing is relied on for longer than that.
func (c Context) key() string {
	if c.Memo == nil {
		return ""
	}
	asked := ""
	if ps := c.Policy.Projects(); len(ps) > 0 {
		asked = Mentioned(c.Repo, c.Base, c.Head, c.About, ps).Basis(c.Tickets)
	}
	return c.Memo.Key("answers", c.Base, c.Head, c.Policy.Hash(), c.Now.UTC().Format("2006-01-02"),
		c.Policy.Results, c.Policy.Verify, c.Policy.Auto, c.Tickets, asked, memo.Packages(c.Modules), memo.Folder(c.QA))
}

func (c Context) recall(key string) ([]model.Check, bool) {
	var out []model.Check
	if !c.Memo.Get(key, &out) || len(out) == 0 {
		return nil, false
	}
	for i := range out {
		out[i].Seconds = 0
		for j, d := range out[i].Evidence { // kept by name; put back where it is wanted now
			if c.Evidence == "" {
				out[i].Evidence = nil
				break
			}
			to := filepath.Join(c.Evidence, d)
			os.RemoveAll(to)
			if copyDir(filepath.Join(c.Memo.Dir(key), d), to) != nil {
				return nil, false
			}
			out[i].Evidence[j] = to
		}
	}
	return out, true
}

// remember keeps answers for next time. If anything could not be settled, none
// are kept: next time it might be, and the wait is worth it.
func (c Context) remember(key string, cs []model.Check) {
	if c.Memo == nil || key == "" {
		return
	}
	kept := make([]model.Check, len(cs))
	copy(kept, cs)
	var dirs []string
	for i, x := range cs {
		if x.Status == model.Unknown && !x.Final {
			return
		}
		kept[i].Evidence = nil
		for _, d := range x.Evidence {
			dirs = append(dirs, d)
			kept[i].Evidence = append(kept[i].Evidence, filepath.Base(d))
		}
		if x.Name == "trial" && c.Evidence == "" && len(x.Findings) > 0 {
			return // there is evidence to look at, and nobody asked for it to be kept
		}
	}
	c.Memo.Put(key, kept, func(dir string) error {
		for _, d := range dirs {
			if err := copyDir(d, filepath.Join(dir, filepath.Base(d))); err != nil {
				return err
			}
		}
		return nil
	})
}
