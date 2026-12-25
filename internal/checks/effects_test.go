// SPDX-License-Identifier: MIT

package checks

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/20041540MichaelKelly/seaworthy/internal/model"
	"github.com/20041540MichaelKelly/seaworthy/internal/policy"
)

// A small shop. invoice.js is never edited by the changes below that move it.
var shop = map[string]string{
	"package.json": `{"type":"module","scripts":{"test":"node --test"}}`,
	"src/price.js": `const RATE = 1;
/** What an ad costs. */
export function price(cpm, live) {
  if (cpm <= 0) return 0;
  return Math.round(cpm * RATE);
}
export const half = (cpm) => price(cpm, false) / 2;
`,
	"src/invoice.js": `import { price } from './price.js';
import { randomUUID } from 'node:crypto';
export class Invoice {
  lines = [];
  add(cpm) { this.lines.push(cpm); }
  total() { return this.lines.reduce((n, c) => n + price(c, false), 0); }
}
export const store = {
  async load(id) { return { id, cost: price(100, false) }; },
  stamp() { return { id: randomUUID(), cost: price(1, false) }; },
};
export function never(cpm) { return price(cpm, true); }
let calls = 0;
export function counter() { return ++calls + price(1, false) * 0; }
`,
	"src/price.test.js": `import test from 'node:test';
import { price, half } from './price.js';
test('price', () => { price(200, false); price(100, true); half(10); });
`,
	"src/invoice.test.js": `import test from 'node:test';
import { Invoice, store, counter } from './invoice.js';
test('invoice', async () => { const i = new Invoice(); i.add(40); i.total(); await store.load('a'); store.stamp(); counter(); counter(); });
`,
	"src/far.js":      "export const far = () => 1;\n",
	"src/far.test.js": "import './far.js';\nimport fs from 'node:fs';\nif (process.env.SW_FAR) fs.writeFileSync(process.env.SW_FAR, '');\n",
}

