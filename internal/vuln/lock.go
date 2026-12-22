// SPDX-License-Identifier: MIT

// Package vuln finds known vulnerabilities in the packages a repository locks,
// direct and indirect, for npm, Python and Go.
package vuln

import (
	"encoding/json"
	"path"
	"regexp"
	"sort"
	"strings"
)

// Package is one locked package version.
type Package struct {
	Ecosystem string // npm, PyPI or Go, as OSV names them
	Name      string
	Version   string
	File      string // the lockfile it came from
}

// Key identifies a package version wherever it is locked.
func (p Package) Key() string { return p.Ecosystem + "/" + p.Name + "@" + p.Version }

var (
	reqLine  = regexp.MustCompile(`(?m)^\s*([A-Za-z0-9][\w.-]*)(?:\[[^\]]*\])?\s*===?\s*([^\s;#\\]+)`)
	tomlName = regexp.MustCompile(`(?m)^name = "([^"]+)"`)
	tomlVer  = regexp.MustCompile(`(?m)^version = "([^"]+)"`)
	goReq    = regexp.MustCompile(`(?m)^\s*(?:require\s+)?([\w.-]+\.[\w-]+(?:/[\w.~-]+)*)\s+(v\d[^\s/]*)`)
	goRepl   = regexp.MustCompile(`(?m)^\s*(?:replace\s+)?(\S+)(?:\s+v\S+)?\s+=>\s+(\S+)(?:\s+(v\S+))?`)
	pnpmKey  = regexp.MustCompile(`(?m)^  ['"]?/?(@?[^@\s'"()]+(?:/[^@\s'"()]+)?)[@/](\d[^:'"()\s]*)(?:\([^:]*\))*['"]?:\s*(?:\{.*)?$`)
	yarnHead = regexp.MustCompile(`(?m)^"?((?:@[^/@\s"]+/)?[^@\s",]+)@[^\n]*:\n\s+version:? "?([^"\s]+)"?`)
	pySep    = regexp.MustCompile(`[-_.]+`)
)

// Is reports whether a file locks packages.
func Is(file string) bool {
	switch b := path.Base(file); b {
	case "package-lock.json", "npm-shrinkwrap.json", "pnpm-lock.yaml", "yarn.lock", "poetry.lock", "uv.lock", "pdm.lock", "Pipfile.lock", "go.mod":
		return !strings.Contains("/"+file, "/node_modules/") && !strings.Contains("/"+file, "/testdata/")
	default:
		return strings.HasPrefix(b, "requirements") && strings.HasSuffix(b, ".txt")
	}
}

// Read lists the packages in one lockfile.
func Read(file string, b []byte) ([]Package, error) {
	var out []Package
	add := func(eco, name, ver string) {
		if name != "" && ver != "" {
			out = append(out, Package{eco, name, ver, file})
		}
	}
	s := string(b)
	switch base := path.Base(file); {
	case base == "package-lock.json" || base == "npm-shrinkwrap.json":
		type dep struct {
			Version      string
			Name         string
			Link         bool
			Resolved     string
			Dependencies map[string]json.RawMessage
		}
		var l struct {
			Packages     map[string]dep
			Dependencies map[string]json.RawMessage
		}
		if err := json.Unmarshal(b, &l); err != nil {
			return nil, err
		}
		for k, d := range l.Packages {
			i := strings.LastIndex(k, "node_modules/")
			if i < 0 || d.Link {
				continue
			}
			if d.Name == "" {
				d.Name = k[i+len("node_modules/"):]
			}
			add("npm", d.Name, d.Version)
		}
		if len(l.Packages) == 0 { // version 1
			var walk func(m map[string]json.RawMessage)
			walk = func(m map[string]json.RawMessage) {
				for n, raw := range m {
					var d dep
					if json.Unmarshal(raw, &d) == nil {
						add("npm", n, d.Version)
						walk(d.Dependencies)
					}
				}
			}
			walk(l.Dependencies)
		}
	case base == "pnpm-lock.yaml":
		for _, m := range pnpmKey.FindAllStringSubmatch(s, -1) {
			add("npm", m[1], strings.SplitN(m[2], "_", 2)[0])
		}
	case base == "yarn.lock":
		for _, m := range yarnHead.FindAllStringSubmatch(s, -1) {
			if !strings.HasPrefix(m[2], "0.0.0-use.local") {
				add("npm", m[1], m[2])
			}
		}
	case base == "Pipfile.lock":
		var l map[string]json.RawMessage
		if err := json.Unmarshal(b, &l); err != nil {
			return nil, err
		}
		for _, k := range []string{"default", "develop"} {
			var ps map[string]struct{ Version string }
			json.Unmarshal(l[k], &ps)
			for n, p := range ps {
				add("PyPI", py(n), strings.TrimLeft(p.Version, "="))
			}
		}
	case strings.HasSuffix(base, ".lock"):
		for _, block := range strings.Split(s, "[[package]]")[1:] {
			n, v := tomlName.FindStringSubmatch(block), tomlVer.FindStringSubmatch(block)
			if n != nil && v != nil {
				add("PyPI", py(n[1]), v[1])
			}
		}
	case strings.HasPrefix(base, "requirements"):
		for _, m := range reqLine.FindAllStringSubmatch(s, -1) {
			add("PyPI", py(m[1]), m[2])
		}
	case base == "go.mod":
		s = regexp.MustCompile(`//[^\n]*`).ReplaceAllString(s, "")
		swap := map[string][2]string{}
		for _, m := range goRepl.FindAllStringSubmatch(s, -1) {
			swap[m[1]] = [2]string{m[2], m[3]}
		}
		s = goRepl.ReplaceAllString(s, "")
		for _, m := range goReq.FindAllStringSubmatch(s, -1) {
			n, v := m[1], m[2]
			if r, ok := swap[n]; ok {
				n, v = r[0], r[1] // a local path has no version, and drops out
			}
			// OSV writes Go versions without the v.
			add("Go", n, strings.TrimPrefix(strings.TrimSuffix(v, "+incompatible"), "v"))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key() < out[j].Key() })
	return out, nil
}

func py(n string) string { return strings.ToLower(pySep.ReplaceAllString(n, "-")) }

// Unique drops repeats of the same package version.
func Unique(ps []Package) []Package {
	seen, out := map[string]bool{}, []Package(nil)
	for _, p := range ps {
		if !seen[p.Key()] {
			seen[p.Key()] = true
			out = append(out, p)
		}
	}
	return out
}

var exact = regexp.MustCompile(`^[~^=v]*(\d+\.\d+\.\d+[^\s|]*)$`)

// Manifest reads the versions named in a package.json, for projects that keep
// no lockfile. "^1.2.0" is read as 1.2.0, the oldest version it allows.
func Manifest(file string, b []byte) []Package {
	var m struct{ Dependencies, DevDependencies, OptionalDependencies map[string]string }
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	var out []Package
	for _, d := range []map[string]string{m.Dependencies, m.DevDependencies, m.OptionalDependencies} {
		for n, v := range d {
			if x := exact.FindStringSubmatch(strings.TrimSpace(v)); x != nil {
				out = append(out, Package{"npm", n, x[1], file})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key() < out[j].Key() })
	return out
}
