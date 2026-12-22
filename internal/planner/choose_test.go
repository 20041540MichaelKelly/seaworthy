// SPDX-License-Identifier: MIT

package planner

import (
	"fmt"
	"math/bits"
	"math/rand"
	"reflect"
	"testing"
)

func node(name string, at int64, hits ...string) Node {
	return Node{Name: name, Opened: at, Weight: 1, Hits: hits}
}

func TestChoose(t *testing.T) {
	for _, c := range []struct {
		name string
		in   []Node
		want []string
	}{
		{"tie goes to the first opened", []Node{node("b", 2, "a"), node("a", 1)}, []string{"a"}},
		{"one gives way to two", []Node{node("hub", 1, "x", "y"), node("x", 2), node("y", 3)}, []string{"x", "y"}},
		{"asked to go first", []Node{{Name: "hub", Opened: 3, Weight: 1000, Hits: []string{"x", "y"}}, node("x", 1), node("y", 2)}, []string{"hub"}},
		{"stacked after its parent, whatever its age", []Node{{Name: "child", Opened: 1, Weight: 1, Needs: []string{"parent"}}, node("parent", 2)}, []string{"parent", "child"}},
		{"parent not going", []Node{{Name: "child", Opened: 1, Weight: 1, Needs: []string{"gone"}}, node("other", 2)}, []string{"other"}},
		{"nothing", nil, nil},
	} {
		if got := Choose(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

// Every random case is compared with trying all subsets.
func TestChooseIsOptimal(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	for round := 0; round < 600; round++ {
		n := 1 + r.Intn(10)
		ns := make([]Node, n)
		hit, need := make([]int, n), make([]int, n)
		for i := range ns {
			ns[i] = node(fmt.Sprint("n", i), int64(r.Intn(4)))
			for j := 0; j < i; j++ {
				switch r.Intn(6) {
				case 0, 1:
					ns[i].Hits = append(ns[i].Hits, ns[j].Name)
					hit[i] |= 1 << j
				case 2:
					ns[i].Needs = append(ns[i].Needs, ns[j].Name)
					need[i] |= 1 << j
				}
			}
		}
		best := 0
		for set := 0; set < 1<<n; set++ {
			ok := true
			for i := 0; i < n && ok; i++ {
				ok = set>>i&1 == 0 || set&hit[i] == 0 && set&need[i] == need[i]
			}
			if ok {
				best = max(best, bits.OnesCount(uint(set)))
			}
		}
		got, set := Choose(ns), 0
		for _, name := range got {
			var i int
			fmt.Sscanf(name, "n%d", &i)
			if set&need[i] != need[i] {
				t.Fatalf("round %d: %s placed before what it needs: %v", round, name, got)
			}
			set |= 1 << i
		}
		for i := range ns {
			if set>>i&1 == 1 && set&hit[i] != 0 {
				t.Fatalf("round %d: chose a conflicting pair: %v", round, got)
			}
		}
		if len(got) != best {
			t.Fatalf("round %d: chose %d, best is %d", round, len(got), best)
		}
	}
}

func TestChooseLargeTangleStaysValid(t *testing.T) {
	var ns []Node
	for i := 0; i < 60; i++ {
		n := node(fmt.Sprint("n", i), int64(i))
		if i > 0 {
			n.Hits = []string{fmt.Sprint("n", i-1)}
		}
		ns = append(ns, n)
	}
	got, in := Choose(ns), map[string]bool{}
	for _, g := range got {
		in[g] = true
	}
	for i := 1; i < 60; i++ {
		if in[fmt.Sprint("n", i)] && in[fmt.Sprint("n", i-1)] {
			t.Fatal("neighbours both chosen")
		}
	}
	if len(got) < 20 {
		t.Fatalf("only %d chosen", len(got))
	}
}
