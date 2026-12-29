// SPDX-License-Identifier: MIT

package review

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/20041540MichaelKelly/seaworthy/internal/gitx"
)

type files map[string]string

func repo(t *testing.T, steps ...files) (gitx.Repo, []string) {
	t.Helper()
	r := gitx.Repo{Dir: t.TempDir()}
	git := func(a ...string) string {
		t.Helper()
		out, err := r.Git(a...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	git("init", "-q", "-b", "main")
	var at []string
	for _, s := range steps {
		for p, text := range s {
			f := filepath.Join(r.Dir, p)
			if text == "" {
				os.Remove(f)
				continue
			}
			os.MkdirAll(filepath.Dir(f), 0o755)
			if err := os.WriteFile(f, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		git("add", "-A")
		git("-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "x")
		at = append(at, git("rev-parse", "HEAD"))
	}
	return r, at
}

// asks makes n doors that all ask who is calling.
func asks(n int, more files) files {
	out := files{"package.json": `{"name":"shop"}`}
	for i := 0; i < n; i++ {
		out[fmt.Sprintf("src/routes/api/thing%d/+server.ts", i)] = "import { requireUser } from '$lib/auth';\nexport const POST = async (event) => {\n  const me = await requireUser(event);\n  return save(me);\n};\n"
	}
	for p, s := range more {
		out[p] = s
	}
	return out
}

const long = `
export function total(lines, rates, country) {
  let sum = 0;
  for (const line of lines) {
    const rate = rates[country] ?? rates.default;
    const net = line.price * line.quantity - (line.discount ?? 0);
    sum += Math.round(net * (1 + rate) * 100) / 100;
  }
  return sum > 0 ? sum : 0;
}
`

func TestReview(t *testing.T) {
	fake := func(parts ...string) string { return strings.Join(parts, "") } // so that this file holds nothing that looks real
	for _, c := range []struct {
		name          string
		before, after files
		want          []string // rule file:line
	}{
		// Who may call it.
		{"a new door that does not ask", asks(4, nil), files{"src/routes/api/order/+server.ts": "export const POST = async ({ request }) => {\n  return save(await request.json());\n};\n"}, []string{"open-door src/routes/api/order/+server.ts:1"}},
		{"one that asks", asks(4, nil), files{"src/routes/api/order/+server.ts": "export const POST = async (event) => save(await requireUser(event));\n"}, nil},
		{"one that asks in a function of its own", asks(4, nil), files{"src/routes/api/order/+server.ts": "async function mine(event) { return requireUser(event); }\nexport const POST = async (event) => save(await mine(event));\n"}, nil},
		{"one whose comment says why", asks(4, nil), files{"src/routes/api/order/+server.ts": "// Anyone may post here: it is the contact form.\nexport const POST = async ({ request }) => save(await request.json());\n"}, nil},
		{"one that asks in another file", asks(4, files{"src/lib/owner.ts": "export async function ownerOf(event) {\n  const me = await requireUser(event);\n  return me.id;\n}\n"}), files{"src/routes/api/order/+server.ts": "import { ownerOf } from '$lib/owner';\nexport const POST = async (event) => save(await ownerOf(event));\n"}, nil},
		{"one that only clears it", asks(4, nil), files{"src/routes/api/order/+server.ts": "export const POST = async (event) => { clearSession(event); return save(event); };\n"}, []string{"open-door src/routes/api/order/+server.ts:1"}},
		{"signing in cannot ask who you are", asks(4, nil), files{"src/routes/api/login/+server.ts": "export const POST = async ({ request }) => start(await request.json());\n"}, nil},
		{"an app where few ask", asks(2, nil), files{"src/routes/api/order/+server.ts": "export const POST = async ({ request }) => save(await request.json());\n"}, nil},
		{"reading is compared with reading", asks(4, nil), files{"src/routes/api/list/+server.ts": "export const GET = async () => all();\n"}, nil},
		{"the change that makes asking usual finds the one it missed", asks(0, files{"src/routes/api/old/+server.ts": "export const POST = async ({ request }) => save(await request.json());\n"}), asks(4, nil), []string{"open-door src/routes/api/old/+server.ts:1"}},
		{"a door that was open already is left to the daily look", asks(4, files{"src/routes/api/old/+server.ts": "export const POST = async ({ request }) => save(await request.json());\n"}), files{"src/routes/api/new/+server.ts": "export const POST = async (event) => save(await requireUser(event));\n"}, nil},
		{"asking is taken out", asks(4, nil), files{"src/routes/api/thing1/+server.ts": "export const POST = async (event) => {\n  return save(event);\n};\n"}, []string{"stopped-asking src/routes/api/thing1/+server.ts:1"}},
		{"asking moves to where every request goes", asks(1, nil), files{"src/routes/api/thing0/+server.ts": "export const POST = async (event) => {\n  return save(event);\n};\n", "src/hooks.server.ts": "export const handle = async ({ event, resolve }) => { await requireUser(event); return resolve(event); };\n"}, nil},
		{"one of several actions", files{"package.json": "{}"}, files{"src/routes/a/+page.server.ts": "export const actions = {\n  one: async ({ locals }) => save(locals.user),\n  two: async ({ locals }) => save(locals.user),\n  three: async ({ locals }) => save(locals.user),\n  four: async ({ request }) => wipe(await request.formData()),\n};\n"}, []string{"open-door src/routes/a/+page.server.ts:5"}},
		{"Next: a server action", files{"package.json": "{}"}, files{"app/actions.ts": "'use server'\nexport async function a(x) { const s = await auth(); return db.a(s, x) }\nexport async function b(x) { const s = await auth(); return db.b(s, x) }\nexport async function c(x) { const s = await auth(); return db.c(s, x) }\nexport async function wipe(id) { return db.wipe(id) }\n"}, []string{"open-door app/actions.ts:5"}},
		{"Next: a route", files{"app/api/a/route.ts": "export async function POST(r) { const s = await getServerSession(o); return go(s) }\n", "app/api/b/route.ts": "export async function POST(r) { const s = await getServerSession(o); return go(s) }\n", "app/api/c/route.ts": "export async function DELETE(r) { const s = await getServerSession(o); return go(s) }\n"}, files{"app/api/d/route.ts": "export async function POST(r) {\n  return go(await r.json())\n}\n"}, []string{"open-door app/api/d/route.ts:1"}},
		{"Express", files{"server.js": "import express from 'express';\nconst app = express();\napp.post('/a', requireAuth, (req, res) => go(req, res));\napp.post('/b', requireAuth, (req, res) => go(req, res));\napp.post('/c', requireAuth, (req, res) => go(req, res));\n"}, files{"server.js": "import express from 'express';\nconst app = express();\napp.post('/a', requireAuth, (req, res) => go(req, res));\napp.post('/b', requireAuth, (req, res) => go(req, res));\napp.post('/c', requireAuth, (req, res) => go(req, res));\napp.post('/refund', (req, res) => refund(req.body, res));\n"}, []string{"open-door server.js:6"}},
		{"Express, with asking for all of them", files{"server.js": "import express from 'express';\nconst app = express();\napp.use(requireAuth);\n"}, files{"server.js": "import express from 'express';\nconst app = express();\napp.use(requireAuth);\napp.post('/refund', (req, res) => refund(req.body, res));\n"}, nil},
		{"FastAPI", files{"api.py": "@router.post('/a')\nasync def a(x: X, user=Depends(get_current_user)):\n    return 1\n\n@router.post('/b')\nasync def b(x: X, user=Depends(get_current_user)):\n    return 1\n\n@router.post('/c')\nasync def c(x: X, user=Depends(get_current_user)):\n    return 1\n"}, files{"more.py": "@router.delete('/orders/{id}')\nasync def drop(id: int):\n    return wipe(id)\n"}, []string{"open-door more.py:2"}},

		// Secrets.
		{"a key", nil, files{"src/a.ts": "const key = '" + fake("AKIA", "QWERTYUIOPASDFGH") + "';\n"}, []string{"secret src/a.ts:1"}},
		{"a key in a test", nil, files{"src/a.test.ts": "const key = '" + fake("AKIA", "QWERTYUIOPASDFGH") + "';\n"}, nil},
		{"a key in an example", nil, files{"README.md": "key = " + fake("AKIA", "QWERTYUIOPASDFGH") + "\n"}, nil},
		{"a settings file with a value in it", nil, files{".env": "API_KEY=" + fake("9f8e7d6c5b", "4a39281706") + "\nPORT=3000\n", ".env.example": "API_KEY=" + fake("9f8e7d6c5b", "4a39281706") + "\n"}, []string{"secret .env:1"}},
		{"a password in an address", nil, files{"src/db.ts": "const at = 'postgres://app:" + fake("Hq7tRz", "91k") + "@db.shop.io/app';\n"}, []string{"secret src/db.ts:1"}},
		{"a secret sent to every browser", nil, files{"src/a.ts": "const k = import.meta.env.VITE_SERVICE_ROLE_KEY;\n", "src/b.ts": "const k = import.meta.env.VITE_GEMINI_API_KEY;\nconst m = import.meta.env.VITE_MAPS_KEY;\n", "README.md": "VITE_SERVICE_ROLE_KEY VITE_GEMINI_API_KEY VITE_MAPS_KEY\n"}, []string{"secret-shown src/a.ts:1", "secret-shown src/b.ts:1"}},

		// Risky lines.
		{"text as it stands", nil, files{"src/A.svelte": "<script>\nlet note = marked.parse(text);\n</script>\n<p>{@html note}</p>\n<p>{@html escape(note)}</p>\n", "src/b.js": "card.innerHTML = `<b>${user.name}</b>`;\ncard.innerHTML = `<b>${escapeHtml(user.name)}</b>`;\ncard.innerHTML = '';\nlist.innerHTML = `<i class=\"${open ? 'a' : 'b'}\">${rows.length}</i>`;\n"}, []string{"unescaped-html src/A.svelte:4", "unescaped-html src/b.js:1"}},
		{"cleaned first", nil, files{"src/A.svelte": "<script>\nimport DOMPurify from 'dompurify';\nlet note = DOMPurify.sanitize(marked.parse(text));\n</script>\n<p>{@html note}</p>\n"}, nil},
		{"a query out of text", nil, files{"src/a.ts": "await db.query(`select * from users where id = ${id}`);\nawait db.query(`select * from ${table}`);\nconst r = db.prepare('select a from b').all() as Array<{ a: string }>;\nawait db.query('select * from users where id = $1', [id]);\nawait sql`select * from users where id = ${id}`;\n"}, []string{"sql-from-text src/a.ts:1"}},
		{"a query out of text, Python", nil, files{"a.py": "cur.execute(f\"select * from users where id = {id}\")\ncur.execute('select * from users where id = %s', (id,))\n"}, []string{"sql-from-text a.py:1"}},
		{"a command out of text", nil, files{"src/a.ts": "execSync(`convert ${name} out.png`);\nexecFile('convert', [name]);\n"}, []string{"shell-from-text src/a.ts:1"}},
		{"a predictable token", nil, files{"src/a.ts": "const resetToken = Math.random().toString(36);\nconst jitter = Math.random() * 100;\n"}, []string{"weak-random src/a.ts:1"}},
		{"the machine it was written on", nil, files{"src/a.ts": "const apiUrl = 'http://localhost:3000/api';\nconst to = process.env.API ?? 'http://localhost:3000/api';\n", "README.md": "API\n"}, []string{"own-machine src/a.ts:1"}},
		{"a file the caller names", nil, files{"src/a.ts": "const f = await readFile('docs/' + req.query.name);\n"}, []string{"callers-choice src/a.ts:1"}},
		{"a conflict left in", nil, files{"src/a.ts": "a();\n<<<<<<< HEAD\nb();\n=======\nc();\n>>>>>>> x\n"}, []string{"conflict-left src/a.ts:2"}},

		// Tables.
		{"a table anyone can read", nil, files{"supabase/migrations/1.sql": "create table public.notes (id int);\ncreate table private.keys (id int);\ncreate table orders (id int);\nalter table orders enable row level security;\n"}, []string{"open-table supabase/migrations/1.sql:1"}},
		{"another kind of database", nil, files{"db/1.sql": "create table notes (id int);\n"}, nil},
		{"a policy for everyone", nil, files{"supabase/migrations/1.sql": "create table notes (id int);\nalter table notes enable row level security;\ncreate policy \"all\" on notes for all using (true);\ncreate policy \"read\" on notes for select using (true);\ncreate policy \"own\" on notes for update to authenticated using (true);\n"}, []string{"open-table supabase/migrations/1.sql:3"}},

		// Code in the wrong place.
		{"Next.js puts something in the place of a few", files{"package.json": `{"dependencies":{"next":"16"}}`}, files{"src/lib/a.ts": "import path from 'path';\nexport const root = path.join(process.cwd(), 'x');\n", "src/lib/b.ts": "import fs from 'fs';\nimport os from 'node:os';\nexport const all = fs.readdirSync(os.homedir());\n", "src/app/page.tsx": "'use client';\nimport { root } from '../lib/a';\nimport { all } from '../lib/b';\nexport default () => root + all;\n"}, []string{"server-only src/lib/b.ts:1"}},
		{"a page that needs a server", files{"package.json": "{}", "src/lib/log.ts": "export const log = (s) => s;\n", "src/routes/+page.svelte": "<script>\nimport { log } from '$lib/log';\n</script>\n"}, files{"src/lib/log.ts": "export const log = (s) => process.stderr.write(s);\n"}, []string{"server-only src/lib/log.ts:1"}},
		{"the same, loaded by a server only", files{"package.json": "{}", "src/lib/log.ts": "export const log = (s) => s;\n", "src/routes/+page.server.ts": "import { log } from '$lib/log';\n"}, files{"src/lib/log.ts": "export const log = (s) => process.stderr.write(s);\n"}, nil},
		{"the same, once it has looked", files{"package.json": "{}", "src/lib/log.ts": "export const log = (s) => s;\n", "src/routes/+page.svelte": "<script>\nimport { log } from '$lib/log';\n</script>\n"}, files{"src/lib/log.ts": "export const log = (s) => typeof process === 'undefined' ? 0 : process.stderr.write(s);\n"}, nil},
		{"only what a page takes is loaded", files{"package.json": "{}", "src/lib/index.ts": "export { a } from './a';\nexport { b } from './b';\n", "src/lib/a.ts": "export const a = 1;\n", "src/lib/b.ts": "export const b = 1;\n", "src/routes/+page.svelte": "<script>\nimport { a } from '$lib';\n</script>\n"}, files{"src/lib/a.ts": "export const a = process.cwd();\n", "src/lib/b.ts": "export const b = process.cwd();\n"}, []string{"server-only src/lib/a.ts:1"}},
		{"through a package's own name and a short name", files{"packages/ui/package.json": `{"name":"@shop/ui","exports":{".":"./src/main.ts"}}`, "packages/ui/src/main.ts": "export const x = 1;\n", "web/package.json": "{}", "web/tsconfig.json": "{\n  // short names\n  \"compilerOptions\": { \"paths\": { \"@/*\": [\"./src/*\"], } }\n}\n", "web/src/here.tsx": "'use client'\nimport { y } from '@/there';\n", "web/src/there.ts": "import { x } from '@shop/ui';\nexport const y = x;\n"}, files{"packages/ui/src/main.ts": "export const x = process.argv;\n"}, []string{"server-only packages/ui/src/main.ts:1"}},
		{"too soon for a browser", files{"package.json": `{"devDependencies":{"@sveltejs/kit":"2"}}`, "svelte.config.js": "x"}, files{"src/routes/+page.svelte": "<script>\nlet a = localStorage.getItem('a');\nlet b = $derived(1);\nfunction c() { return window.innerWidth; }\nonMount(() => { a = localStorage.getItem('b'); });\n$effect(() => document.title = a);\n</script>\n"}, []string{"too-soon src/routes/+page.svelte:2"}},
		{"an app the server never draws", files{"package.json": `{"devDependencies":{"@sveltejs/kit":"2"}}`, "svelte.config.js": "x", "src/routes/+layout.ts": "export const ssr = false;\n"}, files{"src/routes/+page.svelte": "<script>\nlet a = localStorage.getItem('a');\n</script>\n"}, nil},

		// Things nobody waits for.
		{"a call nobody waits for", files{"src/save.ts": "export async function save(x) {\n  await db.put(x);\n}\n"}, files{"src/a.ts": "import { save } from './save';\nexport async function go(x) {\n  save(x);\n  await save(x);\n  void save(x);\n  return save(x);\n}\n"}, []string{"not-awaited src/a.ts:3"}},
		{"one that deals with its own failures", files{"src/save.ts": "export async function save(x) {\n  try { await db.put(x); } catch (e) { report(e); }\n}\n"}, files{"src/a.ts": "import { save } from './save';\nexport function go(x) {\n  save(x);\n}\n"}, nil},
		{"an answer that always counts as yes", nil, files{"src/a.ts": "async function allowed(u) { return db.ok(u); }\nexport async function go(u) {\n  if (allowed(u)) return 1;\n  if (await allowed(u)) return 1;\n}\n"}, []string{"not-awaited src/a.ts:3"}},
		{"forEach with async", nil, files{"src/a.ts": "export async function go(xs) {\n  xs.forEach(async (x) => { await send(x); });\n}\n"}, []string{"not-awaited src/a.ts:2"}},

		// Failures nobody hears of.
		{"an error in hand, and not a word", nil, files{"src/a.ts": "export async function list() {\n  const { data, error } = await db.from('x').select();\n  if (error || !data) return [];\n  return data;\n}\n"}, []string{"hides-failure src/a.ts:3"}},
		{"with a reason", nil, files{"src/a.ts": "export async function list() {\n  const { data, error } = await db.from('x').select();\n  // The list is optional: the page works without it.\n  if (error) return [];\n  return data;\n}\n"}, nil},
		{"with a comment that is no reason", nil, files{"src/a.ts": "export async function list() {\n  const { data, error } = await db.from('x').select();\n  // Return an empty list\n  if (error) return [];\n  return data;\n}\n"}, []string{"hides-failure src/a.ts:4"}},
		{"what is done all over already", files{"src/1.ts": "if (err) return null;\n", "src/2.ts": "if (err) return null;\n", "src/3.ts": "if (err) return null;\n", "src/4.ts": "if (err) return null;\n", "src/5.ts": "if (err) return null;\n"}, files{"src/6.ts": "if (err) return null;\n"}, nil},
		{"one that is logged", nil, files{"src/a.ts": "export async function list() {\n  const { data, error } = await db.from('x').select();\n  if (error) {\n    console.error(error);\n    return [];\n  }\n  return data;\n}\n"}, nil},
		{"refuses and goes on", nil, files{"src/a.js": "function pay(req, res) {\n  if (!req.user) {\n    res.status(401).json({ error: 'no' });\n  }\n  charge(req.body);\n  if (!req.body) {\n    res.status(400).end();\n    return;\n  }\n  if (req.x) {\n    res.status(400).end();\n  } else {\n    ok();\n  }\n}\n"}, []string{"goes-on src/a.js:2"}},

		// Kept in two places.
		{"added to one list of two", files{"src/kinds.ts": "export type Kind = 'talk' | 'lab' | 'note' | 'quiz';\n", "src/check.ts": "const kinds = ['talk', 'lab', 'note', 'quiz'];\n"}, files{"src/kinds.ts": "export type Kind = 'talk' | 'lab' | 'note' | 'quiz' | 'video';\n"}, []string{"half-added src/kinds.ts:1"}},
		{"added to a switch of the same", files{"src/kinds.ts": "export const kinds = ['talk', 'lab', 'note'];\n", "src/show.ts": "switch (k) {\n  case 'talk': return a;\n  case 'lab': return b;\n  case 'note': return c;\n}\n"}, files{"src/kinds.ts": "export const kinds = ['talk', 'lab', 'note', 'video'];\n"}, []string{"half-added src/kinds.ts:1"}},
		{"added to both", files{"src/kinds.ts": "export type Kind = 'talk' | 'lab' | 'note' | 'quiz';\n", "src/check.ts": "const kinds = ['talk', 'lab', 'note', 'quiz'];\n"}, files{"src/kinds.ts": "export type Kind = 'talk' | 'lab' | 'note' | 'quiz' | 'video';\n", "src/check.ts": "const kinds = ['talk', 'lab', 'note', 'quiz', 'video'];\n"}, nil},
		{"lists that were never alike", files{"src/kinds.ts": "export type Kind = 'talk' | 'lab' | 'note' | 'quiz';\n", "src/check.ts": "const kinds = ['talk', 'lab', 'note'];\n"}, files{"src/kinds.ts": "export type Kind = 'talk' | 'lab' | 'note' | 'quiz' | 'video';\n"}, nil},
		{"a value changed in one place", files{"src/a.ts": "export const MAX_UPLOAD_BYTES = 5000000;\n", "web/b.ts": "const MAX_UPLOAD_BYTES = 5000000;\n"}, files{"src/a.ts": "export const MAX_UPLOAD_BYTES = 9000000;\n"}, []string{"half-changed web/b.ts:1"}},
		{"one of two that fit answers it", files{"package.json": "{}", "src/routes/api/orders/[id]/+server.ts": "export const DELETE = () => 1;\n", "src/routes/api/orders/names/+server.ts": "export const POST = () => 1;\n"}, files{"src/lib/a.ts": "const c = await fetch(`/api/orders/${id}`, { method: 'DELETE' });\n"}, nil},
		{"nothing answers it", files{"package.json": "{}", "src/routes/api/orders/[id]/+server.ts": "export const GET = () => 1;\n"}, files{"src/lib/a.ts": "const a = await fetch(`/api/orders/${id}`);\nconst b = await fetch('/api/order');\nconst c = await fetch(`/api/orders/${id}`, { method: 'DELETE' });\n"}, []string{"no-such-door src/lib/a.ts:2", "no-such-door src/lib/a.ts:3"}},

		// Lines that do less than they seem to.
		{"only the first one", nil, files{"src/a.ts": "a = b.replace(\"\\r\", '');\na = b.replaceAll(\"\\r\", '');\na = b.replace(/\\r/g, '');\na = b.replace('-', '');\n"}, []string{"first-only src/a.ts:1"}},
		{"a backslash that is left alone", nil, files{"src/a.ts": "a = b.replace(/\"/g, '\\\\\"');\na = b.replace(/\\\\/g, '\\\\\\\\').replace(/\"/g, '\\\\\"');\na = b.replace(/\\./g, '\\\\.');\n"}, []string{"half-escaped src/a.ts:1"}},
		{"nought counts as nothing", nil, files{"src/a.ts": "a = xs.filter((x) => x.order);\nb = xs.filter((x) => x.name);\nc = p.opacity || 1;\nd = p.opacity ?? 1;\n"}, []string{"zero-is-missing src/a.ts:1"}},
		{"a first one that may not be there", nil, files{"src/a.ts": "a = rows ? rows[0].id : 1;\nb = rows?.[0]?.id ?? 1;\n"}, []string{"empty-is-true src/a.ts:1"}},
		{"after the last one", nil, files{"src/a.ts": "a = today <= Date.parse(weeks[i + 1]?.date);\n"}, []string{"no-next src/a.ts:1"}},
		{"a file of values between commas", nil, files{"src/a.ts": "a = rows.map((r) => r.join(',')).join('\\n');\nb = rows.map((r) => r.map(quote).join(',')).join('\\n');\n"}, []string{"bare-commas src/a.ts:1"}},
		{"one of two put right", files{"src/a.ts": "const total = price * count + price * rate;\n", "src/b.ts": "x();\nconst total = price * count + price * rate;\n"}, files{"src/a.ts": "const total = price * count + price * count * rate;\n"}, []string{"half-fixed src/a.ts:1"}},
		{"both put right", files{"src/a.ts": "const total = price * count + price * rate;\n", "src/b.ts": "x();\nconst total = price * count + price * rate;\n"}, files{"src/a.ts": "const total = price * count + price * count * rate;\n", "src/b.ts": "x();\nconst total = price * count + price * count * rate;\n"}, nil},
		{"an answer looked at after a cast", nil, files{"src/a.ts": "export async function a() {\n  const res = await fetch('/x');\n  const d = (await res.json()) as {\n    x?: string;\n  };\n  if (!res.ok) throw new Error('x');\n  return d;\n}\n"}, nil},
		{"an answer that is caught if it is no good", nil, files{"src/a.ts": "export async function a() {\n  try {\n    const res = await fetch('/x');\n    return (await res.json()).data.find((x) => x.id);\n  } catch {\n    return fallback;\n  }\n}\nexport async function b() {\n  try {\n    const res = await fetch('/x');\n    return (await res.json()).data || [];\n  } catch {\n    return [];\n  }\n}\n"}, []string{"unread-answer src/a.ts:11"}},
		{"a setting about a password", nil, files{"src/a.ts": "export const how = auth.reset_password_method ?? 'code';\n"}, nil},
		{"a command with a number in it", nil, files{"src/a.ts": "exec(`taskkill /PID ${pid} /F`);\nexec(`kill ${process.pid}`);\n"}, nil},
		{"a script in a folder the workflow made", nil, files{"check.py": "print(1)\n", ".github/workflows/a.yml": "jobs:\n  a:\n    steps:\n      - uses: actions/checkout@v4\n        with:\n          path: base\n      - run: python base/check.py\n      - run: python base/gone.py\n"}, []string{"no-such-file .github/workflows/a.yml:8"}},
		{"a file that helps the tests", nil, files{"package.json": "{}", "src/integration/helpers.ts": "import { expect } from 'vitest';\nexport const same = (a, b) => expect(a).toBe(b);\n"}, nil},
		{"one secret in two files", nil, files{"src/a.ts": fake("const client_secret = 'GOCS", "PX-4uH9kLm-1o7Sk-geV6Cu5clXq';\n"), "src/b.ts": fake("const client_secret = 'GOCS", "PX-4uH9kLm-1o7Sk-geV6Cu5clXq';\n")}, []string{"secret src/a.ts:1"}},
		{"an answer nobody looked at", nil, files{"src/a.ts": "export async function a() {\n  const res = await fetch('/x');\n  return res.json();\n}\nexport async function b() {\n  const res = await fetch('/x');\n  if (!res.ok) throw new Error('x');\n  return res.json();\n}\nexport async function c() {\n  const res = await fetch('/x');\n  const d = await res.json();\n  if (d.error) throw new Error(d.error);\n}\n"}, []string{"unread-answer src/a.ts:2"}},
		{"no time limit", nil, files{"a.py": "r = requests.get(url)\nr = requests.get(url, timeout=5)\n"}, []string{"no-time-limit a.py:1"}},

		// More risky lines.
		{"a password as it was typed", nil, files{"src/a.ts": "if (user.password === password) go();\nif (password === confirmPassword) go();\nif (form.password === '') no();\n"}, []string{"plain-password src/a.ts:1"}},
		{"a secret everyone knows", files{"README.md": "JWT_SECRET, API_URL"}, files{"src/a.ts": "const s = process.env.JWT_SECRET || 'dev-secret';\nconst u = process.env.API_URL || 'https://x.io';\n"}, []string{"known-secret src/a.ts:1"}},
		{"a sign-in cookie any script can read", nil, files{"src/a.ts": "res.cookie('token', t);\nres.cookie('token', t, { httpOnly: true });\nres.cookie('theme', t);\n"}, []string{"open-cookie src/a.ts:1"}},
		{"a setting that is empty in a browser", files{"package.json": `{"dependencies":{"next":"16"}}`, "README.md": "STRIPE_KEY"}, files{"app/pay.tsx": "'use client'\nconst k = process.env.STRIPE_KEY;\nconst p = process.env.NEXT_PUBLIC_KEY;\nconst n = process.env.NODE_ENV;\n", "README.md": "STRIPE_KEY NEXT_PUBLIC_KEY"}, []string{"empty-in-browser app/pay.tsx:2"}},

		{"a password written into the code", nil, files{"src/a.ts": "if (login === 'a' && password === '1234') go();\nif (input.type === 'password') hide();\n"}, []string{"written-password src/a.ts:1"}},
		{"a number nobody measured", nil, files{"src/a.ts": "const activeUsers = Math.floor(Math.random() * 100);\nconst delay = Math.random() * 100;\n"}, []string{"made-up src/a.ts:1"}},
		{"a private key", nil, files{"key": fake("-----BEGIN OPENSSH ", "PRIVATE KEY-----\n") + strings.Repeat("b3BlbnNzaC1r", 6) + "\n", "rules.yml": fake("find: -----BEGIN ", "PRIVATE KEY-----\n")}, []string{"secret key:1"}},

		// Databases with data in them.
		{"a migration that has been run", files{"db/migrations/001_a.sql": "create table a (id int);\n"}, files{"db/migrations/001_a.sql": "create table a (id bigint);\n"}, []string{"edited-migration db/migrations/001_a.sql:1"}},
		{"only its comment", files{"db/migrations/001_a.sql": "create table a (id int);\n"}, files{"db/migrations/001_a.sql": "-- Accounts\ncreate table a (id int);\n"}, nil},
		{"rows that have nothing to put there", nil, files{"db/migrations/002_b.sql": "alter table a add column b text not null;\nalter table a add column c text not null default '';\nalter table a drop column d;\n"}, []string{"drops-data db/migrations/002_b.sql:3", "needs-a-value db/migrations/002_b.sql:1"}},

		// Names of things that are not there.
		{"a script nobody wrote", files{"package.json": `{"scripts":{"build":"x"}}`}, files{".github/workflows/a.yml": "jobs:\n  a:\n    steps:\n      - run: npm run build\n      - run: npm run biuld\n"}, []string{"no-such-script .github/workflows/a.yml:5"}},
		{"a program that is not there", files{"tools/a.mjs": "x\n"}, files{"package.json": "{\"scripts\":{\n\"a\":\"node tools/a.mjs\",\n\"b\":\"node tools/b.mjs\"}}\n"}, []string{"no-such-file package.json:3"}},
		{"moved, and still called by its old name", files{"scripts/check/links.mjs": "export const a = 1;\nexport const b = 2;\nexport const c = 3;\n", "ci/run.yml": "a: 1\nrun: node scripts/check/links.mjs\n"}, files{"scripts/check/links.mjs": "", "tools/check/links.mjs": "export const a = 1;\nexport const b = 2;\nexport const c = 3;\n"}, []string{"old-path ci/run.yml:2"}},
		{"new in one language only", files{"i18n/en.json": "{\n\"a\": \"A\",\n\"b\": \"B\",\n\"c\": \"C\",\n\"d\": \"D\",\n\"e\": \"E\"\n}\n", "i18n/ga.json": "{\n\"a\": \"A\",\n\"b\": \"B\",\n\"c\": \"C\",\n\"d\": \"D\",\n\"e\": \"E\"\n}\n"}, files{"i18n/en.json": "{\n\"a\": \"A\",\n\"b\": \"B\",\n\"c\": \"C\",\n\"d\": \"D\",\n\"f\": \"F\",\n\"e\": \"E\"\n}\n"}, []string{"untranslated i18n/en.json:6"}},
		{"two versions of one package", files{"package.json": `{"dependencies":{"katex":"^0.16.8"}}`, "src/app.html": "<link href=\"https://cdn.jsdelivr.net/npm/katex@0.16.8/dist/katex.min.css\">\n"}, files{"package.json": `{"dependencies":{"katex":"^0.18.1"}}`}, []string{"two-versions src/app.html:1"}},

		// The rest.
		{"a timer that is never stopped", nil, files{"src/A.svelte": "<script>\nonMount(() => { setInterval(tick, 1000); });\n</script>\n"}, []string{"never-stopped src/A.svelte:2"}},
		{"one that is", nil, files{"src/A.svelte": "<script>\nonMount(() => { const t = setInterval(tick, 1000); return () => clearInterval(t); });\n</script>\n"}, nil},
		{"an answer that comes back late", nil, files{"src/A.tsx": "export function A() {\n  const [phone, setPhone] = useState('');\n  useEffect(() => {\n    fetch('/x/' + phone).then((r) => r.json()).then((d) => setData(d));\n  }, [phone]);\n}\n"}, []string{"late-answer src/A.tsx:3"}},
		{"an answer about something that has the name of a setting", nil, files{"src/A.tsx": "export function A({ folder }) {\n  const [env, setEnv] = useState('');\n  useEffect(() => {\n    const go = async () => {\n      const res = await fetch(`${API}/env?path=${encodeURIComponent(folder)}`);\n      if (res.ok) setAll((await res.json()).all);\n    };\n    go();\n  }, [folder, env]);\n}\n"}, nil},
		{"an answer about what the page around it decides", nil, files{"src/A.tsx": "export function A({ id }) {\n  useEffect(() => {\n    fetch('/x/' + id).then((r) => r.json()).then((d) => setData(d));\n  }, [id]);\n}\n"}, nil},
		{"a quote escaped after the backslash, a line before", nil, files{"src/a.ts": "export const toml = (s) => s\n  .replace(/\\\\/g, '\\\\\\\\')\n  .replace(/\"/g, '\\\\\"')\n  .replace(/\\n/g, '\\\\n');\n"}, nil},
		{"the way back out of a migration", nil, files{"migrations/1.sql": "CREATE TABLE a (id int);\nDROP TABLE b;\n-- migrate:down\nDROP TABLE a;\n"}, []string{"drops-data migrations/1.sql:2"}},
		{"a way in that is called test-call", files{"app/api/a/route.ts": "export async function GET() { return Response.json({ a: 1 }); }\n"}, files{"app/api/test-call/route.ts": "export async function POST() { return Response.json({ a: 1 }); }\n", "app/page.tsx": "const r = await fetch('/api/test-call', { method: 'POST' });\nconst s = await fetch('/api/best-call', { method: 'POST' });\nif (r.ok && s.ok) go();\n"}, []string{"no-such-door app/page.tsx:2"}},
		{"it only looks for such a line", nil, files{"src/a.go": "package a\n\nvar bad = regexp.MustCompile(`rejectUnauthorized: false|TODO|this is a placeholder`)\n"}, nil},
		{"a bar in a table", nil, files{"src/a.ts": "export const cell = (s) => s.replaceAll('|', '\\\\|');\n"}, nil},
		{"the cookie is taken away", nil, files{"src/a.ts": "export const out = () => { document.cookie = 'session_token=; expires=Thu, 01 Jan 1970 00:00:00 UTC; path=/;'; };\n"}, nil},
		{"the key of a Firebase page", nil, files{"src/a.ts": fake("export const c = { apiKey: 'AIza", "SyD3k9Qm2Lx8Rf1Tz7Wb4Nv6Hc0Jp5Gs1', authDomain: 'x.firebaseapp.com' };\n"), "src/b.ts": fake("export const c = { apiKey: 'AIza", "SyD3k9Qm2Lx8Rf1Tz7Wb4Nv6Hc0Jp5Gs2' };\n")}, []string{"secret src/b.ts:1"}},
		{"one address of somebody's own machine", nil, files{"src/a.ts": "await fetch('http://localhost:3001/a');\n", "src/b.ts": "await fetch('http://localhost:3001/b');\nawait fetch('http://localhost:9000/b');\n"}, []string{"own-machine src/a.ts:1", "own-machine src/b.ts:2"}},
		{"code that is switched off is not unfinished", nil, files{"src/a.ts": "//   // Simulate an API call (replace with the real API)\n// const x = 1;\n// In production, these would be configured via env vars\nconst a = process.env.A;\n"}, nil},
		{"a part that is switched off for now", files{"package.json": "{}"}, files{"src/index.ts": "// import { Case } from './Case'\nrun();\n", "src/Case.tsx": "export const Case = () => null;\n"}, nil},
		{"jobs that Convex runs", files{"package.json": "{}"}, files{"convex/crons.ts": "export default crons;\n"}, nil},
		{"when in doubt, no: a method", nil, files{"src/a.ts": "class A {\n  async canApply(id: number): Promise<boolean> {\n    try {\n      const { data, error } = await db.get(id);\n      if (error || !data) {\n        return false;\n      }\n      return data.ok;\n    } finally {\n      done();\n    }\n  }\n}\nexport default new A();\n"}, nil},
		{"when in doubt, no", nil, files{"src/a.ts": "export async function canEdit(id) {\n  const { data, error } = await db.get(id);\n  if (error || !data) return false;\n  return data.ok;\n}\nexport async function names(id) {\n  const { data, error } = await db.get(id);\n  if (error || !data) return [];\n  return data;\n}\n"}, []string{"hides-failure src/a.ts:8"}},
		{"a list that is written in the code", asks(4, files{"src/routes/api/r1/+server.ts": "export const GET = async (e) => { await requireUser(e); return j(await db.all()); };\n", "src/routes/api/r2/+server.ts": "export const GET = async (e) => { await requireUser(e); return j(await db.all()); };\n", "src/routes/api/r3/+server.ts": "export const GET = async (e) => { await requireUser(e); return j(await db.all()); };\n"}), files{"src/routes/api/plans/+server.ts": "export const GET = () => json({ plans: PLANS });\n", "src/routes/api/orders/+server.ts": "export const GET = async () => json(await db.orders.all());\n"}, []string{"open-door src/routes/api/orders/+server.ts:1"}},
		{"says it is not finished", nil, files{"src/a.ts": "// In a real app this would call the payment provider.\nexport const pay = () => true;\n// TODO: rounding\n"}, []string{"to-do src/a.ts:3", "unfinished src/a.ts:1"}},
		{"a file nothing uses", files{"src/main.ts": "run();\n"}, files{"src/helper.ts": "export const help = 1;\n"}, []string{"unused-file src/helper.ts:1"}},
		{"a file only its test uses", files{"src/main.ts": "run();\n"}, files{"src/helper.ts": "export const help = 1;\n", "src/helper.test.ts": "import { help } from './helper';\n"}, []string{"unused-file src/helper.ts:1"}},
		{"a file that is used", files{"src/main.ts": "run();\n"}, files{"src/helper.ts": "export const help = 1;\n", "src/main.ts": "import { help } from './helper';\nrun(help);\n"}, nil},
		{"written twice", files{"src/a.ts": long}, files{"src/b.ts": strings.Replace(long, "total", "basketTotal", 1), "src/main.ts": "import { basketTotal } from './b';\n"}, []string{"written-twice src/b.ts:2"}},
		{"moved, not copied", files{"src/a.ts": long, "src/main.ts": "import { total } from './a';\n"}, files{"src/a.ts": "", "src/b.ts": long, "src/main.ts": "import { total } from './b';\n"}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if c.before == nil {
				c.before = files{"x": "x\n"}
			}
			r, at := repo(t, c.before, c.after)
			got, err := Look(r, at[0], at[1], "")
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Blind) > 0 {
				t.Error(got.Blind)
			}
			var rules []string
			for _, f := range got.Findings {
				if f.Rule == "unused-file" && !strings.HasPrefix(c.name, "a file") {
					continue // most of these are too small to use what they add
				}
				rules = append(rules, fmt.Sprintf("%s %s:%d", f.Rule, f.File, f.Line))
			}
			sort.Strings(rules)
			sort.Strings(c.want)
			if strings.Join(rules, "\n") != strings.Join(c.want, "\n") {
				t.Errorf("said\n  %s\nwant\n  %s", strings.Join(rules, "\n  "), strings.Join(c.want, "\n  "))
			}
		})
	}
}

// What is compared with is where the base branch is now.
func TestTodaysBase(t *testing.T) {
	r, at := repo(t, files{"package.json": "{}"}, asks(4, nil))
	git := func(a ...string) {
		t.Helper()
		if _, err := r.Git(a...); err != nil {
			t.Fatal(err)
		}
	}
	git("checkout", "-q", "-b", "mine", at[0])
	os.MkdirAll(filepath.Join(r.Dir, "src/routes/api/order"), 0o755)
	os.WriteFile(filepath.Join(r.Dir, "src/routes/api/order/+server.ts"), []byte("export const POST = async ({ request }) => save(await request.json());\n"), 0o644)
	git("add", "-A")
	git("-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "x")
	for today, want := range map[string]int{"": 0, at[1]: 1} {
		got, err := Look(r, at[0], "mine", today)
		if err != nil || len(got.Findings) != want {
			t.Errorf("today %.7s: %d findings, want %d (%v)", today, len(got.Findings), want, err)
		}
	}
	all, err := Doors(r, "main")
	if err != nil || len(all) != 0 {
		t.Errorf("every door there asks, and it said %v (%v)", all, err)
	}
}

func TestDailyLook(t *testing.T) {
	r, at := repo(t, asks(4, files{"src/routes/api/old/+server.ts": "export const POST = async ({ request }) => save(await request.json());\n"}))
	got, err := Doors(r, at[0])
	if err != nil || len(got) != 1 || got[0].File != "src/routes/api/old/+server.ts" || !strings.Contains(got[0].Detail, "4 of the other 4") {
		t.Errorf("got %+v (%v)", got, err)
	}
}

// Ten things of one kind are one thing to look at.
func TestOnce(t *testing.T) {
	open := func(names ...string) (out string) {
		for _, n := range names {
			out += fmt.Sprintf("@router.post('/%s')\nasync def %s(id: int):\n    return wipe(id)\n\n", n, n)
		}
		return out
	}
	said := func(more ...string) string {
		out := "{\n"
		for _, x := range append([]string{"a", "b", "c", "d", "e"}, more...) {
			out += "\"" + x + "\": \"" + x + "\",\n"
		}
		return out + "}\n"
	}
	kept := "@router.post('/a')\nasync def a(x: X, me=Depends(require_admin)):\n    return 1\n\n@router.get('/b')\nasync def b(me=Depends(require_admin)):\n    return 1\n\n"
	for i := 0; i < 11; i++ {
		kept += fmt.Sprintf("@router.post('/k%d')\nasync def k%d(x: X, me=Depends(require_admin)):\n    return 1\n\n", i, i)
	}
	for _, c := range []struct {
		name  string
		after files
		want  []string // title | detail
	}{
		{"a text that one of four languages lacks", files{"i18n/en.json": said("f"), "i18n/fr.json": said("f"), "i18n/de.json": said("f")}, []string{
			"i18n/de.json:7 1 new text in de, en and fr, and not in ga | Such as `f`. The languages had the same texts until this change."}},
		{"two in one file", files{"shop.py": open("wipe", "drop")}, []string{
			"shop.py:2 2 ways in here do not ask who is calling | They are wipe and drop. 13 of the 15 ways into this app do, with Depends(require_admin)."}},
		{"in four files", files{"a1.py": open("one"), "a2.py": open("two"), "a3.py": open("three"), "a4.py": open("four")}, []string{
			"a1.py:2 4 ways in do not ask who is calling | They are a1.py:2, a2.py:2, a3.py:2 and a4.py:2. 13 of the 17 ways into this app do, with Depends(require_admin)."}},
		{"not finished, three times over", files{"src/a.ts": "// In a real app this would charge the card.\nexport const a = 1;\n// Simulate an API call\n// Simulate a network error\n", "src/index.ts": "import { a } from './a';\n// Simulate an API call\nconsole.log(a);\n"}, []string{
			"src/a.ts:1 Says itself that it is not finished: `// In a real app this would charge the card.` | There are 2 more like it in this file."}},
		{"answers nobody looked at", files{"src/index.ts": "const a = await fetch('/a');\nshow(await a.json());\nconst b = await fetch('/b');\nshow(await b.json());\n"}, []string{
			"src/index.ts:1 Reads the answer without looking whether the request worked | fetch does not fail on a 404 or a 500, so an error page is read as if it were the data. There is 1 more like it in this file."}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, at := repo(t, files{"api.py": kept, "package.json": "{}", "i18n/en.json": said(), "i18n/ga.json": said(), "i18n/fr.json": said(), "i18n/de.json": said()}, c.after)
			rep, err := Look(r, at[0], at[1], "")
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, f := range rep.Findings {
				got = append(got, fmt.Sprintf("%s:%d %s | %s", f.File, f.Line, f.Title, f.Detail))
			}
			if strings.Join(got, "\n") != strings.Join(c.want, "\n") {
				t.Errorf("said\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(c.want, "\n  "))
			}
		})
	}
}

func TestBlank(t *testing.T) {
	for _, c := range []struct{ path, text, code, bones string }{
		{"a.ts", "a('x // y'); // z", "a('x // y');     ", "a('      ');     "},
		{"a.ts", "a(`x ${b('y')} z`) /* c */", "a(`x ${b('y')} z`)        ", "a(`  ${b(' ')}  `)        "},
		{"a.ts", "const r = /['\"`]/.test(s) // q", "const r = /['\"`]/.test(s)     ", "const r = /     /.test(s)     "},
		{"a.ts", "x = a / b / c;", "x = a / b / c;", "x = a / b / c;"},
		{"a.svelte", "<p>don't {x}</p><!-- y -->", "<p>don't {x}</p>          ", "<p>don't {x}</p>          "},
		{"a.py", "s = \"\"\"a # b\"\"\" # c", "s = \"\"\"a # b\"\"\"    ", "s = \"\"\"     \"\"\"    "},
		{"a.go", "s := `a\\` // b", "s := `a\\`     ", "s := `  `     "},
		{"a.ts", "u = 'http://x'; v = http://x", "u = 'http://x'; v = http://x", "u = '        '; v = http://x"},
	} {
		if code, bones := blank(c.path, c.text); code != c.code || bones != c.bones {
			t.Errorf("%s %q\ncode  %q\nwant  %q\nbones %q\nwant  %q", c.path, c.text, code, c.code, bones, c.bones)
		}
	}
}

func TestFunctions(t *testing.T) {
	for _, c := range []struct{ path, text, want string }{
		{"a.ts", "export async function one(a: string): Promise<void> {\n  if (a) { b(); }\n}\nconst two = (x) => x + 1;\nexport const three = async ({ a, b }: P): Promise<X> => {\n  return a;\n};\nlet four = function () { return '}'; };\nconst five = 5;\n", "one:1:async two:4 three:5:async four:8"},
		{"a.go", "package a\n\nfunc (x T) One() int { return 1 }\n\nfunc Two(a struct{}) {\n}\n", "One:3 Two:5"},
		{"a.py", "class A:\n    async def one(self,\n            x):\n        return 1\n\n    def two(self):\n        return 2\n", "one:2:async two:6"},
	} {
		var got []string
		for _, f := range functions(c.path, c.text) {
			s := fmt.Sprintf("%s:%d", f.name, f.line)
			if f.async {
				s += ":async"
			}
			got = append(got, s)
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("%s: got %q, want %q", c.path, strings.Join(got, " "), c.want)
		}
	}
}
