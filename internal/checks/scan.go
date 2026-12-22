// SPDX-License-Identifier: MIT

package checks

import (
	"sort"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/gitx"
	"github.com/20041540MichaelKelly/seaworthy/internal/model"
	"github.com/20041540MichaelKelly/seaworthy/internal/policy"
	"github.com/20041540MichaelKelly/seaworthy/internal/vuln"
)

// Scan looks up everything a commit locks, not only what a change brings in.
// Vulnerabilities are found in old packages too, long after they were merged.
// It reads lockfiles and runs nothing.
func Scan(r gitx.Repo, sha string, p *policy.Policy, src vuln.Source, now time.Time) (*model.Scan, error) {
	ps, err := Locked(r, sha)
	if err != nil {
		return nil, err
	}
	if src == nil {
		src = vuln.FromEnv()
	}
	out := &model.Scan{Schema: 1, Commit: sha, At: now.UTC(), Packages: map[string]int{}}
	where := map[string][]string{}
	for _, x := range ps {
		if fs := where[x.Key()]; len(fs) == 0 || fs[len(fs)-1] != x.File {
			where[x.Key()] = append(fs, x.File)
		}
	}
	uniq := vuln.Unique(ps)
	for _, x := range uniq {
		out.Packages[x.Ecosystem]++
	}
	if len(uniq) == 0 {
		return out, nil
	}
	hits, err := src.Lookup(uniq)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(hits, func(i, j int) bool {
		a, b := hits[i], hits[j]
		if a.Malware != b.Malware {
			return a.Malware
		}
		if x, y := vuln.Rank(a.Severity), vuln.Rank(b.Severity); x != y {
			return x > y
		}
		return a.Package.Key() < b.Package.Key()
	})
	for _, h := range hits {
		f := known(h, p)
		f.Check = "security"
		out.Findings = append(out.Findings, f)
		out.Files = append(out.Files, where[h.Package.Key()])
	}
	p.Waive(out.Findings, now)
	return out, nil
}
