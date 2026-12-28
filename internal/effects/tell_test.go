// SPDX-License-Identifier: MIT

package effects

import (
	"reflect"
	"strings"
	"testing"
)

func TestDifferences(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want []Difference
	}{
		{`Spec{argnames: ('arg',), name: 'he_method1'}`, `Spec{argnames: ('cls', 'arg'), name: 'he_method1'}`, []Difference{{".argnames", "('arg',)", "('cls', 'arg')"}}},
		{`T{msgs: {'a': 'x, y: {z}', 'format': 'n'}}`, `T{msgs: {'a': 'x, y: {z}', 'too_large': 'Number too large.', 'format': 'n'}}`, []Difference{{At: ".msgs.too_large", Is: "'Number too large.'"}}},
		{`{id: 1, lines: [{cost: 100}, {cost: 7}]}`, `{id: 1, lines: [{cost: 100}, {cost: 8}]}`, []Difference{{".lines[1].cost", "7", "8"}}},
		{`{'a-b': 1, 'c': 2}`, `{'a-b': 2}`, []Difference{{"['a-b']", "1", "2"}, {At: ".c", Was: "2"}}},
		{`A{x: [1, 2]}`, `A{x: [1, 2, 3]}`, []Difference{{".x", "[1, 2]", "[1, 2, 3]"}}},
		// What lies past the end of a text that was cut is not known, and not guessed.
		{`A{x: 1, y: {'k': 'long te…`, `A{x: 2, y: {'k': 'long te…`, []Difference{{".x", "1", "2"}}},
		{`A{x: 1, y: 2, z…`, `A{x: 1, y: 2, w: 3, z…`, nil},
		// Not alike enough, so there is nothing to point at.
		{`A{x: 1}`, `B{x: 1}`, nil}, {`1`, `2`, nil}, {`raises E('a')`, `{'v': 2}`, nil},
	} {
		if got := Differences(c.a, c.b); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s\n%s\ngot  %+v\nwant %+v", c.a, c.b, got, c.want)
		}
	}
}

func TestArguments(t *testing.T) {
	big := `Pluck{nested: class ChildSchema, only: ('value',), dump_default: _Missing{}, load_default: _Missing{}}`
	for _, c := range []struct {
		given  string
		method bool
		want   string
	}{
		{"1, 'a'", false, "1, 'a'"},
		{big + ", {'value': 2}, 'child', None", true, "{'value': 2}, 'child', None"},
		{big + ", 2", false, "Pluck{…}, 2"},
		{"'" + strings.Repeat("x", 90) + "'", false, "'" + strings.Repeat("x", 38) + "…"},
		{"[1, 2], " + strings.Repeat("7, ", 40) + "7", false, "[1, 2], " + strings.Repeat("7, ", 17) + "…"},
		{big[:60] + "…", true, "Pluck{…}, …"},
		{"&Invoice{lines: [1, 2, 3], to: \"somebody with a long name\", paid: false}, 3", true, "3"},
		{"", false, ""}, {"{", false, "{…}, …"}, {"a: b), c", false, "a: b), c"},
	} {
		if got := Arguments(c.given, c.method, 60); got != c.want {
			t.Errorf("%s\ngot  %s\nwant %s", c.given, got, c.want)
		}
	}
}

// Whatever a project's own texts look like, reading them has to end.
func FuzzTell(f *testing.F) {
	f.Add("A{x: [1, 'b'], y: (2,)}", "A{x: [1, 'c'], y…")
	f.Fuzz(func(t *testing.T, a, b string) {
		Differences(a, b)
		Arguments(a, true, 40)
		if a == b && len(Differences(a, b)) > 0 {
			t.Error("a text differs from itself")
		}
	})
}
