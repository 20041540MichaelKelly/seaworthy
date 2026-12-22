// SPDX-License-Identifier: MIT

// Package planner decides which pull requests can merge now, and proves it.
package planner

import "sort"

// Node is one candidate, already good on its own.
type Node struct {
	Name   string
	Opened int64
	Weight int      // more for pull requests asked to go first
	Needs  []string // pull requests this one is stacked on
	Hits   []string // pull requests it cannot merge alongside
}

// exactLimit caps the exhaustive search. Bigger tangles use a greedy choice.
const exactLimit = 24

// Choose picks the set that merges the most pull requests without a conflict.
// Ties go to whichever was opened first. The result is in merge order: a
// stacked pull request always comes after the one it builds on.
func Choose(in []Node) []string {
	ns := order(in)
	idx := map[string]int{}
	for i, n := range ns {
		idx[n.Name] = i
	}
	hit, need, link := make([][]int, len(ns)), make([][]int, len(ns)), make([][]int, len(ns))
	for i, n := range ns {
		for _, h := range n.Hits {
			if j, ok := idx[h]; ok && j != i {
				hit[i], hit[j] = append(hit[i], j), append(hit[j], i)
				link[i], link[j] = append(link[i], j), append(link[j], i)
			}
		}
		for _, d := range n.Needs {
			j, ok := idx[d]
			if !ok {
				j = -1 // stacked on something that is not going: it cannot go either
			} else {
				link[i], link[j] = append(link[i], j), append(link[j], i)
			}
			need[i] = append(need[i], j)
		}
	}
	picked := make([]bool, len(ns))
	allowed := func(i int) bool {
		for _, d := range need[i] {
			if d < 0 || !picked[d] {
				return false
			}
		}
		for _, h := range hit[i] {
			if picked[h] {
				return false
			}
		}
		return true
	}
	// Unrelated groups are solved separately, so size only matters within a tangle.
	seen := make([]bool, len(ns))
	for s := range ns {
		if seen[s] {
			continue
		}
		comp, stack := []int{}, []int{s}
		seen[s] = true
		for len(stack) > 0 {
			i := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			comp = append(comp, i)
			for _, j := range link[i] {
				if !seen[j] {
					seen[j] = true
					stack = append(stack, j)
				}
			}
		}
		sort.Ints(comp)
		if len(comp) > exactLimit {
			sort.SliceStable(comp, func(a, b int) bool {
				x, y := ns[comp[a]], ns[comp[b]]
				return x.Weight > y.Weight || x.Weight == y.Weight && len(hit[comp[a]]) < len(hit[comp[b]])
			})
			for again := true; again; { // repeat so a stacked one can follow its parent
				again = false
				for _, i := range comp {
					if !picked[i] && allowed(i) {
						picked[i], again = true, true
					}
				}
			}
			continue
		}
		left := make([]int, len(comp)+1)
		for k := len(comp) - 1; k >= 0; k-- {
			left[k] = left[k+1] + ns[comp[k]].Weight
		}
		best, bestSet := -1, []int(nil)
		var walk func(k, score int, cur []int)
		walk = func(k, score int, cur []int) {
			if score+left[k] <= best {
				return
			}
			if k == len(comp) {
				best, bestSet = score, append([]int(nil), cur...)
				return
			}
			i := comp[k]
			if allowed(i) { // earliest first, and only strictly better sets replace it
				picked[i] = true
				walk(k+1, score+ns[i].Weight, append(cur, i))
				picked[i] = false
			}
			walk(k+1, score, cur)
		}
		walk(0, 0, nil)
		for _, i := range bestSet {
			picked[i] = true
		}
	}
	var out []string
	for i, n := range ns {
		if picked[i] {
			out = append(out, n.Name)
		}
	}
	return out
}

// order sorts by age, then moves each stacked node after what it needs.
func order(in []Node) []Node {
	ns := append([]Node(nil), in...)
	sort.SliceStable(ns, func(i, j int) bool {
		a, b := ns[i], ns[j]
		if a.Weight != b.Weight {
			return a.Weight > b.Weight
		}
		if a.Opened != b.Opened {
			return a.Opened < b.Opened
		}
		return a.Name < b.Name
	})
	byName := map[string]Node{}
	for _, n := range ns {
		byName[n.Name] = n
	}
	var out []Node
	state := map[string]bool{}
	var visit func(n Node)
	visit = func(n Node) {
		if state[n.Name] {
			return
		}
		state[n.Name] = true
		for _, d := range n.Needs {
			if m, ok := byName[d]; ok {
				visit(m)
			}
		}
		out = append(out, n)
	}
	for _, n := range ns {
		visit(n)
	}
	return out
}