func look(t *testing.T, base, change map[string]string, edit ...func(*Context)) model.Check {
	t.Helper()
	if out, err := exec.Command("node", "-p", "typeof process.getBuiltinModule").Output(); err != nil || strings.TrimSpace(string(out)) != "function" {
		t.Skip("needs Node 22.3 or later")
	}
	r, sha := history(t, base, change)
	pol := policy.Default()
	pol.Detect(func(f string) ([]byte, bool) { return r.Show(sha[0], f) })
	c := Context{Repo: r, Base: sha[0], Head: sha[1], Policy: pol, Now: time.Now()}
	for _, e := range edit {
		e(&c)
	}
	x, err := Effects(c)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func text(c model.Check) string {
	s := string(c.Status) + " " + c.Summary
	for _, f := range c.Findings {
		s += "\n" + f.Title + "\n" + f.Detail
	}
	return s + "\n" + strings.Join(c.Blind, "\n")
}

func TestEffectsReachPastTheEdit(t *testing.T) {
	far := filepath.Join(t.TempDir(), "far")
	t.Setenv("SW_FAR", far)
	c := look(t, shop, map[string]string{"src/price.js": strings.Replace(shop["src/price.js"], "RATE = 1", "RATE = 2", 1)})
	got := text(c)
	if c.Status != model.Warned || len(c.Findings) != 1 {
		t.Fatalf("%s", got)
	}
	for _, want := range []string{"Changing `RATE` also changes what 4 functions give", "Invoice.total() gave 40 and now gives 80", "half(1) gave 0.5 and now gives 1", "store.load", "never in src/invoice.js: it uses what changed, and no test reaches it"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
	for _, not := range []string{"stamp", "counter"} { // these vary on their own
		if strings.Contains(got, not) {
			t.Errorf("blames the change for %s:\n%s", not, got)
		}
	}
	if _, err := os.Stat(far); err == nil {
		t.Error("ran a test that cannot notice the change")
	}
}

func TestEffectsStayQuietWhenNothingMoves(t *testing.T) {
	p := shop["src/price.js"]
	for name, change := range map[string]map[string]string{
		"tidied":              {"src/price.js": strings.Replace(p, "if (cpm <= 0) return 0;\n  return Math.round(cpm * RATE);", "return cpm > 0 ? Math.round(RATE * cpm) : 0;", 1)},
		"comments and layout": {"src/price.js": strings.Replace(strings.ReplaceAll(p, "  ", "    "), "What an ad costs", "The cost", 1)},
		"renamed": {"src/price.js": strings.ReplaceAll(p, "price(", "cost("), "src/invoice.js": strings.NewReplacer("price(", "cost(", "{ price }", "{ cost }").Replace(shop["src/invoice.js"]),
			"src/price.test.js": strings.NewReplacer("price(", "cost(", "{ price,", "{ cost,").Replace(shop["src/price.test.js"])},
		"moved": {"src/price.js": "\x00", "src/money/price.js": p, "src/invoice.js": strings.Replace(shop["src/invoice.js"], "./price.js", "./money/price.js", 1),
			"src/price.test.js": strings.Replace(shop["src/price.test.js"], "./price.js", "./money/price.js", 1)},
		"only the function it edits": {"src/price.js": strings.Replace(p, "if (cpm <= 0) return 0;", "if (cpm <= 0) return 0;\n  if (live) return cpm * 9;", 1)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := look(t, shop, change)
			if name == "comments and layout" {
				if c.Status != model.Skipped || c.Summary != "edits only comments" {
					t.Error(text(c))
				}
				return
			}
			if c.Status != model.Pass || len(c.Findings) != 0 || !strings.Contains(c.Summary, "nothing else moved") {
				t.Errorf("%s", text(c))
			}
		})
	}
}

func TestEffectsAsksMoreThanTheTestsDid(t *testing.T) {
	// No test calls bill with live set. price's own test does, so bill is asked too.
	base := map[string]string{
		"package.json":  shop["package.json"],
		"src/a.js":      "export function price(cpm, live) { return cpm; }\nexport function bill(cpm, live) { return '$' + price(cpm, live); }\n",
		"src/a.test.js": "import test from 'node:test';\nimport { price, bill } from './a.js';\ntest('a', () => { bill(5, false); price(5, true); });\n",
	}
	c := look(t, base, map[string]string{"src/a.js": strings.Replace(base["src/a.js"], "{ return cpm; }", "{ return live ? cpm * 2 : cpm; }", 1)})
	if got := text(c); !strings.Contains(got, `bill(5, true) gave "$5" and now gives "$10"`) {
		t.Error(got)
	}
	// Something that touches the outside world is never called with inputs of our own.
	mark := filepath.Join(t.TempDir(), "touched")
	io := func(s string) string {
		return "import fs from 'node:fs';\nexport function price(cpm, live) { " + s + " }\nexport function bill(cpm, live) { if (live) fs.writeFileSync('" + mark + "', ''); return price(cpm, live); }\n"
	}
	base["src/a.js"] = io("return cpm;")
	c = look(t, base, map[string]string{"src/a.js": io("return live ? cpm * 2 : cpm;")})
	if _, err := os.Stat(mark); err == nil {
		t.Error("wrote to disk with inputs no test used")
	}
	if c.Status != model.Pass {
		t.Error(text(c))
	}
}

func TestEffectsSaysWhatItCannotFollow(t *testing.T) {
	quiet := map[string]string{"package.json": shop["package.json"], "src/a.js": "export const a = () => 1;\nexport const b = () => a();\n"}
	c := look(t, quiet, map[string]string{"src/a.js": "export const a = () => 2;\nexport const b = () => a();\n"})
	if c.Status != model.Unknown || !strings.Contains(c.Summary, "no test reaches") {
		t.Errorf("no tests: %s", text(c))
	}
	c = look(t, shop, map[string]string{"schema.prisma": "model A {}", "main.py": "x = 1", "README.md": "hello", "src/new.js": "export const n = 1;\n"})
	if c.Status != model.Skipped || len(c.Blind) != 2 {
		t.Errorf("other files: %s", text(c))
	}
	c = look(t, shop, map[string]string{"src/price.js": strings.Replace(shop["src/price.js"], "RATE = 1", "RATE = 2", 1)}, func(c *Context) {
		c.Policy.Verify, c.Policy.Results = []string{"true"}, nil
	})
	if c.Status != model.Unknown || !strings.Contains(c.Summary, "nothing could be watched") {
		t.Errorf("no recording: %s", text(c))
	}
}

func TestBorrowedPackagesLeadToThisCheckout(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	for _, d := range []string{from, to} {
		for p, s := range map[string]string{"package.json": "{}", "packages/shared/package.json": "{}", "packages/shared/v.txt": d} {
			if err := write(d, map[string][]byte{p: []byte(s)}); err != nil {
				t.Fatal(err)
			}
		}
	}
	write(from, map[string][]byte{"node_modules/dep/v.txt": []byte("dep"), "node_modules/.pnpm/x/v.txt": []byte("x"), "packages/shared/node_modules/own/v.txt": []byte("own")})
	os.MkdirAll(filepath.Join(from, "node_modules/@hub"), 0o755)
	os.Symlink("../../packages/shared", filepath.Join(from, "node_modules/@hub/shared"))
	os.Symlink(".pnpm/x", filepath.Join(from, "node_modules/x"))
	for i := 0; i < 2; i++ { // twice, as each merge of a plan borrows again
		if err := Prepare(to, filepath.Join(from, "node_modules"), &policy.Policy{Minutes: 1}); err != nil {
			t.Fatal(err)
		}
	}
	for p, want := range map[string]string{"node_modules/@hub/shared/v.txt": to, "node_modules/dep/v.txt": "dep", "node_modules/x/v.txt": "x", "packages/shared/node_modules/own/v.txt": "own"} {
		if b, err := os.ReadFile(filepath.Join(to, p)); string(b) != want {
			t.Errorf("%s: %q, want %q (%v)", p, b, want, err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(from, "node_modules/dep/v.txt")); string(b) != "dep" {
		t.Error("clearing up reached into the packages it borrowed")
	}
}

// The same shop in Go. invoice.go is never edited by the changes below.
var goShop = map[string]string{
	"go.mod": "module example.com/shop\n\ngo 1.21\n",
	"price/price.go": `package price

import "math"

const rate = 1.0

// Of is what an ad costs.
func Of(cpm float64, live bool) int {
	if cpm <= 0 {
		return 0
	}
	return int(math.Round(cpm * rate))
}

func Half(cpm float64) int { return Of(cpm, false) / 2 }
`,
	"price/price_test.go": `package price

import "testing"

func TestOf(t *testing.T) {
	Of(200, false)
	Of(100, true)
	Half(10)
}
`,
	"invoice/invoice.go": `package invoice

import "example.com/shop/price"

type Invoice struct{ lines []float64 }

func (i *Invoice) Add(cpm float64) { i.lines = append(i.lines, cpm) }

func (i *Invoice) Total() (n int) {
	for _, c := range i.lines {
		n += price.Of(c, false)
	}
	return
}

func Never(views float64) int { return price.Of(views, true) }
`,
	"invoice/invoice_test.go": `package invoice

import "testing"

func TestInvoice(t *testing.T) {
	var i Invoice
	i.Add(40)
	i.Total()
}
`,
	"far/far.go":      "package far\n\nfunc Far() int { return 1 }\n",
	"far/far_test.go": "package far\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestFar(t *testing.T) {\n\tif f := os.Getenv(\"SW_FAR\"); f != \"\" {\n\t\tos.WriteFile(f, nil, 0o644)\n\t}\n}\n",
}

func swap(file, old, now string) map[string]string {
	if !strings.Contains(goShop[file], old) {
		panic("no " + old)
	}
	return map[string]string{file: strings.Replace(goShop[file], old, now, 1)}
}

func TestEffectsInGoReachPastTheEdit(t *testing.T) {
	far := filepath.Join(t.TempDir(), "far")
	t.Setenv("SW_FAR", far)
	x := look(t, goShop, swap("price/price.go", "rate = 1.0", "rate = 2.0"))
	s := text(x)
	for _, want := range []string{"3 functions it does not edit answer differently", "Changing `rate`", "Half(10) gave 5 and now gives 10", "Invoice.Total(&Invoice{lines: [40]}) gave 40 and now gives 80", "Never in invoice/invoice.go: it uses what changed, and no test reaches it"} {
		if !strings.Contains(s, want) {
			t.Errorf("no %q in\n%s", want, s)
		}
	}
	if _, err := os.Stat(far); err == nil {
		t.Error("a test that cannot notice the change was run")
	}
}

func TestEffectsInGoStayQuiet(t *testing.T) {
	for name, change := range map[string]map[string]string{
		"written another way": swap("price/price.go", "if cpm <= 0 {", "if !(cpm > 0) {"),
		"only the comment":    swap("price/price.go", "is what an ad costs", "says what an ad costs"),
	} {
		x := look(t, goShop, change)
		if len(x.Findings) > 0 || x.Status == model.Unknown {
			t.Errorf("%s: %s", name, text(x))
		}
	}
}

func TestEffectsInGoWithNewTests(t *testing.T) {
	// The new test asks something the old one did not, of a function the change does not edit.
	c := swap("price/price.go", "cpm <= 0", "cpm <= 5")
	c["price/price_test.go"] = strings.Replace(goShop["price/price_test.go"], "Half(10)", "Half(4)", 1)
	if s := text(look(t, goShop, c)); !strings.Contains(s, "Half(4) gave 2 and now gives 0") {
		t.Errorf("the new test was not asked of the old code:\n%s", s)
	}
	// A new test that the old code cannot compile leaves the old tests to answer.
	c = swap("price/price.go", "rate = 1.0", "rate = 2.0")
	c["price/price.go"] += "\nfunc Third(cpm float64) int { return Of(cpm, false) / 3 }\n"
	c["price/price_test.go"] = strings.Replace(goShop["price/price_test.go"], "Half(10)", "Half(10)\n\tThird(9)", 1)
	if s := text(look(t, goShop, c)); !strings.Contains(s, "Half(10) gave 5 and now gives 10") {
		t.Errorf("nothing was compared:\n%s", s)
	}
}

func TestEffectsInGoAskMoreThanTheTestsDid(t *testing.T) {
	// No test asks Half about 200, but one asks Of, whose parameter has the same name.
	x := look(t, goShop, swap("price/price.go", "return int(math.Round(cpm * rate))", "if cpm > 150 {\n\t\treturn 150\n\t}\n\treturn int(math.Round(cpm * rate))"))
	if s := text(x); !strings.Contains(s, "Half(200) gave 100 and now gives 75") {
		t.Errorf("no extra question was asked:\n%s", s)
	}
}
