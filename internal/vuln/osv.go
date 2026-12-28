// SPDX-License-Identifier: MIT

package vuln

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Levels, least serious first. Unknown means the database gives no rating.
var Levels = []string{"unknown", "low", "medium", "high", "critical"}

// Rank orders severities. An unrated one ranks lowest, and is still reported.
func Rank(level string) int {
	for i, l := range Levels {
		if l == level {
			return i
		}
	}
	return 0
}

// Hit is one known problem with one package version.
type Hit struct {
	Package  Package  `json:"package"`
	ID       string   `json:"id"` // a CVE where there is one
	Others   []string `json:"others,omitempty"`
	Summary  string   `json:"summary"`
	Severity string   `json:"severity"`
	Fixed    string   `json:"fixed,omitempty"` // first version without it
	Malware  bool     `json:"malware,omitempty"`
}

// Source answers which known problems affect a set of packages.
type Source interface {
	Lookup([]Package) ([]Hit, error)
}

// FromEnv uses osv.dev, a mirror named by SEAWORTHY_OSV_URL, or a file named by
// SEAWORTHY_OSV_FILE for demos and machines with no internet.
func FromEnv() Source {
	if f := os.Getenv("SEAWORTHY_OSV_FILE"); f != "" {
		return fixture(f)
	}
	u := os.Getenv("SEAWORTHY_OSV_URL")
	if u == "" {
		u = "https://api.osv.dev"
	}
	return &OSV{URL: strings.TrimRight(u, "/"), HTTP: &http.Client{Timeout: 30 * time.Second}}
}

type fixture string

func (f fixture) Lookup(ps []Package) ([]Hit, error) {
	b, err := os.ReadFile(string(f))
	if err != nil {
		return nil, err
	}
	var all map[string][]Hit
	if err := json.Unmarshal(b, &all); err != nil {
		return nil, fmt.Errorf("%s: %w", string(f), err)
	}
	var out []Hit
	for _, p := range ps {
		for _, h := range all[p.Key()] {
			h.Package = p
			out = append(out, h)
		}
	}
	return out, nil
}

// OSV talks to osv.dev. It sends package names and versions, nothing else.
type OSV struct {
	URL  string
	HTTP *http.Client

	mu   sync.Mutex
	seen map[string]*record
}

type record struct {
	ID        string
	Summary   string
	Details   string
	Aliases   []string
	Withdrawn string
	Severity  []struct{ Type, Score string }
	Affected  []struct {
		Package struct{ Ecosystem, Name string }
		Ranges  []struct {
			Type   string
			Events []struct{ Introduced, Fixed string }
		}
	}
	DatabaseSpecific struct {
		Severity string
		CWEs     []string `json:"cwe_ids"`
	} `json:"database_specific"`
}

func (o *OSV) call(method, path string, in, out any) error {
	var last error
	for try := 0; try < 3; try++ {
		if try > 0 {
			time.Sleep(time.Duration(try) * 700 * time.Millisecond)
		}
		var body io.Reader
		if in != nil {
			b, err := json.Marshal(in)
			if err != nil {
				return err
			}
			body = bytes.NewReader(b)
		}
		req, err := http.NewRequest(method, o.URL+path, body)
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		res, err := o.HTTP.Do(req)
		if err != nil {
			last = err
			continue
		}
		b, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
		res.Body.Close()
		if err != nil {
			last = err
			continue
		}
		if res.StatusCode == http.StatusNotFound {
			return errNone
		}
		if res.StatusCode != http.StatusOK {
			last = fmt.Errorf("the vulnerability database answered %s", res.Status)
			if res.StatusCode < 500 && res.StatusCode != http.StatusTooManyRequests {
				return last
			}
			continue
		}
		return json.Unmarshal(b, out)
	}
	return last
}

var errNone = errors.New("the vulnerability database answered 404 Not Found")

const batch, maxPages = 500, 40

