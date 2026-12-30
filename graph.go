package main

import "sort"

// Graph is the file graph condensed into strongly connected components
// ("units"). A unit with more than one file is a dependency cycle.
type Graph struct {
	Files  []*File
	idx    map[*File]int
	Units  [][]int // unit -> file indices
	unitOf []int
	Out    [][]int // condensation edges (unit -> units it depends on)
	In     [][]int
	Order  []int   // topological: dependents before dependencies
	Red    [][]int // transitively reduced Out
	pos    []int   // unit -> index in Order
}

func BuildGraph(p *Project) *Graph {
	g := &Graph{Files: p.Files, idx: map[*File]int{}}
	for i, f := range p.Files {
		g.idx[f] = i
	}
	n := len(g.Files)
	adj := make([][]int, n)
	for i, f := range g.Files {
		for _, e := range f.Out {
			adj[i] = append(adj[i], g.idx[e.To])
		}
		sort.Ints(adj[i])
	}

	// Tarjan's SCC (iterative to survive deep graphs)
	index, low := make([]int, n), make([]int, n)
	onStack := make([]bool, n)
	for i := range index {
		index[i] = -1
	}
	g.unitOf = make([]int, n)
	var stack []int
	counter := 0
	type frame struct{ v, i int }
	for s := 0; s < n; s++ {
		if index[s] >= 0 {
			continue
		}
		call := []frame{{s, 0}}
		index[s], low[s] = counter, counter
		counter++
		stack = append(stack, s)
		onStack[s] = true
		for len(call) > 0 {
			fr := &call[len(call)-1]
			v := fr.v
			if fr.i < len(adj[v]) {
				w := adj[v][fr.i]
				fr.i++
				if index[w] < 0 {
					index[w], low[w] = counter, counter
					counter++
					stack = append(stack, w)
					onStack[w] = true
					call = append(call, frame{w, 0})
				} else if onStack[w] && index[w] < low[v] {
					low[v] = index[w]
				}
				continue
			}
			if low[v] == index[v] {
				var comp []int
				for {
					w := stack[len(stack)-1]
					stack = stack[:len(stack)-1]
					onStack[w] = false
					g.unitOf[w] = len(g.Units)
					comp = append(comp, w)
					if w == v {
						break
					}
				}
				sort.Slice(comp, func(a, b int) bool { return g.Files[comp[a]].Path < g.Files[comp[b]].Path })
				g.Units = append(g.Units, comp)
			}
			call = call[:len(call)-1]
			if len(call) > 0 {
				u := call[len(call)-1].v
				if low[v] < low[u] {
					low[u] = low[v]
				}
			}
		}
	}

	nu := len(g.Units)
	g.Out, g.In = make([][]int, nu), make([][]int, nu)
	for u, members := range g.Units {
		seen := map[int]bool{}
		for _, fi := range members {
			for _, w := range adj[fi] {
				if t := g.unitOf[w]; t != u && !seen[t] {
					seen[t] = true
					g.Out[u] = append(g.Out[u], t)
					g.In[t] = append(g.In[t], u)
				}
			}
		}
	}
	unitName := func(u int) string { return g.Files[g.Units[u][0]].Path }

	// DFS reverse postorder from roots keeps chains close together.
	visited := make([]bool, nu)
	var post []int
	var dfs func(u int)
	dfs = func(u int) {
		visited[u] = true
		kids := append([]int(nil), g.Out[u]...)
		sort.Slice(kids, func(a, b int) bool { return unitName(kids[a]) > unitName(kids[b]) })
		for _, v := range kids {
			if !visited[v] {
				dfs(v)
			}
		}
		post = append(post, u)
	}
	roots := make([]int, 0)
	for u := 0; u < nu; u++ {
		if len(g.In[u]) == 0 {
			roots = append(roots, u)
		}
	}
	sort.Slice(roots, func(a, b int) bool { return unitName(roots[a]) > unitName(roots[b]) })
	for _, r := range roots {
		if !visited[r] {
			dfs(r)
		}
	}
	for u := 0; u < nu; u++ { // unreachable (shouldn't happen in a DAG) safety
		if !visited[u] {
			dfs(u)
		}
	}
	g.Order = make([]int, nu)
	g.pos = make([]int, nu)
	for i := range post {
		u := post[len(post)-1-i]
		g.Order[i] = u
		g.pos[u] = i
	}

	// Transitive reduction: drop u->v when v is reachable through another child.
	words := (nu + 63) / 64
	reach := make([][]uint64, nu)
	for i := nu - 1; i >= 0; i-- { // dependencies first
		u := g.Order[i]
		r := make([]uint64, words)
		for _, v := range g.Out[u] {
			r[v/64] |= 1 << (v % 64)
			for k, w := range reach[v] {
				r[k] |= w
			}
		}
		reach[u] = r
	}
	g.Red = make([][]int, nu)
	for u := 0; u < nu; u++ {
		for _, v := range g.Out[u] {
			redundant := false
			for _, w := range g.Out[u] {
				if w != v && reach[w][v/64]&(1<<(v%64)) != 0 {
					redundant = true
					break
				}
			}
			if !redundant {
				g.Red[u] = append(g.Red[u], v)
			}
		}
		sort.Slice(g.Red[u], func(a, b int) bool { return g.pos[g.Red[u][a]] < g.pos[g.Red[u][b]] })
	}
	return g
}

func (g *Graph) isolated(u int) bool {
	return len(g.Units[u]) == 1 && len(g.Out[u]) == 0 && len(g.In[u]) == 0
}
