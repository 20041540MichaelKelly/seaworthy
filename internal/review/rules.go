// SPDX-License-Identifier: MIT

package review

import (
	"fmt"
	"math"
	"path"
	"regexp"
	"strings"

	"github.com/20041540MichaelKelly/seaworthy/internal/model"
)

// ---- Secrets ----

var (
	keys = []struct {
		what string
		re   *regexp.Regexp
	}{
		{"an AWS key", regexp.MustCompile(`\b(AKIA|ASIA)[0-9A-Z]{16}\b`)},
		{"a GitHub token", regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{36,}\b|\bgithub_pat_\w{60,}`)},
		{"a GitLab token", regexp.MustCompile(`\bglpat-[\w-]{20,}`)},
		{"a Slack token", regexp.MustCompile(`\bxox[abeprs]-[A-Za-z0-9-]{20,}|hooks\.slack\.com/services/T\w{6,}/B\w{6,}/\w{16,}`)},
		{"a Stripe key", regexp.MustCompile(`\b[sr]k_live_[A-Za-z0-9]{20,}|\bwhsec_[A-Za-z0-9]{24,}`)},
		{"a key for an AI provider", regexp.MustCompile(`\bsk-(ant|proj|svcacct|or-v1)-[\w-]{30,}|\bsk-[A-Za-z0-9]{48}\b`)},
		{"a private key", regexp.MustCompile(`-----BEGIN (RSA |EC |DSA |OPENSSH |PGP |ENCRYPTED )?PRIVATE KEY( BLOCK)?-----`)},
		{"an npm token", regexp.MustCompile(`\bnpm_[A-Za-z0-9]{36}\b`)},
		{"a PyPI token", regexp.MustCompile(`\bpypi-AgEI[\w-]{50,}`)},
		{"a SendGrid key", regexp.MustCompile(`\bSG\.[\w-]{20,}\.[\w-]{40,}`)},
		{"a Supabase secret key", regexp.MustCompile(`\bsb_secret_[\w-]{20,}|\bsbp_[a-f0-9]{40}\b`)},
		{"a password in an address", regexp.MustCompile(`\b(postgres(ql)?|mysql|mongodb(\+srv)?|redis|amqp)://[^:/\s'"$<{]+:[^@/\s'"$<{]{6,}@[\w.-]+\.[a-z]{2,}`)},
	}
	signed   = regexp.MustCompile(`\beyJ[\w-]{15,}\.(eyJ[\w-]{15,})\.[\w-]{20,}`) // a token anyone can read, and only its maker can write
	pretend  = regexp.MustCompile(`(?i)example|sample|dummy|fake|placeholder|change[-_ ]?me|xxxx|0000000|1234567|\byour|\bprovide|\breplace|\binsert|\benter\b|redacted|[-_]here\b|<[a-z_ -]+>|\btest`)
	envFile  = regexp.MustCompile(`(^|/)\.env(\.(local|production|prod|staging|development|dev))?$`)
	envLine  = regexp.MustCompile(`(?i)^\s*(?:export\s+)?(\w*(?:SECRET|TOKEN|PASSWORD|PRIVATE|SERVICE_ROLE|API_?KEY)\w*)\s*=\s*['"]?([^\s'"#]{12,})`)
	dressed  = regexp.MustCompile(`(?i)\b(\w*(?:secret|api_?key|apikey|access_?token|auth_?token|passwd|password|private_?key)\w*)['"]?\s*[:=]\s*['"]([\w+/=.-]{20,})['"]`)
	unread   = regexp.MustCompile(`(^|/)(pnpm-lock\.yaml|package-lock\.json|yarn\.lock|[^/]*\.(lock|sum|svg|map|snap|ipynb))$`)
	exposed  = regexp.MustCompile(`\b((?:NEXT_PUBLIC|PUBLIC|VITE|REACT_APP|EXPO_PUBLIC|NUXT_PUBLIC|GATSBY)_\w*(?:SECRET|SERVICE_ROLE|SERVICE_KEY|PRIVATE|PASSWORD|ADMIN_KEY|(?:OPENAI|ANTHROPIC|CLAUDE|GEMINI|GROQ|MISTRAL|COHERE|DEEPSEEK|OPENROUTER|REPLICATE|ELEVENLABS|SENDGRID|RESEND|TWILIO|HUGGINGFACE|PERPLEXITY)\w*_(?:KEY|TOKEN))\w*)\b`)
	everyone = "Anyone who can see this repository has it, and taking it out later leaves it in the history."
)

// marks are what a line with a secret in it holds at least one of.
var marks = []string{"AKIA", "ASIA", "gh", "glpat-", "xox", "hooks.slack", "k_live_", "whsec_", "sk-", "PRIVATE", "npm_", "pypi-", "SG.", "sb_secret_", "sbp_", "://", "eyJ", "SECRET", "TOKEN", "PASSWORD", "ecret", "oken", "assw", "KEY", "ey", "SERVICE_ROLE"}

func (k *look) secrets() {
	for _, c := range k.every {
		if unread.MatchString(c.Path) {
			continue
		}
		trial := tests.MatchString(c.Path) || regexp.MustCompile(`\.(md|mdx|rst|example|sample|template|dist)$`).MatchString(c.Path)
		at := newLines(c).at
		for _, l := range c.Added {
			if !at[l.N] || len(l.Text) > 5000 || !holds(l.Text, marks) {
				continue
			}
			if m := exposed.FindString(l.Text); m != "" && !strings.Contains(m, "PUBLIC_KEY") && !trial {
				k.say("secret-shown", model.Warn, c.Path, l.N, "`"+m+"` is sent to every browser", "Settings whose name starts like that are built into the page, so anyone can take it and use it at your cost.", "Take the prefix off, and read it on the server only.")
			}
			if trial || pretend.MatchString(l.Text) {
				continue
			}
			what, shown := "", ""
			for _, x := range keys {
				if m := x.re.FindString(l.Text); m != "" {
					if x.what == "a private key" && !k.keyed(c.Path, l.N) {
						continue // only its first line, which many programs look for
					}
					what, shown = x.what, m
					break
				}
			}
			if what == "" {
				if m := signed.FindStringSubmatch(l.Text); m != nil && !public(m[1]) {
					what, shown = "a signed token", m[0]
				} else if m := envLine.FindStringSubmatch(l.Text); m != nil && envFile.MatchString(c.Path) && muddle(m[2]) > 3 && strings.ContainsAny(m[2], "0123456789") {
					what, shown = "the value of "+m[1], m[2]
				}
			}
			if what != "" {
				k.say("secret", model.Block, c.Path, l.N, "Holds "+what+": "+shown[:min(8, len(shown))]+"…", everyone, "Replace it where it was made, so that this one stops working, and read the new one from a setting.")
				continue
			}
			if m := dressed.FindStringSubmatch(l.Text); m != nil && product(c.Path) && muddle(m[2]) > 3.6 && strings.ContainsAny(m[2], "0123456789") && !strings.Contains(m[2], "..") && !regexp.MustCompile(`^[a-z]+([-_.][a-z0-9]+)+$`).MatchString(m[2]) {
				k.say("secret", model.Warn, c.Path, l.N, "`"+m[1]+"` looks like a real secret written into the code: "+m[2][:4]+"…", everyone, "If it is real, replace it where it was made and read the new one from a setting.")
			}
		}
	}
}

// keyed says whether what follows the first line of a key is a key.
func (k *look) keyed(p string, n int) bool {
	g := k.open(p)
	for i := n - 1; i < min(n+4, len(g.lines)); i++ {
		if regexp.MustCompile(`(^|\\n|\s|['"])[A-Za-z0-9+/]{40,}={0,2}\s*(\\|['"]|$)`).MatchString(g.lines[i]) {
			return true
		}
	}
	return false
}

// public says whether a signed token is one that is meant to be seen, such as
// the key a Supabase page uses.
func public(body string) bool {
	return strings.Contains(unbase64(body), `"role":"anon"`)
}

func unbase64(s string) string {
	const abc = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	var out []byte
	n, bits := 0, 0
	for i := 0; i < len(s); i++ {
		v := strings.IndexByte(abc, s[i])
		if v < 0 {
			break
		}
		if n, bits = n<<6|v, bits+6; bits >= 8 {
			bits -= 8
			out = append(out, byte(n>>bits))
			n &= 1<<bits - 1
		}
	}
	return string(out)
}

// muddle measures how random a text is, in bits per letter.
func muddle(s string) float64 {
	n := map[rune]float64{}
	for _, r := range s {
		n[r]++
	}
	h := 0.0
	for _, c := range n {
		p := c / float64(len(s))
		h -= p * math.Log2(p)
	}
	return h
}

// ---- Risky lines ----

var risky = []struct {
	rule, title string
	re, unless  *regexp.Regexp
	why, fix    string
}{
	{"unescaped-html", "Puts text into a page as it stands", regexp.MustCompile(`\{@html\s|dangerouslySetInnerHTML|\.(?:inner|outer)HTML\s*\+?=[^=]|\bv-html=|\binsertAdjacentHTML\(|\|\s*safe\b|\bmark_safe\(`), regexp.MustCompile(`(?i)sanit|purify|escape|JSON\.stringify`),
		"If any of it was typed by a person or came from another service, it can run its own code in the reader's browser.", "Clean it first, or show it as text."},
	{"sql-from-text", "Builds a database query out of text", regexp.MustCompile("(?i)\\b(?:query|execute|raw|unsafe|\\$queryRawUnsafe|\\$executeRawUnsafe|exec|prepare)\\(\\s*f?[`\"'][^\\n]*\\b(?:select|insert|update|delete)\\b[^\\n]*(?:=|<|>|\\blike\\b|\\bin\\s*\\(|\\bvalues\\s*\\([^)]*)\\s*(?:'%?|\\\\\"%?)?(?:\\$?\\{|[\"'`]\\s*(?:\\+|\\|\\|)\\s*\\w|%s[^\\n]*[\"']\\s*%\\s)"), nil,
		"A value with a quote in it changes what the query does.", "Pass the values separately, as parameters."},
	{"shell-from-text", "Builds a command line out of text", regexp.MustCompile("\\b(?:exec|execSync|os\\.system|popen)\\(\\s*(?:`[^`]*\\$\\{|['\"][^'\"]*['\"]\\s*\\+|f['\"][^'\"]*\\{)|\\bsubprocess\\.\\w+\\(\\s*f['\"][^\\n]*shell\\s*=\\s*True"), nil,
		"A value with a space or a semicolon in it runs something else.", "Pass the parts as a list, to something like execFile."},
	{"weak-random", "Makes a secret with a predictable random number", regexp.MustCompile(`(?i)(token|secret|password|nonce|session_?id|otp|passcode|invite_?code|reset_?code)\w*\s*[:=][^;\n]*(Math\.random|random\.(random|randint|choice)|\brand\.(Int|Intn)\()`), nil,
		"Anyone who has seen a few can work out the next.", "Use crypto.randomUUID, or your language's equivalent for secrets."},
	{"unchecked-host", "Switches off the check that it is talking to the right server", regexp.MustCompile(`\brejectUnauthorized:\s*false|NODE_TLS_REJECT_UNAUTHORIZED|\bverify\s*=\s*False\b|InsecureSkipVerify:\s*true|ssl\._create_unverified_context`), nil,
		"Anyone between the two can read and change what is sent.", "Trust the server's own certificate instead."},
	{"unchecked-token", "Reads a token without checking who signed it", regexp.MustCompile(`\bjwt\.decode\(|\bdecodeJwt\(|\bjwtDecode\(|\bjwt_decode\(|verify_signature['"]?\s*:\s*False`), regexp.MustCompile(`\bfunction\b|\bconst\s+(decodeJwt|jwtDecode)\b`),
		"Anyone can write one that says what they like. That is fine for showing a name, and not for deciding what someone may do.", "Verify it if anything is allowed because of what it says."},
	{"runs-text", "Runs text as code", regexp.MustCompile(`(^|[^.\w])eval\(|\bnew Function\(|\bpickle\.loads?\(|\byaml\.load\([^)]*\)?\s*$`), regexp.MustCompile(`SafeLoader|\.eval\(|literal_eval`),
		"Whoever can change the text can do whatever this program can.", "Use something that only reads data."},
	{"written-password", "Lets in anyone who knows the word written here", regexp.MustCompile(`(?i)\b(?:password|passcode|passwd|pin|otp)\s*===?\s*['"][^'"]{3,}['"]`), regexp.MustCompile(`(?i)\btype\b|\.type\s*===?|\bfield|\bname\b|\bkey\b|\bmode\b|\bstep\b|=>\s*$|===?\s*['"](failed|error|pending|ok|success|valid|invalid|expired|missing|required|sent|true|false|none|text|hidden|show)['"]`),
		"It is the same for everyone, and it is in the code for all to read.", "Check it against what is stored for that person."},
	{"plain-password", "Compares a password as it was typed", regexp.MustCompile(`\.password\s*[!=]==?\s*\w|[\w)]\s*[!=]==?\s*\w+\.password\b`), regexp.MustCompile(`(?i)confirm|repeat|===?\s*(''|""|null|undefined)|old|new|typeof|form\w*\.|values|\bvalue\b|watch\(`),
		"That only works if passwords are stored as they are, so whoever sees the table has them all.", "Store a hash, from bcrypt, scrypt or argon2, and compare with its own function."},
	{"known-secret", "Falls back to a secret that everyone can read here", regexp.MustCompile(`(?i)\w*(?:secret|private_?key|jwt_?key|signing_?key|encryption_?key|password)\w*['"]?\]?\s*\)?\s*(?:\|\||\?\?)\s*['"][^'"\s]{3,}['"]|(?:getenv|environ\.get)\(\s*['"]\w*(?:SECRET|PRIVATE_KEY|JWT|PASSWORD)\w*['"]\s*,\s*['"][^'"\s]{3,}['"]`), nil,
		"If the setting is ever missing, nobody notices, and anyone can sign what they like.", "Stop with an error when it is missing."},
	{"open-cookie", "Lets any script on the page read the sign-in cookie", regexp.MustCompile(`\bres(?:ponse)?\.cookie\(\s*['"]\w*(?i:token|session|auth|jwt)\w*['"]|\bdocument\.cookie\s*=\s*['"` + "`" + `]\w*(?i:token|session|auth|jwt)\w*=`), regexp.MustCompile(`(?i)httpOnly|\{\s*$|options|opts|config`),
		"One script that should not be there is enough to take over the account.", "Set httpOnly, secure and sameSite."},
	{"callers-choice", "Opens whatever the caller names", regexp.MustCompile(`\b(?:readFile|readFileSync|createReadStream|sendFile|unlink|unlinkSync|writeFile|writeFileSync|rm|rmSync)\([^;\n]*\b(?:req|request|params|query|searchParams)\s*[.\[]|\bfetch\(\s*(?:req|request|params|query)\s*[.\[]|\bfetch\([^;\n]*searchParams\.get\(`), regexp.MustCompile(`(?i)basename|allow|encodeURIComponent|safe`),
		"A name such as ../../.env, or an address inside your own network, is as good as any other.", "Look the name up in a list of what may be asked for."},
	{"open-to-every-site", "Lets every website act as the signed-in person", regexp.MustCompile(`\borigin:\s*(?:true|['"]\*['"])[^}\n]*credentials:\s*true|credentials:\s*true[^}\n]*\borigin:\s*(?:true|['"]\*['"])`), nil,
		"Any page the person visits can read their data here.", "List the sites that may."},
	{"own-machine", "Points at the machine it was written on", regexp.MustCompile(`(?:\b(?:fetch|axios(?:\.\w+)?|connect|io|WebSocket|EventSource|redirect|goto|open|requests\.\w+|http\.(?:Get|Post))\(\s*|\b(?:href|src|action|baseURL|baseUrl)\s*[=:]\s*\{?|\b\w*(?i:api|server|backend|endpoint|base_?url|host)\w*\s*=\s*)['"` + "`" + `](?:https?|wss?)://(?:localhost|127\.0\.0\.1)(?::\d+)?(?:[/'"` + "`" + `]|$)`), regexp.MustCompile(`(?i)(\?\?|\|\||\?|:-|getenv|environ|env[.\[(]|\bdev\b|includes|startsWith|allow|origin|default|fallback|new URL\(|test|\.default\(|\bdef\b|\bprintln?\b|console\.|\blog\b)`),
		"Nobody else has a server there.", "Read the address from a setting."},
	{"left-behind", "A debugger stop was left in", regexp.MustCompile(`^\s*debugger;?\s*$|^\s*(?:breakpoint\(\)|import pdb.*|pdb\.set_trace\(\))\s*$`), nil, "", "Take it out."},
}

// quoted are the rules that need the words inside a string. The others look
// past those, because a program may well talk about such things.
var quoted = map[string]bool{"sql-from-text": true, "shell-from-text": true, "known-secret": true, "open-cookie": true, "own-machine": true, "callers-choice": true, "open-to-every-site": true, "plain-password": true, "written-password": true, "unchecked-host": true, "unchecked-token": true}

func (k *look) risks() {
	for _, c := range k.every {
		at := newLines(c).at
		for _, l := range c.Added {
			if at[l.N] && !regexp.MustCompile(`\.(md|mdx|rst|txt)$`).MatchString(c.Path) && (strings.HasPrefix(l.Text, "<<<<<<< ") || strings.HasPrefix(l.Text, ">>>>>>> ")) {
				k.say("conflict-left", model.Block, c.Path, l.N, "Both sides of a merge conflict are still in the file", "", "Settle it, and take the markers out.")
			}
		}
		if !product(c.Path) {
			continue
		}
		g := k.open(c.Path)
		code, bones := strings.Split(g.code, "\n"), strings.Split(g.bones, "\n")
		for _, l := range c.Added {
			if !at[l.N] || l.N > len(code) || len(l.Text) > 2000 {
				continue
			}
			t, low := code[l.N-1], strings.ToLower(code[l.N-1])
			for _, r := range risky {
				if !holds(low, hints[r.rule]) {
					continue // the rest is slower, and most lines stop here
				}
				seen := bones[l.N-1]
				if quoted[r.rule] {
					seen = t
				}
				if !r.re.MatchString(seen) || r.unless != nil && r.unless.MatchString(t) || tool.MatchString(c.Path) && r.rule != "left-behind" || g.explained(l.N) {
					continue
				}
				shown := t
				switch r.rule {
				case "sql-from-text", "shell-from-text":
					if r.rule == "sql-from-text" && steady(t) || fixedHere(g, t) {
						continue
					}
				case "unescaped-html":
					what, open := raw(g, l.N)
					if !open {
						continue
					}
					if what != "" {
						shown = what
					}
				case "unchecked-token":
					if path.Ext(c.Path) == ".py" && !strings.Contains(t, "verify_signature") {
						continue // there it does check, unless told not to
					}
				case "runs-text":
					if strings.Contains(t, "yaml.load(") && path.Ext(c.Path) != ".py" {
						continue
					}
				}
				k.also(r.rule, c.Path, l.N, r.title, clip(shown, 90), r.why, r.fix)
			}
		}
	}
}

// hints are words of which a line must hold at least one for a rule to apply.
var hints = map[string][]string{
	"unescaped-html": {"@html", "innerhtml", "outerhtml", "v-html", "insertadjacenthtml", "safe"}, "sql-from-text": {"select", "insert", "update", "delete"},
	"shell-from-text": {"exec", "system", "popen", "subprocess"}, "weak-random": {"random", "rand."}, "unchecked-host": {"reject", "verif", "context"},
	"unchecked-token": {"jwt", "verify_signature"}, "runs-text": {"eval(", "function(", "pickle", "yaml.load"}, "written-password": {"pass", "pin", "otp"},
	"plain-password": {".password"}, "known-secret": {"||", "??", "getenv", "environ"}, "open-cookie": {"cookie"}, "callers-choice": {"file", "fetch", "stream", "unlink", "rm"},
	"open-to-every-site": {"credentials"}, "own-machine": {"localhost", "127.0.0.1"}, "left-behind": {"debugger", "breakpoint", "pdb"},
}

func holds(s string, any []string) bool {
	for _, x := range any {
		if strings.Contains(s, x) {
			return true
		}
	}
	return false
}

var (
	sink     = regexp.MustCompile(`(?:\.(?:inner|outer)HTML\s*\+?=|\binsertAdjacentHTML\([^,]*,)\s*`)
	hole     = regexp.MustCompile(`\$\{([^{}]*(?:\{[^{}]*\}[^{}]*)*)\}`)
	harmless = regexp.MustCompile(`(?i)esc\w*\(|sanit|purify|encode|\bNumber\(|toFixed|toLocale|\.length\b|parseInt|count\w*\b|\bindex\b|\bicon|hljs|highlight|(?-i:^\s*[A-Z][A-Z0-9_.]*(\[[^\]]*\])?\s*$)|\?\s*['"` + "`" + `][^'"` + "`$" + `]*['"` + "`" + `]\s*:\s*['"` + "`" + `][^'"` + "`$" + `]*['"` + "`" + `]\s*$`)
	fixedSQL = regexp.MustCompile(`\$\{\s*([\w.]+)\s*\}|\{\s*([\w.]+)\s*\}|(?:\+|%)\s*([\w.]+)`)
)

// drawn is what colours code in, and gives back safe HTML.
var drawn = regexp.MustCompile(`from\s*['"](shiki|@shikijs/[\w-]+|prismjs|prism-react-renderer|highlight\.js[\w/.-]*|sugar-high|katex|bright)['"]|\bcodeToHtml\b|\bhighlighter\b`)

// fixedHere says whether all that goes into a line is spelled out in the same file.
func fixedHere(g *page, t string) bool {
	ms := hole.FindAllStringSubmatch(t, -1)
	for _, m := range ms {
		n := strings.TrimSpace(m[1])
		if !regexp.MustCompile(`^[\w$]+$`).MatchString(n) || !regexp.MustCompile(`\bconst\s+`+regexp.QuoteMeta(n)+`\s*(?::[^=\n]+)?=\s*(?:['"\d\[]|`+"`[^`$]*`"+`)`).MatchString(g.code) {
			return false
		}
	}
	return len(ms) > 0
}

// raw says whether what is put into a page on this line holds anything but
// fixed text, and what. For a whole template it looks at each value in it.
func raw(g *page, n int) (string, bool) {
	from := 0
	for i := 1; i < n; i++ {
		from += strings.IndexByte(g.bones[from:], '\n') + 1
	}
	end := from + strings.IndexByte(g.bones[from:]+"\n", '\n')
	m := sink.FindStringIndex(g.bones[from:end])
	if m == nil {
		if i := strings.Index(g.bones[from:end], "dangerouslySetInnerHTML"); i >= 0 {
			what, e := within(g.code, g.bones, from+i)
			if _, v, ok := strings.Cut(what, "__html"); e > 0 && ok {
				v = strings.Trim(v, " \t\n:},")
				return clip(v, 60), !regexp.MustCompile(`(?i)sanit|purify|escape|JSON\.stringify|(?-i:^[A-Z][A-Z0-9_.]*$)`).MatchString(v) && !drawn.MatchString(g.code)
			}
		}
		if h := regexp.MustCompile(`\{@html\s+([A-Z][A-Z0-9_]*)\s*\}`); h.MatchString(g.code[from:end]) || drawn.MatchString(g.code) {
			return "", false
		}
		return "", true // the other rules decide
	}
	at := from + m[1]
	to, d := at, 0
	for ; to < len(g.bones); to++ {
		switch g.bones[to] {
		case '(', '[', '{':
			d++
		case ')', ']', '}':
			d--
		}
		if d < 0 || d == 0 && (g.bones[to] == ';' || g.bones[to] == '\n' && !strings.ContainsAny(strings.TrimSpace(g.bones[at:to]+" ."), "+") && strings.Count(g.bones[at:to], "`")%2 == 0) {
			break
		}
	}
	what := g.code[at:min(to, len(g.code))]
	holes := hole.FindAllStringSubmatch(what, -1)
	bare := strings.TrimSpace(regexp.MustCompile("(?s)`[^`]*`|'[^'\n]*'|\"[^\"\n]*\"").ReplaceAllString(what, "''"))
	if len(holes) == 0 {
		return "", !regexp.MustCompile(`^''$|^[^?]*\?\s*''\s*:\s*''$`).MatchString(bare) && !harmless.MatchString(what)
	}
	for _, h := range holes {
		v := strings.TrimSpace(h[1])
		from := imports(g.code)[v]
		if !harmless.MatchString(v) && !regexp.MustCompile(`\.(svg|png|jpe?g|webp|gif|avif)$`).MatchString(from[1]) {
			return v, true
		}
	}
	return "", false
}

// steady says whether a query is only put together from names the program
// itself has fixed, such as the name of a table.
func steady(t string) bool {
	ms := fixedSQL.FindAllStringSubmatch(t, -1)
	for _, m := range ms {
		if !regexp.MustCompile(`^_?([\w]+\.)?_?[A-Z][A-Z0-9_]*$`).MatchString(m[1] + m[2] + m[3]) {
			return false
		}
	}
	return len(ms) > 0
}

// also says something about a line once for each file, and counts the others.
func (k *look) also(rule, file string, line int, title, text, why, fix string) {
	for i, f := range k.out {
		if f.Rule != rule || f.File != file {
			continue
		}
		n := 1
		if at := strings.LastIndex(f.Detail, " There "); at >= 0 {
			fmt.Sscanf(f.Detail[at:], " There %s %d", new(string), &n)
			k.out[i].Detail, n = f.Detail[:at], n+1
		}
		if n == 1 {
			k.out[i].Detail += " There is 1 more like it in this file."
		} else {
			k.out[i].Detail += fmt.Sprintf(" There are %d more like it in this file.", n)
		}
		return
	}
	k.say(rule, model.Warn, file, line, title+": `"+text+"`", why, fix)
}

// ---- Tables anyone can read ----

var (
	newTable = regexp.MustCompile(`(?i)\bcreate\s+table\s+(?:if\s+not\s+exists\s+)?(?:"?(\w+)"?\s*\.\s*)?"?(\w+)"?\s*\(`)
	rowLevel = `(?i)\balter\s+table\s+(?:if\s+exists\s+)?(?:only\s+)?(?:"?\w+"?\s*\.\s*)?"?%s"?\s+(?:force\s+|enable\s+)row\s+level\s+security`
	anyRow   = regexp.MustCompile(`(?is)\bcreate\s+policy\s+("[^"]+"|\w+)\s+on\s+([\w."]+)([^;]*)`)
	switched = regexp.MustCompile(`(?i)\balter\s+table\s+(?:only\s+)?([\w."]+)\s+disable\s+row\s+level\s+security`)
)

// tables looks at databases that answer the browser directly, as Supabase's
// does. There, a table without row level security is open to anyone.
func (k *look) tables() {
	var all, mine []string
	direct := false
	for _, c := range k.every {
		if path.Ext(c.Path) == ".sql" && !tests.MatchString(c.Path) {
			mine = append(mine, c.Path)
		}
	}
	if len(mine) == 0 {
		return
	}
	for _, p := range k.now.Paths() {
		if path.Ext(p) == ".sql" {
			all = append(all, p)
			direct = direct || strings.Contains("/"+p, "/supabase/")
		} else if path.Base(p) == "package.json" {
			direct = direct || strings.Contains(k.now.Read(p), `"@supabase/`)
		}
	}
	if !direct {
		return
	}
	sql := map[string]string{}
	for _, p := range all {
		sql[p] = regexp.MustCompile(`--[^\n]*`).ReplaceAllStringFunc(k.now.Read(p), func(s string) string { return strings.Repeat(" ", len(s)) })
	}
	for _, c := range k.every {
		s, ok := sql[c.Path]
		if !ok || tests.MatchString(c.Path) {
			continue
		}
		at := newLines(c).at
		for _, m := range newTable.FindAllStringSubmatchIndex(s, -1) {
			n, name, in := lineAt(s, m[0]), s[m[4]:m[5]], ""
			if m[2] >= 0 {
				in = strings.ToLower(s[m[2]:m[3]])
			}
			if !at[n] || in != "" && in != "public" {
				continue // other schemas are not served
			}
			on, shut := regexp.MustCompile(fmt.Sprintf(rowLevel, regexp.QuoteMeta(name))), false
			for _, t := range sql {
				shut = shut || on.MatchString(t)
			}
			if !shut {
				k.say("open-table", model.Warn, c.Path, n, "Anyone with the page's key can read and change every row of `"+name+"`",
					"The database answers browsers directly, and nothing switches on row level security for this table.", "Add: alter table "+name+" enable row level security; and a policy for who may do what.")
			}
		}
		for _, m := range switched.FindAllStringSubmatchIndex(s, -1) {
			if n := lineAt(s, m[0]); at[n] {
				k.say("open-table", model.Warn, c.Path, n, "Opens `"+strings.ReplaceAll(s[m[2]:m[3]], `"`, "")+"` to anyone with the page's key", "It switches row level security off.", "Leave it on, and add a policy for what is needed.")
			}
		}
		for _, m := range anyRow.FindAllStringSubmatchIndex(s, -1) {
			rest := strings.ToLower(s[m[6]:m[7]])
			writes := !regexp.MustCompile(`\bfor\s+select\b`).MatchString(rest)
			free := regexp.MustCompile(`\b(using|check)\s*\(\s*true\s*\)`).MatchString(rest)
			to := regexp.MustCompile(`\bto\s+([\w, ]+)`).FindStringSubmatch(rest)
			if n := lineAt(s, m[0]); at[n] && writes && free && (to == nil || strings.Contains(to[1], "public") || strings.Contains(to[1], "anon")) {
				if meant.MatchString(strings.Join(strings.Split(k.now.Read(c.Path), "\n")[max(n-4, 0):n], "\n")) {
					continue // the comment above it says so
				}
				does := "change"
				if regexp.MustCompile(`\bfor\s+insert\b`).MatchString(rest) {
					does = "add rows to"
				}
				k.say("open-table", model.Warn, c.Path, n, "Anyone may "+does+" `"+strings.ReplaceAll(s[m[4]:m[5]], `"`, "")+"`, signed in or not", "The policy lets every row through, for everyone.", "Say who it is for, such as: to authenticated using (user_id = auth.uid())")
			}
		}
	}
}

// ---- Things nobody waits for ----

var (
	bareCall = regexp.MustCompile(`(?m)^[ \t]*([A-Za-z_$][\w$]*)\([^\n]*\);?[ \t]*$`)
	eachOf   = regexp.MustCompile(`\.forEach\(\s*async\b`)
	inIf     = regexp.MustCompile(`\bif\s*\(\s*!?\s*([A-Za-z_$][\w$]*)\s*\(`)
	keywords = map[string]bool{"if": true, "for": true, "while": true, "switch": true, "return": true, "function": true, "super": true, "catch": true, "expect": true, "describe": true, "it": true, "test": true, "with": true}
)

// callee finds a function by the name a file uses for it, there or where it
// was brought in from.
func (k *look) callee(g *page, name string) *function {
	if f := g.function(name); f != nil {
		return f
	}
	from, ok := imports(g.code)[name]
	if !ok || from[0] == "*" {
		return nil
	}
	to := k.graph().file(g.path, from[1])
	if to == "" {
		return nil
	}
	for _, e := range k.graph().real(edge{to, []string{from[0]}}, 0) {
		if f := k.open(e.to).function(append(e.names, from[0])[0]); f != nil {
			return f
		}
	}
	return nil
}

func (k *look) waiting() {
	for _, c := range k.changes {
		if !script.MatchString(c.Path) {
			continue
		}
		g, at := k.open(c.Path), newLines(c).at
		for _, m := range eachOf.FindAllStringIndex(g.bones, -1) {
			if n := lineAt(g.bones, m[0]); at[n] && !g.explained(n) {
				k.say("not-awaited", model.Warn, c.Path, n, "forEach does not wait for what it starts here", "The next line runs before any of it has finished, and an error in it goes nowhere.", "Use for…of with await, or await Promise.all(list.map(…)).")
			}
		}
		for _, m := range inIf.FindAllStringSubmatchIndex(g.bones, -1) {
			n, name := lineAt(g.bones, m[0]), g.bones[m[2]:m[3]]
			if !at[n] || keywords[name] {
				continue
			}
			if f := k.callee(g, name); f != nil && f.async {
				k.say("not-awaited", model.Warn, c.Path, n, "`"+name+"` is asked and its answer is not waited for, so it always counts as yes", "It is async, and a promise is never false.", "Write: await "+name+"(…)")
			}
		}
		for _, m := range bareCall.FindAllStringSubmatchIndex(g.bones, -1) {
			n, name := lineAt(g.bones, m[2]), g.bones[m[2]:m[3]]
			if !at[n] || keywords[name] || g.explained(n) {
				continue
			}
			if up := strings.TrimRight(g.bones[:m[0]], " \t\n"); up != "" && !strings.ContainsAny(up[len(up)-1:], ";{})`'\"") {
				continue // in the middle of something longer
			}
			// With nothing after it, only the failure is lost, and the console has that.
			if next := strings.TrimLeft(g.bones[m[1]:], " \t\n"); next == "" || next[0] == '}' || next[0] == ')' || next[0] == '.' || strings.HasPrefix(next, "</script") || g.bones[m[0]] != ' ' && g.bones[m[0]] != '\t' {
				continue
			}
			f := k.callee(g, name)
			if f == nil || !f.async || strings.Contains(f.body, "catch") || regexp.MustCompile(`\.(then|catch|finally)\b`).MatchString(g.bones[m[0]:m[1]]) {
				continue
			}
			k.say("not-awaited", model.Warn, c.Path, n, "Nobody waits for `"+name+"`, or hears if it fails", "It is async, so the lines after it run first.", "Await it, or add a catch that says what happens then.")
		}
	}
}

// ---- Failures nobody hears of ----

var (
	// What looks like a fair answer. Whoever gets null can at least tell.
	nothing   = `(\[\]|\{\}|""|''|0|new (?:Map|Set)\(\))`
	catches   = regexp.MustCompile(`\bcatch\s*(?:\([^)]*\))?\s*\{`)
	givesNone = regexp.MustCompile(`\breturn\s+` + nothing + `\s*;?\s*$`)
	softCatch = regexp.MustCompile(`\.catch\(\s*\(?\s*\w*\s*\)?\s*=>\s*(?:\(\s*(\{\})\s*\)|(\[\]|new (?:Map|Set)\(\)))\s*\)`)
	onError   = regexp.MustCompile(`\bif\s*\(\s*(\w*[eE]rr(?:or)?)\s*(?:\|\|[^)]*)?\)\s*(?:\{\s*)?return\s+(\[\]|\{\}|""|''|0|null|undefined|false)\s*;?\s*(?:\}|\n)`)
	speaks    = regexp.MustCompile(`(?i)throw|\blog\b|logger|console|report|capture|warn|error|fail|toast|alert|notify|track|std(err|out)|print|show|\bset[A-Z]`)
	modest    = regexp.MustCompile(`(?i)^_*(main|parse|read|detect|exists|has|is|can|try|safe|maybe|guess|peek|cached?|load(from)?(cache|storage|local))`)
	reaches   = regexp.MustCompile(`\bawait\b|\.then\(|\bfetch\(|\b(read|write|exec|open|spawn)\w*Sync\(`)
	pyCatch   = regexp.MustCompile(`(?m)^([ \t]*)except\b(\s+Exception\b[^:\n]*|\s*):[ \t]*\n[ \t]+(return (?:\[\]|\{\}|""|''|0))[ \t]*$`)
	refuses   = regexp.MustCompile(`\bres(?:ponse)?\s*\.\s*(?:status\(\s*4\d\d\s*\)|sendStatus\(\s*4\d\d\s*\))[^;]*;?\s*$`)
	ifs       = regexp.MustCompile(`\bif\s*\(`)
)

// quiet lists the places in a file where a failure turns into an empty answer.
func quiet(g *page) (out []struct {
	line int
	gets string
}) {
	add := func(at int, gets string) {
		n := lineAt(g.code, at)
		if f := g.around(n); f != nil && modest.MatchString(f.name) {
			return // its name says that it may come back with nothing
		}
		if !g.explained(n) && !g.explained(n+1) {
			out = append(out, struct {
				line int
				gets string
			}{n, gets})
		}
	}
	if path.Ext(g.path) == ".py" {
		for _, m := range pyCatch.FindAllStringSubmatchIndex(g.code, -1) {
			add(m[3], strings.TrimPrefix(g.code[m[6]:m[7]], "return "))
		}
		return
	}
	if !script.MatchString(g.path) {
		return
	}
	for _, m := range catches.FindAllStringIndex(g.bones, -1) {
		body, e := within(g.code, g.bones, m[1]-1)
		tried := g.code[opening(g.bones, strings.LastIndexByte(g.bones[:m[0]], '}')):m[0]]
		// Turning text into an address or a number may honestly give nothing.
		if r := givesNone.FindStringSubmatch(strings.TrimSpace(body)); e > 0 && r != nil && !speaks.MatchString(body) && reaches.MatchString(tried) {
			add(m[0], r[1])
		}
	}
	for _, m := range softCatch.FindAllStringSubmatchIndex(g.code, -1) {
		if up := strings.TrimRight(g.code[:m[0]], " \t\n"); strings.HasSuffix(up, ".json()") || strings.HasSuffix(up, ".text()") {
			continue // what came is not what was expected, and nothing says so honestly
		}
		i := 2
		if m[2] < 0 {
			i = 4
		}
		add(m[0], g.code[m[i]:m[i+1]])
	}
	for _, m := range onError.FindAllStringSubmatchIndex(g.code, -1) {
		add(m[0], g.code[m[4]:m[5]])
	}
	return
}

// habit says whether a repository did this in many places before the change.
// Then it is how things are done there, and not this change's to answer for.
func (k *look) habit() bool {
	n := 0
	for _, p := range k.was.Paths() {
		if !product(p) || tool.MatchString(p) {
			continue
		}
		if s := k.was.Read(p); strings.Contains(s, "catch") || strings.Contains(s, "except") || strings.Contains(s, "rror") {
			if len(quiet(k.read(k.was, "-", p))) > 0 {
				if n++; n == 5 {
					return true
				}
			}
		}
	}
	return false
}

func (k *look) failures() {
	used := 0 // to it: 0 is not known yet, 1 no, 2 yes
	for _, c := range k.changes {
		if tool.MatchString(c.Path) {
			continue
		}
		g, at := k.open(c.Path), newLines(c).at
		for _, q := range quiet(g) {
			if !at[q.line] {
				continue
			}
			if used == 0 {
				if used = 1; k.habit() {
					used = 2
				}
			}
			if used == 1 {
				k.also("hides-failure", c.Path, q.line, "If this fails, whoever asked cannot tell, and gets", q.gets,
					"A failure and an honest empty answer look the same from outside.", "Let the error through, log it, or say in a comment why nothing is the right answer.")
			}
		}
		if !script.MatchString(c.Path) {
			continue
		}
		for _, m := range ifs.FindAllStringIndex(g.bones, -1) {
			e := closing(g.bones, m[1]-1)
			if e < 0 || !strings.HasPrefix(strings.TrimLeft(g.bones[e+1:], " \t\n"), "{") {
				continue
			}
			body, end := within(g.code, g.bones, e+1)
			if end < 0 || !refuses.MatchString(strings.TrimSpace(body)) || regexp.MustCompile(`\b(return|throw|next\s*\()`).MatchString(body) {
				continue
			}
			rest := strings.TrimSpace(strings.TrimLeft(g.bones[end+1:], " \t\n;"))
			if n := lineAt(g.code, end); at[n] || at[lineAt(g.code, m[0])] {
				if rest != "" && rest[0] != '}' && !strings.HasPrefix(rest, "else") {
					k.say("goes-on", model.Warn, c.Path, lineAt(g.code, m[0]), "Refuses the request and then carries on with it", "There is no return after the refusal, so the lines below still run.", "Return right after sending it.")
				}
			}
		}
	}
}

// ---- Settings nobody has written down ----

var envRead = regexp.MustCompile(`(?:process\.env|import\.meta\.env|\benv)\s*(?:\.\s*([A-Z][A-Z0-9_]{3,})|\[\s*['"]([A-Z][A-Z0-9_]{3,})['"]\s*\])|(?:Deno\.env\.get|os\.getenv|os\.environ\.get|os\.Getenv)\(\s*['"]([A-Z][A-Z0-9_]{3,})['"]|os\.environ\[\s*['"]([A-Z][A-Z0-9_]{3,})['"]`)

// optional is a setting the code can do without: it has a fallback, or it is
// only asked whether it is there.
var optional = regexp.MustCompile(`\?\?|\|\||&&|\?|\bif\b|[!=]==?|:=|\bor\b|,\s*['"\d]|\?\.|!!`)

var known = map[string]bool{"NODE_ENV": true, "PROD": true, "MODE": true, "HOME": true, "PATH": true, "VITEST": true, "PORT": true, "HOST": true, "BASE_URL": true, "TMPDIR": true, "SHELL": true, "USER": true, "EDITOR": true, "TERM": true, "DEBUG": true, "LANG": true, "NO_COLOR": true, "FORCE_COLOR": true}

// given are those that the place it runs in sets by itself.
var given = regexp.MustCompile(`^(GITHUB|RUNNER|CI|GITLAB|CIRCLE|VERCEL|NETLIFY|RENDER|RAILWAY|FLY|AWS|LAMBDA|GOOGLE_CLOUD|K_SERVICE|HEROKU|DYNO|CF_PAGES|KUBERNETES|npm|DEPLOY_(URL|ID|PRIME_URL|CONTEXT)|COMMIT_REF|BRANCH$|HEAD$|CONTEXT$|HOSTNAME|TZ$|PWD$|PYTHON|CURL_|REQUESTS_|SSL_|NODE_|LD_|XDG_|JAVA_|GIT_|GO[A-Z]+$|\w+_HOME(_PATH)?$)`)

func (k *look) settings() {
	type place struct {
		file string
		line int
	}
	found := map[string]place{}
	for _, c := range k.changes {
		if tool.MatchString(c.Path) {
			continue
		}
		g, at := k.open(c.Path), newLines(c).at
		code := strings.Split(g.code, "\n")
		for _, l := range c.Added {
			if !at[l.N] || l.N > len(code) {
				continue
			}
			for _, m := range envRead.FindAllStringSubmatch(code[l.N-1], -1) {
				n := m[1] + m[2] + m[3] + m[4]
				if regexp.MustCompile(`\]\s*=[^=]`).MatchString(code[l.N-1]) || g.tested(l.N) {
					continue // it is set here, or looked at right after
				}
				if optional.MatchString(code[l.N-1]) || strings.Contains(m[0], "get") || strings.Contains(m[0], "Get") || l.N < len(code) && regexp.MustCompile(`^\s*(\|\||\?\?|\?|&&|:)`).MatchString(code[l.N]) {
					continue // it can do without
				}
				if _, had := found[n]; !had && !known[n] && !given.MatchString(n) {
					found[n] = place{c.Path, l.N}
				}
			}
		}
	}
	if len(found) == 0 {
		return
	}
	for _, p := range k.now.Paths() {
		if len(found) == 0 {
			return
		}
		if unread.MatchString(p) || made.MatchString(p) || strings.Contains(strings.ToLower(p), "changelog") {
			continue
		}
		s := k.now.Read(p)
		for n, at := range found {
			if !strings.Contains(s, n) {
				continue
			}
			// Written down means a document, a workflow or a settings file. A
			// second place that reads it means it is in use already.
			if !source.MatchString(p) || p != at.file && !tests.MatchString(p) && (k.was.Has(p) && strings.Contains(k.was.Read(p), n)) {
				delete(found, n)
			}
		}
	}
	for n, at := range found {
		k.say("unknown-setting", model.Warn, at.file, at.line, "Reads `"+n+"`, which nothing here sets or explains", "It is empty everywhere until someone knows to set it.", "Add it to .env.example, the deployment's settings or the README.")
	}
}

// ---- Screens ----

var screens = regexp.MustCompile(`\.(svelte|vue)$`) // every use of these runs all of it

var (
	starts = []struct {
		re, stop *regexp.Regexp
		what     string
	}{
		{regexp.MustCompile(`\bsetInterval\(`), regexp.MustCompile(`clearInterval`), "a timer"},
		{regexp.MustCompile(`\b(?:window|document)\.addEventListener\(`), regexp.MustCompile(`removeEventListener|once:\s*true|\bsignal\b`), "a listener"},
		{regexp.MustCompile(`\bnew (?:WebSocket|EventSource|IntersectionObserver|ResizeObserver|MutationObserver)\(`), regexp.MustCompile(`\.close\(|\.disconnect\(|\.unobserve\(`), "a connection"},
	}
	effects = regexp.MustCompile(`(?:\$effect|\buseEffect|\bwatchEffect|\bwatch)\s*\(`)
	awaits  = regexp.MustCompile(`\.then\s*\(|\bawait\b`)
	thenOf  = regexp.MustCompile(`\(([^()]*(?:\([^()]*\)[^()]*)*)\)\s*\.then\s*\($`)
	awaitOf = regexp.MustCompile(`^await\s+[\w$.]+\(([^()]*(?:\([^()]*\)[^()]*)*)\)`)
	guarded = regexp.MustCompile(`(?i)cancel|ignore|abort|stale|\bcurrent\b|active|alive|mounted|signal|latest|token|disposed|destroyed|\bif\s*\(\s*\w+\s*[!=]==?\s*\w+\s*\)`)
	sets    = regexp.MustCompile(`\bset[A-Z]\w*\(|[\w\])]\s*=[^=>]`)
)

// varies says whether a request asks about something that can change while the
// screen is open, and not only about where the server is.
func varies(args string) bool {
	for _, h := range hole.FindAllStringSubmatch(args, -1) {
		if !steadyName.MatchString(strings.TrimSpace(h[1])) {
			return true
		}
	}
	for _, x := range strings.FieldsFunc(regexp.MustCompile("(?s)`[^`]*`|'[^'\n]*'|\"[^\"\n]*\"").ReplaceAllString(args, ""), func(r rune) bool { return r == ',' || r == '+' }) {
		if x = strings.TrimSpace(x); regexp.MustCompile(`^[a-z_$][\w$.?!]*$`).MatchString(x) && !steadyName.MatchString(x) {
			return true
		}
	}
	return false
}

var steadyName = regexp.MustCompile(`(?i)url|base|api|host|endpoint|config|client|token|locale|lang|router|navigate|toast|dispatch|supabase|^db$|^t$|^(null|true|false|undefined|this)$|options|headers|signal|key$|(?-i:^[A-Z0-9_]+$)|=>`)

func (k *look) screens() {
	for _, c := range k.changes {
		if !screen.MatchString(c.Path) {
			continue
		}
		g, at := k.open(c.Path), newLines(c).at
		code := strings.Split(g.code, "\n")
		for _, l := range c.Added {
			if !at[l.N] || l.N > len(code) {
				continue
			}
			for _, s := range starts {
				if s.re.MatchString(code[l.N-1]) && !s.stop.MatchString(g.code) && !g.explained(l.N) && (screens.MatchString(c.Path) || g.within(l.N)) {
					k.say("never-stopped", model.Warn, c.Path, l.N, "Starts "+s.what+" and never stops it", "Each visit to this screen adds another, and the old ones keep running.", "Stop it when the screen goes away.")
				}
			}
		}
		for _, m := range effects.FindAllStringIndex(g.bones, -1) {
			body, e := within(g.bones, g.bones, m[0])
			if e < 0 {
				continue
			}
			code2, _ := within(g.code, g.bones, m[0])
			w := awaits.FindStringIndex(body)
			from, to, mine := lineAt(g.bones, m[0]), lineAt(g.bones, e), false
			for n := from; n <= to; n++ {
				mine = mine || at[n]
			}
			if w == nil || !mine || guarded.MatchString(body) || !sets.MatchString(body[w[1]:]) || g.explained(from) {
				continue
			}
			if after := strings.TrimSpace(g.bones[e+1 : min(len(g.bones), e+200)]); regexp.MustCompile(`^,\s*\[\s*\]`).MatchString(after) {
				continue // it runs once
			}
			ask := thenOf.FindStringSubmatch(code2[:w[1]])
			if ask == nil {
				ask = awaitOf.FindStringSubmatch(code2[w[0]:])
			}
			if ask == nil || !varies(ask[1]) {
				continue // it asks for the same thing every time
			}
			k.say("late-answer", model.Warn, c.Path, from, "An answer that comes back late replaces a newer one here", "This runs again when what it depends on changes, and the first request can finish last.", "Drop the answer if it is no longer the latest one asked for.")
		}
	}
}

// ---- Not finished, by its own account ----

var (
	unready = regexp.MustCompile(`(?i)\bin (?:a |an |the )?(?:real|actual|production|full)(?:[- ]world)? (?:app|application|implementation|system|scenario|version|deployment|setup|project|product|backend|api|service)\b|\bin (?:production|prod|real life|the real world),? (?:this|you|we|use|it|replace|these|that)\b.{0,30}\b(?:would|should|use|need|must|be|come|call)\b` +
		`|\bfor (?:demo|demonstration|illustration)(?: purposes)?\b|\b(?:this is|just|only|using|use) (?:a |an )?(?:placeholder|stub|mock|dummy|fake)\b|\bnot (?:yet )?(?:implemented|wired up|hooked up)\b|\bmock(?:ed)? (?:data|response|implementation)\b|\bplaceholder (?:for now|implementation|data|value|logic)\b` +
		`|\bsimulat(?:e|es|ing) (?:an? |the )?(?:api|network|server|backend|database)\b|\breplace (?:this )?with (?:your|real|actual|the real)\b|\blorem ipsum\b|\b(?:rest|remainder) of (?:the |your )?(?:code|implementation|logic|file)\b.{0,20}\b(?:same|unchanged|here|remains|stays|goes)\b|\.\.\. ?(?:existing|rest of|previous) (?:code|the)|\b(?:implementation|logic|code) (?:goes|would go) here\b|\btemporary (?:hack|workaround|solution)\b|\bas an ai (?:language )?model\b|\bhere(?:'s| is) the (?:updated|complete|full|modified) (?:code|file|version)\b`)
	marked = regexp.MustCompile(`\b(TODO|FIXME|XXX|HACK)\b`)
)

var words = []string{"real", "actual", "production", "in prod", "full", "demo", "illustration", "placeholder", "stub", "mock", "dummy", "fake", "implemented", "wired", "hooked", "simulat", "replace", "lorem", "rest of", "remainder", "...", "goes here", "would go", "temporary", "ai model", "language model", "here's", "here is", "todo", "fixme", "xxx", "hack"}

func (k *look) unfinished() {
	for _, c := range k.changes {
		if tool.MatchString(c.Path) {
			continue
		}
		had, at := k.before(c).text, newLines(c).at
		for _, l := range c.Added {
			t := strings.TrimSpace(l.Text)
			if !at[l.N] || !holds(strings.ToLower(t), words) || strings.Contains(had, t) || regexp.MustCompile(`placeholder\s*[=:]|(?i)\btests?\b`).MatchString(l.Text) {
				continue
			}
			if unready.MatchString(t) {
				k.say("unfinished", model.Warn, c.Path, l.N, "Says itself that it is not finished: `"+clip(t, 110)+"`", "", "Finish it, or take it out of this change.")
			} else if m := marked.FindString(t); m != "" {
				k.say("to-do", model.Info, c.Path, l.N, "Leaves work for later: `"+clip(t, 110)+"`", "", "")
			}
		}
	}
}

// ---- Written, and used by nothing ----

var anyLoad = regexp.MustCompile(`(?:\bfrom\s*|\bimport\s*\(?\s*|\brequire\(\s*)['"]([^'"\n]+)['"]`)

var globs = regexp.MustCompile(`import\.meta\.glob|require\.context|readdir`)

// users says of each file whether anything loads it: 1 if only tests do.
func (k *look) users() map[string]int {
	out := map[string]int{}
	for _, p := range k.now.Paths() {
		if !script.MatchString(p) || made.MatchString(p) {
			continue
		}
		for _, m := range anyLoad.FindAllStringSubmatch(k.open(p).code, -1) { // for its types is a use too
			if f := k.graph().file(p, m[1]); f != "" && f != p {
				if !tests.MatchString(p) {
					out[f] = 2
				} else if out[f] == 0 {
					out[f] = 1
				}
			}
		}
	}
	return out
}

var conventional = regexp.MustCompile(`(^|/)(\+[\w.@()-]+|hooks(\.\w+)?|route|middleware|proxy|instrumentation|page|layout|template|loading|error|global-error|not-found|default|forbidden|unauthorized|robots|sitemap|manifest|icon|apple-icon|opengraph-image|twitter-image|entry[.-]\w+|index|main|mod|app|server|client|router|start|worker|service-worker|sw|params/[^/]+|[^/]*\.config|[^/]*\.remote)\.[jt]sx?$|(^|/)(\+[\w@()-]+|App)\.svelte$|(^|/)(pages|routes|commands|migrations|plugins|functions|workers?|jobs|cron|cli|bin|layouts|skills|assets|registry|showcase)/`)

func (k *look) unused() {
	type idle struct{ file, why string }
	var all []idle
	var users map[string]int
	for _, c := range k.changes {
		if c.Old != "" || !script.MatchString(c.Path) || tool.MatchString(c.Path) || conventional.MatchString(c.Path) {
			continue
		}
		g := k.open(c.Path)
		if ext := path.Ext(c.Path); ext != ".svelte" && ext != ".vue" && !regexp.MustCompile(`(?m)^export\b`).MatchString(g.bones) {
			continue // it does something by being run
		}
		if users == nil {
			users = k.users()
		}
		base, tested, named := path.Base(c.Path), users[c.Path] == 1, false
		stem := regexp.MustCompile(`(\.svelte)?\.\w+$`).ReplaceAllString(base, "")
		if users[c.Path] > 1 || k.graph().offered(c.Path) || strings.Contains(k.now.Read(path.Join(home(k.now, c.Path), "package.json")), stem) {
			continue
		}
		for _, p := range k.now.Paths() {
			if p == c.Path || unread.MatchString(p) || made.MatchString(p) || strings.HasSuffix(p, ".md") {
				continue
			}
			if s := k.now.Read(p); !script.MatchString(p) && strings.Contains(s, base) || script.MatchString(p) && !tests.MatchString(p) && strings.Contains(s, stem) && globs.MatchString(s) {
				named = true // a page, a build file, or something that loads a whole folder
				break
			}
		}
		if named {
			continue
		}
		but := "Nothing in the product loads it, so nobody will notice whether it works."
		if tested {
			but = "Only its test loads it, so the test passes and the product does not change."
		}
		all = append(all, idle{c.Path, but})
	}
	if len(all) > 3 { // a set of parts that came together, most likely
		var some []string
		for _, x := range all[:3] {
			some = append(some, x.file)
		}
		k.say("unused-file", model.Warn, all[0].file, 1, fmt.Sprintf("%d new files are used by nothing", len(all)), "Such as "+strings.Join(some, ", ")+". Nobody will notice whether they work.", "Leave them out until something uses them.")
		return
	}
	for _, x := range all {
		k.say("unused-file", model.Warn, x.file, 1, "This new file is used by nothing", x.why, "Use it, or leave it out until something does.")
	}
}

// ---- Written twice ----

const (
	wordy = 60  // the least that counts as a copy, in words and signs
	alike = .85 // how much of the two must match
)

var bits = regexp.MustCompile(`[A-Za-z_$][\w$]*|\d+|[^\s\w]`)

func runsOf(s string) map[uint64]bool {
	w := bits.FindAllString(s, -1)
	if len(w) < wordy {
		return nil
	}
	out := make(map[uint64]bool, len(w))
	for i := 0; i+6 <= len(w); i++ {
		h := uint64(14695981039346656037)
		for _, x := range w[i : i+6] {
			for j := 0; j < len(x); j++ {
				h = (h ^ uint64(x[j])) * 1099511628211
			}
			h = (h ^ 1) * 1099511628211
		}
		out[h] = true
	}
	return out
}

func same(a, b map[uint64]bool) float64 {
	if len(a) > len(b) {
		a, b = b, a
	}
	if len(a) == 0 || float64(len(a)) < alike*float64(len(b)) {
		return 0
	}
	n := 0
	for x := range a {
		if b[x] {
			n++
		}
	}
	return float64(n) / float64(len(a)+len(b)-n)
}

func (k *look) copies() {
	type part struct {
		file, name string
		line       int
		runs       map[uint64]bool
	}
	parts := func(g *page) (out []part) {
		for _, f := range g.functions() {
			if r := runsOf(f.body); r != nil {
				out = append(out, part{g.path, f.name, f.line, r})
			}
		}
		if ext := path.Ext(g.path); ext == ".svelte" || ext == ".vue" { // a whole component
			if r := runsOf(g.code); r != nil {
				out = append(out, part{g.path, "", 1, r})
			}
		}
		return
	}
	var mine []part
	exts := map[string]bool{}
	for _, c := range k.changes {
		if tool.MatchString(c.Path) {
			continue
		}
		g, old, at := k.open(c.Path), k.before(c), newLines(c).at
		for _, p := range parts(g) {
			if p.name == "" && c.Old != "" || p.name != "" && (old.function(p.name) != nil || !at[p.line]) {
				continue
			}
			mine = append(mine, p)
			exts[path.Ext(c.Path)] = true
		}
	}
	if len(mine) == 0 {
		return
	}
	var pool []part
	for _, p := range k.was.Paths() {
		if product(p) && k.now.Has(p) && (exts[path.Ext(p)] || script.MatchString(p)) {
			pool = append(pool, parts(k.open(p))...)
		}
	}
	said := 0
	for _, m := range mine {
		best, how := part{}, 0.0
		for _, p := range pool {
			if (p.name == "") == (m.name == "") && !(p.file == m.file && p.name == m.name) {
				if s := same(m.runs, p.runs); s > how {
					best, how = p, s
				}
			}
		}
		if how < alike || said >= 5 {
			continue
		}
		if old := k.pages["-"+best.file]; best.name != "" && old != nil && old.function(best.name) == nil {
			continue // both are new
		}
		said++
		if m.name == "" {
			k.say("written-twice", model.Warn, m.file, 1, fmt.Sprintf("This component is %.0f%% the same as %s", how*100, best.file), "A fix to one will miss the other.", "Use the one that is there, with a setting for what differs.")
			continue
		}
		k.say("written-twice", model.Warn, m.file, m.line, fmt.Sprintf("`%s` is %.0f%% the same as `%s`, which is already there", m.name, how*100, best.name), fmt.Sprintf("See %s:%d. A fix to one will miss the other.", best.file, best.line), "Use that one, or move it somewhere both can reach.")
	}
}