// Lookup asks about every package in as few requests as it can.
func (o *OSV) Lookup(ps []Package) ([]Hit, error) {
	ps = Unique(ps)
	type query struct {
		Package struct {
			Name      string `json:"name"`
			Ecosystem string `json:"ecosystem"`
		} `json:"package"`
		Version string `json:"version"`
		Token   string `json:"page_token,omitempty"`
	}
	ids := map[int]map[string]bool{}
	type ask struct {
		at    int
		token string
	}
	var todo []ask
	for i := range ps {
		todo = append(todo, ask{at: i})
	}
	for page := 0; len(todo) > 0; page++ {
		if page > maxPages*(1+len(ps)/batch) {
			return nil, errors.New("the vulnerability database kept sending more pages")
		}
		now := todo[:min(batch, len(todo))]
		todo = todo[len(now):]
		var in struct {
			Queries []query `json:"queries"`
		}
		for _, a := range now {
			q := query{Version: ps[a.at].Version, Token: a.token}
			q.Package.Name, q.Package.Ecosystem = ps[a.at].Name, ps[a.at].Ecosystem
			in.Queries = append(in.Queries, q)
		}
		var out struct {
			Results []struct {
				Vulns []struct{ ID string }
				Next  string `json:"next_page_token"`
			}
		}
		if err := o.call("POST", "/v1/querybatch", in, &out); err != nil {
			return nil, err
		}
		if len(out.Results) != len(now) { // answers are matched by position
			return nil, errors.New("the vulnerability database answered fewer questions than it was asked")
		}
		for i, r := range out.Results {
			at := now[i].at
			for _, v := range r.Vulns {
				if ids[at] == nil {
					ids[at] = map[string]bool{}
				}
				ids[at][v.ID] = true
			}
			if r.Next != "" { // a page may hold nothing but this
				todo = append(todo, ask{at, r.Next})
			}
		}
	}
	need := map[string]bool{}
	for _, m := range ids {
		for id := range m {
			need[id] = true
		}
	}
	if err := o.fetch(need); err != nil {
		return nil, err
	}
	var out []Hit
	for i, p := range ps {
		out = append(out, o.merge(p, ids[i])...)
	}
	return out, nil
}

func (o *OSV) fetch(ids map[string]bool) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.seen == nil {
		o.seen = map[string]*record{}
	}
	get := func(want []string, sure bool) error {
		var wg sync.WaitGroup
		var mu sync.Mutex
		var first error
		sem := make(chan struct{}, 8)
		for _, id := range want {
			if o.seen[id] != nil {
				continue
			}
			o.seen[id] = &record{ID: id}
			wg.Add(1)
			go func(id string, r *record) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				if err := o.call("GET", "/v1/vulns/"+url.PathEscape(id), nil, r); err != nil && (sure || err != errNone) {
					mu.Lock()
					defer mu.Unlock()
					first = err
				}
			}(id, o.seen[id])
		}
		wg.Wait()
		if first != nil {
			o.seen = nil // do not keep half an answer
		}
		return first
	}
	var want, twins []string
	for id := range ids {
		want = append(want, id)
	}
	if err := get(want, true); err != nil {
		return err
	}
	// Go's own records carry no rating. Their GitHub twin does, and the record of
	// the CVE may, but new ones often have neither yet.
	for _, kind := range []string{"GHSA-", "CVE-"} {
		twins = nil
		for _, id := range want {
			if o.rated(id) == "unknown" {
				for _, a := range o.seen[id].Aliases {
					if strings.HasPrefix(a, kind) {
						twins = append(twins, a)
					}
				}
			}
		}
		if err := get(twins, false); err != nil {
			return err
		}
	}
	return nil
}

// rated is how serious a record is, by its own word or by that of a record of the same thing.
func (o *OSV) rated(id string) string {
	r := o.seen[id]
	best := rating(r)
	for _, a := range r.Aliases {
		if t := o.seen[a]; t != nil && Rank(rating(t)) > Rank(best) {
			best = rating(t)
		}
	}
	return best
}

// merge folds records that describe the same problem into one hit.
func (o *OSV) merge(p Package, ids map[string]bool) []Hit {
	o.mu.Lock()
	defer o.mu.Unlock()
	var list []string
	for id := range ids {
		list = append(list, id)
	}
	sort.Strings(list)
	var out []Hit
	where := map[string]int{}
	for _, id := range list {
		r := o.seen[id]
		if r == nil || r.Withdrawn != "" {
			continue
		}
		names := append([]string{id}, r.Aliases...)
		at := -1
		for _, n := range names {
			if i, ok := where[n]; ok {
				at = i
			}
		}
		sev := o.rated(id)
		sum := r.Summary
		if sum == "" {
			sum, _, _ = strings.Cut(strings.TrimSpace(r.Details), "\n")
		}
		if at < 0 {
			at = len(out)
			out = append(out, Hit{Package: p, Summary: sum, Severity: sev, Fixed: fixed(r, p)})
		}
		h := &out[at]
		if Rank(sev) > Rank(h.Severity) {
			h.Severity = sev
		}
		if h.Summary == "" {
			h.Summary = sum
		}
		if h.Fixed == "" {
			h.Fixed = fixed(r, p)
		}
		h.Malware = h.Malware || contains(r.DatabaseSpecific.CWEs, "CWE-506") // "embedded malicious code", in GitHub's records
		for _, n := range names {
			h.Malware = h.Malware || strings.HasPrefix(n, "MAL-")
			where[n] = at
			if !contains(h.Others, n) {
				h.Others = append(h.Others, n)
			}
		}
	}
	for i := range out {
		h := &out[i]
		sort.SliceStable(h.Others, func(a, b int) bool { return prefer(h.Others[a]) < prefer(h.Others[b]) })
		h.ID, h.Others = h.Others[0], h.Others[1:]
		if len([]rune(h.Summary)) > 140 {
			h.Summary = string([]rune(h.Summary)[:139]) + "…"
		}
	}
	return out
}

