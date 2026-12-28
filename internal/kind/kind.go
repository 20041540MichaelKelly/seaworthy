// SPDX-License-Identifier: MIT

// Package kind works out what sort of change a pull request is: on screen, on
// a server, to data, to how it is deployed. The answer only ever adds to what
// a change has to show. It never excuses it from anything, because a guess
// from file names can be wrong.
package kind

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
)

// Areas a file can belong to.
const (
	Screen   = "screen"
	Server   = "server"
	Data     = "data"
	Cluster  = "cluster"  // Kubernetes manifests
	Deploy   = "deploy"   // anything else that decides how it is built and run
	Packages = "packages" // which versions it uses
	Shared   = "shared"   // code nothing here could place
	Tests    = "tests"
	Prose    = "prose"
)

var (
	prose    = regexp.MustCompile(`(?i)\.(md|mdx|txt|png|jpe?g|gif|svg|ico|webp|mp4|pdf)$|(^|/)(LICENSE|CODEOWNERS|\.gitignore|\.editorconfig)$`)
	packages = regexp.MustCompile(`(^|/)(package(-lock)?\.json|npm-shrinkwrap\.json|pnpm-lock\.yaml|yarn\.lock|go\.(mod|sum)|requirements[^/]*\.txt|(poetry|uv|pdm)\.lock|Pipfile(\.lock)?|pyproject\.toml)$`)
	deploy   = regexp.MustCompile(`(?i)(^|/)(Dockerfile[^/]*|[^/]*\.dockerfile|(docker-)?compose[^/]*\.ya?ml|Procfile|Jenkinsfile|serverless\.ya?ml|Chart\.yaml|values[^/]*\.ya?ml|fly\.toml|wrangler\.toml|vercel\.json|netlify\.toml|nginx[^/]*\.conf|Makefile)$|\.(tf|tfvars|hcl|bicep)$|^\.github/workflows/|^\.gitlab-ci\.yml$|(^|/)(terraform|helm|charts|ansible|pulumi)/`)
	data     = regexp.MustCompile(`(?i)\.(sql|prisma)$|(^|/)migrations?/`)
	manifest = regexp.MustCompile(`(?m)^\s*"?apiVersion"?\s*:`)
	kinded   = regexp.MustCompile(`(?m)^\s*"?kind"?\s*:`)
	look     = regexp.MustCompile(`(?i)\.(css|scss|sass|less|html?|vue|svelte|astro|erb|hbs|ejs|jinja2?)$`)
	jsx      = regexp.MustCompile(`\.[jt]sx$`)
	code     = regexp.MustCompile(`(?i)\.([cm]?[jt]sx?|py|go|rb|java|kt|cs|php|rs|scala|ex|exs)$`)
	js       = regexp.MustCompile(`\.[cm]?[jt]sx?$`)
	settings = regexp.MustCompile(`(^|/)(\.[^/]+|[^/]+\.config)\.[cm]?[jt]s$`) // names frameworks and files, and shows none of them

	serving = regexp.MustCompile(`['"](express|fastify|koa|hono|@hono/[^'"]+|@nestjs/[^'"]+|@hapi/hapi|@trpc/server[^'"]*|apollo-server[^'"]*|@apollo/server[^'"]*|node:https?|https?|next/server|@prisma/client|knex|typeorm|sequelize|mongoose|mongodb|pg|mysql2?|redis|ioredis|bullmq|kafkajs|@aws-sdk/[^'"]+)['"]|^\s*['"]use server['"]`)
	showing = regexp.MustCompile(`['"](react|react-dom[^'"]*|vue|svelte[^'"]*|preact[^'"]*|solid-js[^'"]*|@angular/[^'"]+|next/(link|image|navigation|router)|react-native)['"]|\b(document|window)\.[a-zA-Z]|customElements\.define`)
	servers = regexp.MustCompile(`(?i)(^|/)(api|server|servers|backend|routes?|controllers?|resolvers?|handlers?|middlewares?|workers?|jobs|queues?|services?|cmd)/|(^|/)(server|route|worker|main)\.[cm]?[jt]s$`)
	screens = regexp.MustCompile(`(?i)(^|/)(components?|pages|views|screens|ui|public|static|hooks|styles|frontend)/`)
)

// File places one file by its name and what is in it.
func File(p, text string, test bool) string {
	switch {
	case test || strings.HasPrefix(p, ".precedent/"):
		return Tests
	case packages.MatchString(p):
		return Packages
	case data.MatchString(p):
		return Data
	case deploy.MatchString(p):
		return Deploy
	case regexp.MustCompile(`\.(ya?ml|json)$`).MatchString(p) && manifest.MatchString(text) && kinded.MatchString(text):
		return Cluster
	case prose.MatchString(p):
		return Prose
	case look.MatchString(p):
		return Screen
	case !code.MatchString(p):
		return Shared
	case !js.MatchString(p): // Go, Python, Java and the like: no screens of their own here
		return Server
	case settings.MatchString(p):
		return Shared
	case serving.MatchString(text):
		return Server
	case showing.MatchString(text) || jsx.MatchString(p):
		return Screen
	case servers.MatchString(p):
		return Server
	case screens.MatchString(p):
		return Screen
	}
	return Shared
}

// Kind is what a whole change touches.
type Kind struct {
	Files map[string][]string // by area, only what the change edits
	Reach map[string]string   // area it affects through shared code, and an example file
}

// Has reports whether the change touches an area, itself or through shared code.
func (k Kind) Has(area string) bool { return len(k.Files[area]) > 0 || k.Reach[area] != "" }

// Runs reports whether anything that runs could have changed.
func (k Kind) Runs() bool {
	for _, a := range []string{Screen, Server, Data, Packages, Shared} {
		if k.Has(a) {
			return true
		}
	}
	return false
}

// Name is the kind in a word or two, as people say it.
func (k Kind) Name() string {
	front, back := k.Has(Screen), k.Has(Server) || k.Has(Data)
	infra := k.Has(Cluster) || k.Has(Deploy)
	name := ""
	switch {
	case front && back:
		name = "full stack"
	case front:
		name = "frontend"
	case back:
		name = "backend"
	case k.Has(Shared):
		name = "shared code"
	case k.Has(Packages) && !infra:
		return "package"
	}
	switch {
	case name != "" && infra:
		return name + " and infrastructure"
	case infra:
		return "infrastructure"
	case name != "":
		return name
	case k.Has(Tests):
		return "tests only"
	case k.Has(Prose):
		return "documents only"
	}
	return "nothing changed"
}

// Say lists what it touches, for a person.
func (k Kind) Say() string {
	words := map[string][2]string{Screen: {"screen file", "screen files"}, Server: {"server file", "server files"}, Data: {"database file", "database files"},
		Cluster: {"Kubernetes file", "Kubernetes files"}, Deploy: {"deployment file", "deployment files"}, Shared: {"shared file", "shared files"}, Packages: {"package list", "package lists"}}
	var out []string
	for _, a := range []string{Screen, Server, Data, Shared, Cluster, Deploy, Packages} {
		if n := len(k.Files[a]); n == 1 {
			out = append(out, "1 "+words[a][0])
		} else if n > 1 {
			out = append(out, fmt.Sprintf("%d %s", n, words[a][1]))
		}
	}
	s := strings.Join(out, ", ")
	var far []string
	for _, a := range []string{Screen, Server} {
		if f := k.Reach[a]; f != "" && len(k.Files[a]) == 0 {
			far = append(far, path.Base(f))
		}
	}
	sort.Strings(far)
	if len(far) > 0 {
		s += ", used by " + strings.Join(far, " and ")
	}
	return s
}
