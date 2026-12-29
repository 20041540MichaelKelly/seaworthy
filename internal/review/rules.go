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
				} else if m := envLine.FindStringSubmatch(l.Text); m != nil && envFile.MatchString(c.Path) && !regexp.MustCompile(`^(NEXT_PUBLIC|PUBLIC|VITE|REACT_APP|EXPO_PUBLIC|NUXT_PUBLIC|GATSBY)_`).MatchString(m[1]) && muddle(m[2]) > 3 && strings.ContainsAny(m[2], "0123456789") {
					what, shown = "the value of "+m[1], m[2]
				}
			}
			if what != "" && !k.elsewhere("secret", shown, c.Path) {
				k.say("secret", model.Block, c.Path, l.N, "Holds "+what+": "+shown[:min(8, len(shown))]+"…", everyone, "Replace it where it was made, so that this one stops working, and read the new one from a setting.")
			}
			if what != "" {
				continue
			}
			if m := dressed.FindStringSubmatch(l.Text); m != nil && strings.HasPrefix(m[2], "AIza") && strings.Contains(k.now.Read(c.Path), "authDomain") {
				continue // the key of a Firebase page is there for all to see, and its rules are what guards it
			}
			if m := dressed.FindStringSubmatch(l.Text); m != nil && product(c.Path) && muddle(m[2]) > 3.6 && strings.ContainsAny(m[2], "0123456789") && !strings.Contains(m[2], "..") && !regexp.MustCompile(`^[a-z]+([-_.][a-z0-9]+)+$`).MatchString(m[2]) && !k.elsewhere("secret", m[2], c.Path) {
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
	{"unescaped-html", "Puts text into a page as it stands", regexp.MustCompile(`\{@html\s|dangerouslySetInnerHTML|\.(?:inner|outer)HTML\s*\+?=[^=]|\bv-html=|\binsertAdjacentHTML\(|\|\s*safe\b|\bmark_safe\(`), regexp.MustCompile(`(?i)sanit|purify|JSON\.stringify`),
		"If any of it was typed by a person or came from another service, it can run its own code in the reader's browser.", "Clean it first, or show it as text."},
	{"sql-from-text", "Builds a database query out of text", regexp.MustCompile("(?i)\\b(?:query|execute|raw|unsafe|\\$queryRawUnsafe|\\$executeRawUnsafe|exec|prepare)\\(\\s*(?:" +
		"`[^`]*\\b(?:select|insert|update|delete)\\b[^`]*(?:=|<|>|\\blike|\\bin\\s*\\(|\\bvalues\\s*\\([^)`]*)\\s*'?%?\\$\\{" +
		"|f\"[^\"]*\\b(?:select|insert|update|delete)\\b[^\"]*(?:=|<|>|\\blike|\\bin\\s*\\(|\\bvalues\\s*\\([^)\"]*)\\s*'?%?\\{" +
		"|[\"'][^\"']*\\b(?:select|insert|update|delete)\\b[^\"']*(?:=|<|>|\\blike)\\s*'?%?[\"']\\s*(?:\\+|\\|\\|)\\s*\\w" +
		"|\"[^\"]*\\b(?:select|insert|update|delete)\\b[^\"]*(?:=|<|>|\\blike)\\s*'?%s[^\"]*\"\\s*%\\s)"), regexp.MustCompile(`(?i)\{\s*(\w*(placeholder|marks|holes|params)\w*|qs)\s*\}`),
		"A value with a quote in it changes what the query does.", "Pass the values separately, as parameters."},
	{"shell-from-text", "Builds a command line out of text", regexp.MustCompile("(?:(?:^|[^.\\w])exec|\\bexecSync|\\bchild_process\\.exec|\\bos\\.system|\\bpopen)\\(\\s*(?:`[^`]*\\$\\{|['\"][^'\"]*['\"]\\s*\\+|f['\"][^'\"]*\\{)|\\bsubprocess\\.\\w+\\(\\s*f['\"][^\\n]*shell\\s*=\\s*True"), nil,
		"A value with a space or a semicolon in it runs something else.", "Pass the parts as a list, to something like execFile."},
	{"weak-random", "Makes a secret with a predictable random number", regexp.MustCompile(`(?i)\b\w*(token|secret|password|nonce|otp|passcode|invite_?code|reset_?code|verification_?code)\w*\s*[:=][^;\n]*(Math\.random|random\.(random|randint|choice)|\brand\.(Int|Intn)\()`), nil,
		"Anyone who has seen a few can work out the next.", "Use crypto.randomUUID, or your language's equivalent for secrets."},
	{"unchecked-host", "Switches off the check that it is talking to the right server", regexp.MustCompile(`\brejectUnauthorized:\s*false|NODE_TLS_REJECT_UNAUTHORIZED|\bverify\s*=\s*False\b|InsecureSkipVerify:\s*true|ssl\._create_unverified_context`), nil,
		"Anyone between the two can read and change what is sent.", "Trust the server's own certificate instead."},
	{"unchecked-token", "Reads a token without checking who signed it", regexp.MustCompile(`\bjwt\.decode\(|\bdecodeJwt\(|\bjwtDecode\(|\bjwt_decode\(|verify_signature['"]?\s*:\s*False`), regexp.MustCompile(`\bfunction\b|\bconst\s+(decodeJwt|jwtDecode)\b`),
		"Anyone can write one that says what they like. That is fine for showing a name, and not for deciding what someone may do.", "Verify it if anything is allowed because of what it says."},
	{"runs-text", "Runs text as code", regexp.MustCompile(`(^|[^.\w])eval\(|\bnew Function\(|\bpickle\.loads?\(|\byaml\.load\([^)]*\)?\s*$`), regexp.MustCompile(`SafeLoader|\.eval\(|literal_eval`),
		"Whoever can change the text can do whatever this program can.", "Use something that only reads data."},
	{"written-password", "Lets in anyone who knows the word written here", regexp.MustCompile(`(?i)\b(?:password|passcode|passwd|pin|otp)\s*===?\s*['"][^'"]{3,}['"]`), regexp.MustCompile(`(?i)\btype(of)?\b|\.type\s*===?|\bfield|\bname\b|\bkey\b|\bmode\b|\bstep\b|=>\s*$|===?\s*['"](failed|error|pending|ok|success|valid|invalid|expired|missing|required|sent|true|false|none|text|hidden|show)['"]`),
		"It is the same for everyone, and it is in the code for all to read.", "Check it against what is stored for that person."},
	{"plain-password", "Compares a password as it was typed", regexp.MustCompile(`\.password\s*[!=]==?\s*\w|[\w)]\s*[!=]==?\s*\w+\.password\b`), regexp.MustCompile(`(?i)confirm|repeat|===?\s*(''|""|null|undefined)|old|new|typeof|form\w*\.|values|\bvalue\b|watch\(`),
		"That only works if passwords are stored as they are, so whoever sees the table has them all.", "Store a hash, from bcrypt, scrypt or argon2, and compare with its own function."},
	{"known-secret", "Falls back to a secret that everyone can read here", regexp.MustCompile(`(?i)\w*(?:secret|private_?key|jwt_?key|signing_?key|encryption_?key|password)\w*['"]?\]?\s*\)?\s*(?:\|\||\?\?)\s*['"][^'"\s]{3,}['"]|(?:getenv|environ\.get)\(\s*['"]\w*(?:SECRET|PRIVATE_KEY|JWT|PASSWORD)\w*['"]\s*,\s*['"][^'"\s]{3,}['"]`), regexp.MustCompile(`(?:\|\||\?\?|,)\s*['"][A-Z][A-Z0-9_]+['"]|(?i:password|secret|key)_?(?i:method|mode|type|policy|field|name|label|hint|length|reset|url|path|id|source|provider)\w*['"]?\]?\s*\)?\s*(?:\|\||\?\?)`),
		"If the setting is ever missing, nobody notices, and anyone can sign what they like.", "Stop with an error when it is missing."},
	{"open-cookie", "Lets any script on the page read the sign-in cookie", regexp.MustCompile(`\bres(?:ponse)?\.cookie\(\s*['"]\w*(?i:token|session|auth|jwt)\w*['"]|\bdocument\.cookie\s*=\s*['"` + "`" + `]\w*(?i:token|session|auth|jwt)\w*=`), regexp.MustCompile(`(?i)httpOnly|\{\s*$|options|opts|config|1970|max-age=0`),
		"One script that should not be there is enough to take over the account.", "Set httpOnly, secure and sameSite."},
	{"callers-choice", "Opens whatever the caller names", regexp.MustCompile(`\b(?:readFile|readFileSync|createReadStream|sendFile|unlink|unlinkSync|writeFile|writeFileSync|rm|rmSync)\([^;\n]*(?:\breq(?:uest)?\s*\.\s*(?:query|params|body|nextUrl)\b|searchParams\.get\()|\bfetch\([^;\n]*(?:\breq(?:uest)?\s*\.\s*(?:query|params|body)\b|searchParams\.get\()`), regexp.MustCompile(`(?i)basename|allow|encodeURIComponent|safe`),
		"A name such as ../../.env, or an address inside your own network, is as good as any other.", "Look the name up in a list of what may be asked for."},
	{"open-to-every-site", "Lets every website act as the signed-in person", regexp.MustCompile(`\borigin:\s*(?:true|['"]\*['"])[^}\n]*credentials:\s*true|credentials:\s*true[^}\n]*\borigin:\s*(?:true|['"]\*['"])`), nil,
		"Any page the person visits can read their data here.", "List the sites that may."},
	{"own-machine", "Points at the machine it was written on", regexp.MustCompile(`(?:\b(?:fetch|axios(?:\.\w+)?|connect|io|WebSocket|EventSource|redirect|goto|open|requests\.\w+|http\.(?:Get|Post))\(\s*|\b(?:href|src|action|baseURL|baseUrl)\s*[=:]\s*\{?|\b\w*(?i:api|server|backend|endpoint|base_?url|host)\w*\s*=\s*)['"` + "`" + `](?:https?|wss?)://(?:localhost|127\.0\.0\.1)(?::\d+)?(?:[/'"` + "`" + `]|$)`), regexp.MustCompile(`(?i)(:(11434|1234|9222)\b|\?\?|\|\||\?|:-|getenv|environ|env[.\[(]|\bdev\b|includes|startsWith|allow|origin|default|fallback|new URL\(|test|\.default\(|\bdef\b|\bprintln?\b|console\.|\blog\b)`),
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
			if describes.MatchString(t) {
				continue // it looks for such a thing, and does not do it
			}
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
					if r.rule == "sql-from-text" && steady(t) || r.rule == "shell-from-text" && counted(t) || fixedHere(g, t) {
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
				case "own-machine":
					if k.elsewhere(r.rule, regexp.MustCompile(`(?:localhost|127\.0\.0\.1)(?::\d+)?`).FindString(t), c.Path) {
						continue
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

// describes is a line that says what some text looks like.
var describes = regexp.MustCompile("\\bregexp\\.MustCompile\\(|\\bnew RegExp\\(|\\bre\\.compile\\(|^\\s*[`'\"]\\|")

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

// counted says whether all that goes into a line is a number, by its name.
func counted(t string) bool {
	ms := hole.FindAllStringSubmatch(t, -1)
	for _, m := range ms {
		if !regexp.MustCompile(`(?i)^\s*([\w.]*\b(\w*(pid|port)|process\.pid)|Number\(.*\)|parseInt\(.*\))\s*$`).MatchString(m[1]) {
			return false
		}
	}
	return len(ms) > 0
}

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

// raw says whether what is put into a page on this line can hold somebody's
// text, and which part. A value that cannot be followed is given the benefit
// of the doubt: only what is seen to come from outside, or to be turned into
// HTML by something that does not clean it, is worth a person's time.
func raw(g *page, n int) (string, bool) {
	from := 0
	for i := 1; i < n; i++ {
		from += strings.IndexByte(g.bones[from:], '\n') + 1
	}
	end := from + strings.IndexByte(g.bones[from:]+"\n", '\n')
	if clean.MatchString(g.code) && !strings.Contains(g.code, "innerHTML") || drawn.MatchString(g.code) {
		return "", false
	}
	what := ""
	if m := sink.FindStringIndex(g.bones[from:end]); m != nil {
		at := from + m[1]
		to, d := at, 0
		for ; to < len(g.bones); to++ {
			switch g.bones[to] {
			case '(', '[', '{':
				d++
			case ')', ']', '}':
				d--
			}
			if d < 0 || d == 0 && (g.bones[to] == ';' || g.bones[to] == '\n' && strings.Count(g.bones[at:to], "`")%2 == 0 && !strings.HasSuffix(strings.TrimSpace(g.bones[at:to]), "+")) {
				break
			}
		}
		what = g.code[at:min(to, len(g.code))]
	} else if i := strings.Index(g.bones[from:end], "dangerouslySetInnerHTML"); i >= 0 {
		in, _ := within(g.code, g.bones, from+i)
		_, what, _ = strings.Cut(in, "__html")
		what = strings.Trim(what, " \t\n:},")
	} else if m := regexp.MustCompile(`\{@html\s+([^}]*(?:\{[^}]*\}[^}]*)*)\}|v-html="([^"]*)"|\bmark_safe\((.*)\)|\{\{\s*([^}|]*)\|\s*safe`).FindStringSubmatch(g.code[from:end]); m != nil {
		what = m[1] + m[2] + m[3] + m[4]
	}
	return open1(g, strings.TrimSpace(what), 0)
}

// clean is what makes HTML safe, and turns is what makes it without.
var (
	clean = regexp.MustCompile(`(?i)sanit|purify|bleach`)
	turns = regexp.MustCompile(`(?i)\b(marked|showdown|snarkdown|markdown\w*|md2?html|md\.render|remarkable|commonmark|converter)\b.*\(|\.replace\([^)]*,\s*['"` + "`" + `(][^)]*<|\bmdToHtml\w*\(|\bmarkdownToHtml\w*\(`)
)

func open1(g *page, what string, deep int) (string, bool) {
	if what == "" || deep > 2 || harmless.MatchString(what) || clean.MatchString(what) || strings.Contains(what, "JSON.stringify") {
		return "", false
	}
	if turns.MatchString(what) {
		return clip(what, 60), true
	}
	if hs := hole.FindAllStringSubmatch(what, -1); len(hs) > 0 {
		for _, h := range hs {
			v := strings.TrimSpace(h[1])
			if regexp.MustCompile(`^[a-z_$][\w$]*(\??\.[\w$]+)+$`).MatchString(v) && !harmless.MatchString(v) && !regexp.MustCompile(`(?i)(id|class\w*|color|width|height|size|index|type|status|state|severity|url|src|icon|time|date|at)$|styles?\.`).MatchString(v) {
				return v, true
			}
			if s, open := traced(g, v, deep); open {
				return s, true
			}
		}
		return "", false
	}
	return traced(g, what, deep)
}

// traced follows a name to what it was given in the same file.
func traced(g *page, name string, deep int) (string, bool) {
	if !regexp.MustCompile(`^[\w$]+$`).MatchString(name) {
		return "", false
	}
	for _, m := range regexp.MustCompile(`(?m)(?:^|[^.\w$])`+regexp.QuoteMeta(name)+`\s*(?::[^=\n]+)?=\s*([^=\n][^\n]*)`).FindAllStringSubmatch(g.code, -1) {
		if s, open := open1(g, strings.TrimRight(strings.TrimSpace(m[1]), ";"), deep+1); open {
			return s, true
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
	if !k.again(rule, file) {
		k.say(rule, model.Warn, file, line, title+": `"+text+"`", why, fix)
	}
}

// again counts one more of what was already said about a file.
func (k *look) again(rule, file string) bool {
	for i, f := range k.out {
		if f.Rule != rule || f.File != file {
			continue
		}
		n, said := 1, f.Detail
		if at := strings.LastIndex(said, "There "); at >= 0 && strings.HasSuffix(said, " more like it in this file.") {
			fmt.Sscanf(said[at:], "There %s %d", new(string), &n)
			said, n = strings.TrimSpace(said[:at]), n+1
		}
		more := "There is 1 more like it in this file."
		if n > 1 {
			more = fmt.Sprintf("There are %d more like it in this file.", n)
		}
		k.out[i].Detail = strings.TrimSpace(said + " " + more)
		return true
	}
	return false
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
	// Something is lost if one of these fails. Reading can be done again.
	keeps    = regexp.MustCompile(`(?i)^_*(save|store|update|upsert|insert|delete|remove|create|send|post|put|patch|write|record|add|submit|publish|persist|upload|pay|charge|refund|book|cancel|notify|email|lock|unlock|enrol\w*|register|compress|export|generate)`)
	keywords = map[string]bool{"if": true, "for": true, "while": true, "switch": true, "return": true, "function": true, "super": true, "catch": true, "expect": true, "describe": true, "it": true, "test": true, "with": true}
)

// callee finds a function by the name a file uses for it.
func (k *look) callee(g *page, name string) *function {
	_, f := k.calleeIn(g, name)
	return f
}

// calleeIn also gives the file it is in: this one, or where it was brought in
// from. A name that stands for several things here is nobody's.
func (k *look) calleeIn(g *page, name string) (*page, *function) {
	if f := g.function(name); f != nil {
		if len(regexp.MustCompile(`\b(?:function\*?|const|let|var|def)\s+`+regexp.QuoteMeta(name)+`\b`).FindAllString(g.bones, 2)) > 1 {
			return nil, nil
		}
		return g, f
	}
	if path.Ext(g.path) == ".py" {
		return k.pyCallee(g, name)
	}
	from, ok := g.imports()[name]
	if !ok || from[0] == "*" {
		return nil, nil
	}
	to := k.graph().file(g.path, from[1])
	if to == "" {
		return nil, nil
	}
	for _, e := range k.graph().real(edge{to, []string{from[0]}}, 0) {
		p := k.open(e.to)
		if f := p.function(append(e.names, from[0])[0]); f != nil {
			return p, f
		}
	}
	return nil, nil
}

// pyCallee follows "from a.b import c".
func (k *look) pyCallee(g *page, name string) (*page, *function) {
	m := regexp.MustCompile(`(?m)^\s*from\s+([\w.]+)\s+import\s+(?:\([^)]*|[^\n]*)\b` + regexp.QuoteMeta(name) + `\b`).FindStringSubmatch(g.code)
	if m == nil {
		return nil, nil
	}
	want := strings.ReplaceAll(strings.TrimLeft(m[1], "."), ".", "/")
	for d := path.Dir(g.path); ; d = path.Dir(d) {
		for _, x := range []string{want + ".py", want + "/__init__.py"} {
			if f := path.Join(d, x); k.now.Has(f) {
				if fn := k.open(f).function(name); fn != nil {
					return k.open(f), fn
				}
			}
		}
		if d == "." || d == "/" {
			return nil, nil
		}
	}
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
			if f == nil || !f.async || !keeps.MatchString(name) || strings.Contains(f.body, "catch") || regexp.MustCompile(`\.(then|catch|finally)\b`).MatchString(g.bones[m[0]:m[1]]) {
				continue
			}
			k.say("not-awaited", model.Warn, c.Path, n, "Nobody waits for `"+name+"`, or hears if it fails", "It is async, so the lines after it run first.", "Await it, or add a catch that says what happens then.")
		}
	}
}

// ---- Failures nobody hears of ----

var (
	onError = regexp.MustCompile(`\bif\s*\(\s*(\w*[eE]rr(?:or)?)\s*(?:\|\|[^)]*)?\)\s*(?:\{\s*)?return\s+(\[\]|\{\}|""|''|0|null|undefined|false)\s*;?\s*(?:\}|\n)`)
	refuses = regexp.MustCompile(`\bres(?:ponse)?\s*\.\s*(?:status\(\s*4\d\d\s*\)|sendStatus\(\s*4\d\d\s*\))[^;]*;?\s*$`)
	ifs     = regexp.MustCompile(`\bif\s*\(`)
)

// dropped lists the lines of a file that have an error in hand and give back
// an empty answer instead.
func dropped(g *page) map[int]string {
	out := map[int]string{}
	if script.MatchString(g.path) {
		for _, m := range onError.FindAllStringSubmatchIndex(g.code, -1) {
			if n := lineAt(g.code, m[0]); !g.explained(n) && !g.explained(n+1) {
				out[n] = g.code[m[4]:m[5]]
			}
		}
	}
	return out
}

// habit says whether a repository did this in many places before the change.
// Then it is how things are done there, and not this change's to answer for.
func (k *look) habit() bool {
	n := 0
	for _, p := range k.was.Paths() {
		if product(p) && !tool.MatchString(p) && holds(k.was.Read(p), []string{"err", "Err"}) && len(dropped(k.read(k.was, "-", p))) > 0 {
			if n++; n == 5 {
				return true
			}
		}
	}
	return false
}

// asked is the name of the function or method a line is in.
func (g *page) asked(n int) string {
	lines := strings.Split(g.bones, "\n")
	for i := min(n, len(lines)) - 1; i >= 0 && i > n-30; i-- {
		if m := regexp.MustCompile(`^\s*(?:(?:export|default|public|private|protected|static|async|function|const|let)\s+)*([A-Za-z_$][\w$]*)\s*(?::[^=]*)?(?:=\s*(?:async\s*)?)?\([^;]*$`).FindStringSubmatch(lines[i]); m != nil && !regexp.MustCompile(`^(if|for|while|switch|catch|return|await|throw)$`).MatchString(m[1]) && strings.Contains(lines[i], "{") {
			return m[1]
		}
	}
	return ""
}

func (k *look) failures() {
	used := 0 // to it: 0 is not known yet, 1 no, 2 yes
	for _, c := range k.changes {
		if tool.MatchString(c.Path) {
			continue
		}
		g, at := k.open(c.Path), newLines(c).at
		drops := dropped(g)
		for _, l := range c.Added {
			gets, here := drops[l.N]
			if !here || !at[l.N] {
				continue
			}
			if gets == "false" && regexp.MustCompile(`^(can|may|is|has|should|allow|check|valid|verif)`).MatchString(g.asked(l.N)) {
				continue // when in doubt, no: that is how such a question should be answered
			}
			if used == 0 {
				if used = 1; k.habit() {
					used = 2
				}
			}
			if used == 1 {
				k.also("hides-failure", c.Path, l.N, "Has the error in hand and does not mention it: whoever asked gets", gets,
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

var known = map[string]bool{"NODE_ENV": true, "PROD": true, "MODE": true, "HOME": true, "PATH": true, "VITEST": true, "PORT": true, "HOST": true, "BASE_URL": true, "TMPDIR": true, "SHELL": true, "USER": true, "EDITOR": true, "TERM": true, "DEBUG": true, "LANG": true, "NO_COLOR": true, "FORCE_COLOR": true}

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

// chosen says whether part of what is asked for is typed or picked right here,
// and so can change again before the answer is in.
func chosen(code, args string) bool {
	said := regexp.MustCompile("(?s)`[^`]*`|'[^'\n]*'|\"[^\"\n]*\"").ReplaceAllString(args, "")
	for _, h := range hole.FindAllStringSubmatch(args, -1) {
		said += " " + h[1]
	}
	for _, x := range regexp.MustCompile(`(?:^|[^.\w$])([A-Za-z_$][\w$]*)`).FindAllStringSubmatch(said, -1) {
		root := regexp.QuoteMeta(x[1])
		if regexp.MustCompile(`(?i)^(\w*(query|search|term|filter|debounced|typed|input|phone|text)\w*|page|tab)$`).MatchString(x[1]) ||
			regexp.MustCompile(`\b(?:const|let)\s*\[\s*`+root+`\s*,|\blet\s+`+root+`\s*(?::[^=\n]+)?=\s*\$state\b|\bconst\s+`+root+`\s*=\s*(?:ref|reactive)\(`).MatchString(code) {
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
			if ask == nil || !varies(ask[1]) || !chosen(g.code, ask[1]) {
				continue // it asks for the same thing every time, or for what the page around it decides
			}
			k.say("late-answer", model.Warn, c.Path, from, "An answer that comes back late replaces a newer one here", "This runs again when what it depends on changes, and the first request can finish last.", "Drop the answer if it is no longer the latest one asked for.")
		}
	}
}

// ---- Not finished, by its own account ----

var (
	unready = regexp.MustCompile(`(?i)\bin (?:a |an |the )?(?:real|actual|production|full)(?:[- ]world)? (?:app|application|implementation|system|scenario|version|deployment|setup|project|product|backend|api|service)\b|\bin (?:production|prod|real life|the real world),? (?:this|you|we|use|it|replace|these|that)\b.{0,30}\b(?:would|should|use|need|must|be|come|call)\b` +
		`|\bfor (?:demo|demonstration|illustration) purposes\b|\bfor (?:the |this )?demo,|\b(?:this is|just) (?:a |an )?(?:placeholder|stub|mock|dummy|fake)\b|(?://|#|\*).*\b(?:mock(?:ed)? (?:data|response|check|implementation)|just mock it)\b|\bplaceholder (?:for now|for (?:the |a |future |real )?[\w ]*(?:logic|implementation|code)|implementation|data|logic)\b` +
		`|\b(?:throw|raise|toast|alert|return)\b.*\bnot (?:yet )?implemented\b` +
		`|\bsimulat(?:e|es|ing) (?:an? |the )?(?:api|network|server|backend|database)\b|\breplace (?:this )?with (?:your|real|actual|the real)\b|\blorem ipsum\b|\b(?:rest|remainder) of (?:the |your )?(?:code|implementation|logic)\b.{0,20}\b(?:same|unchanged|here|remains|goes)\b|\.\.\. ?(?:existing|rest of|previous) (?:code|the)|\b(?:implementation|logic|code) (?:goes|would go) here\b|\btemporary (?:hack|workaround|solution)\b|\bas an ai (?:language )?model\b|\bhere(?:'s| is) the (?:updated|complete|full|modified) (?:code|file|version)\b`)
	denied = regexp.MustCompile(`(?i)\b(?:no|not|never|without|isn't|avoid|instead of|rather than|abstract\w*|subclass\w*)\b[^.]{0,20}\b(?:placeholder|stub|mock|dummy|fake)|\babstract|\bsubclass`)
	marked = regexp.MustCompile(`\b(TODO|FIXME|XXX|HACK)\b`)
)

var words = []string{"real", "actual", "production", "in prod", "full", "demo", "illustration", "placeholder", "stub", "mock", "dummy", "fake", "implemented", "wired", "hooked", "simulat", "replace", "lorem", "rest of", "remainder", "...", "goes here", "would go", "temporary", "ai model", "language model", "here's", "here is", "todo", "fixme", "xxx", "hack"}

func (k *look) unfinished() {
	said, last := map[string]bool{}, ""
	for _, c := range k.changes {
		if tool.MatchString(c.Path) {
			continue
		}
		had, at := k.before(c).text, newLines(c).at
		for _, l := range c.Added {
			t := strings.TrimSpace(l.Text)
			if !at[l.N] || !holds(strings.ToLower(t), words) || describes.MatchString(t) || strings.Contains(had, t) || regexp.MustCompile(`placeholder\s*[=:]|(?i)\btests?\b`).MatchString(l.Text) {
				continue
			}
			if regexp.MustCompile(`^//\s*//`).MatchString(t) || strings.Contains(strings.ToLower(t), "env") && strings.Contains(strings.ToLower(strings.Join(k.open(c.Path).lines[min(l.N, len(k.open(c.Path).lines)):min(l.N+3, len(k.open(c.Path).lines))], " ")), "env") {
				continue // code that is switched off, or a setting that is read right below
			}
			if unready.MatchString(t) && !denied.MatchString(t) {
				if !said[t] || c.Path == last { // the same words in another file are the same piece of work
					k.also("unfinished", c.Path, l.N, "Says itself that it is not finished", clip(t, 110), "", "Finish it, or take it out of this change.")
				}
				said[t], last = true, c.Path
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

var helps = regexp.MustCompile(`['"](vitest|jest|@jest/\w+|chai|mocha|node:test|@playwright/test|@testing-library/[\w-]+|@storybook/[\w-]+|cypress|sinon|msw|supertest)(/[\w-]+)*['"]`)

var conventional = regexp.MustCompile(`(^|/)(\+[\w.@()-]+|hooks(\.\w+)?|route|middleware|proxy|instrumentation|page|layout|template|loading|error|global-error|not-found|default|forbidden|unauthorized|robots|sitemap|manifest|icon|apple-icon|opengraph-image|twitter-image|entry[.-]\w+|index|main|mod|app|server|client|router|start|worker|service-worker|sw|params/[^/]+|i18n/request|[^/]*\.(config|setup)|[^/]*global-?setup[^/]*|[^/]*\.remote)\.[jt]sx?$|(^|/)(\+[\w@()-]+|App)\.svelte$|(^|/)(pages|routes|commands|migrations|plugins|functions|workers?|jobs|cron|cli|bin|layouts|skills|assets|registry|showcase|convex)/`)

func (k *look) unused() {
	type idle struct{ file, why string }
	var all []idle
	var users map[string]int
	for _, c := range k.changes {
		if c.Old != "" || !script.MatchString(c.Path) || tool.MatchString(c.Path) || conventional.MatchString(c.Path) {
			continue
		}
		g := k.open(c.Path)
		if ext := path.Ext(c.Path); ext != ".svelte" && ext != ".vue" && !regexp.MustCompile(`(?m)^export\b`).MatchString(g.bones) || helps.MatchString(g.code) {
			continue // it does something by being run, or it is there for the tests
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
			if s := k.now.Read(p); !script.MatchString(p) && strings.Contains(s, base) || script.MatchString(p) && !tests.MatchString(p) && strings.Contains(s, stem) && (globs.MatchString(s) || regexp.MustCompile(`(?m)^\s*(//|\{?/\*).*\bimport\b.*\b`+regexp.QuoteMeta(stem)+`\b`).MatchString(s)) {
				named = true // a page, a build file, something that loads a whole folder, or a line switched off for now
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