func prefer(id string) int {
	for i, p := range []string{"MAL-", "CVE-", "GHSA-"} {
		if strings.HasPrefix(id, p) {
			return i
		}
	}
	return 9
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if x == y {
			return true
		}
	}
	return false
}

func rating(r *record) string {
	switch strings.ToLower(r.DatabaseSpecific.Severity) {
	case "low":
		return "low"
	case "moderate", "medium":
		return "medium"
	case "high":
		return "high"
	case "critical":
		return "critical"
	}
	best := "unknown"
	for _, s := range r.Severity {
		if v, ok := cvss3(s.Score); ok && Rank(band(v)) > Rank(best) {
			best = band(v)
		}
	}
	return best
}

func band(v float64) string {
	switch {
	case v >= 9:
		return "critical"
	case v >= 7:
		return "high"
	case v >= 4:
		return "medium"
	case v > 0:
		return "low"
	}
	return "unknown"
}

// cvss3 works out the base score from a CVSS 3 vector, by the published formula.
func cvss3(vector string) (float64, bool) {
	if !strings.HasPrefix(vector, "CVSS:3") {
		return 0, false
	}
	m := map[string]string{}
	for _, p := range strings.Split(vector, "/")[1:] {
		k, v, _ := strings.Cut(p, ":")
		m[k] = v
	}
	pick := func(k string, t map[string]float64) float64 {
		v, ok := t[m[k]]
		if !ok {
			return math.NaN()
		}
		return v
	}
	changed := m["S"] == "C"
	pr := map[string]float64{"N": .85, "L": .62, "H": .27}
	if changed {
		pr = map[string]float64{"N": .85, "L": .68, "H": .5}
	}
	cia := map[string]float64{"H": .56, "L": .22, "N": 0}
	iss := 1 - (1-pick("C", cia))*(1-pick("I", cia))*(1-pick("A", cia))
	impact := 6.42 * iss
	if changed {
		impact = 7.52*(iss-.029) - 3.25*math.Pow(iss-.02, 15)
	}
	exploit := 8.22 * pick("AV", map[string]float64{"N": .85, "A": .62, "L": .55, "P": .2}) * pick("AC", map[string]float64{"L": .77, "H": .44}) * pick("PR", pr) * pick("UI", map[string]float64{"N": .85, "R": .62})
	if math.IsNaN(impact) || math.IsNaN(exploit) {
		return 0, false
	}
	if impact <= 0 {
		return 0, true
	}
	s := impact + exploit
	if changed {
		s *= 1.08
	}
	return roundUp(math.Min(s, 10)), true
}

func roundUp(v float64) float64 {
	n := int(math.Round(v * 100000))
	if n%10000 == 0 {
		return float64(n) / 100000
	}
	return float64(n/10000+1) / 10
}

// fixed finds the earliest version, later than this one, that has the fix.
func fixed(r *record, p Package) string {
	best := ""
	for _, a := range r.Affected {
		if a.Package.Ecosystem != p.Ecosystem || !strings.EqualFold(a.Package.Name, p.Name) {
			continue
		}
		for _, g := range a.Ranges {
			if g.Type == "GIT" {
				continue
			}
			for _, e := range g.Events {
				if e.Fixed != "" && Less(p.Version, e.Fixed) && (best == "" || Less(e.Fixed, best)) {
					best = e.Fixed
				}
			}
		}
	}
	return best
}

// Less compares versions number by number. A pre-release comes before its release.
func Less(a, b string) bool {
	pa, ta := split(a)
	pb, tb := split(b)
	for i := 0; i < max(len(pa), len(pb)); i++ {
		x, y := 0, 0
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if x != y {
			return x < y
		}
	}
	if (ta == "") != (tb == "") {
		return ta != ""
	}
	return ta < tb
}

func split(v string) (nums []int, tail string) {
	v, _, _ = strings.Cut(strings.TrimPrefix(v, "v"), "+")
	for i, part := range strings.Split(v, ".") {
		j := 0
		for j < len(part) && part[j] >= '0' && part[j] <= '9' {
			j++
		}
		if j == 0 {
			return nums, strings.Join(strings.Split(v, ".")[i:], ".")
		}
		n, _ := strconv.Atoi(part[:j])
		nums = append(nums, n)
		if j < len(part) {
			return nums, part[j:]
		}
	}
	return nums, ""
}
