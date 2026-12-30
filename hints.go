package main

import (
	"fmt"
	"io"
	"sort"
	"strings"
)

// RenderHints prints restructuring suggestions derived purely from the
// two-tier (file + intra-file symbol) graph.
func RenderHints(w io.Writer, p *Project, g *Graph, o RenderOpts) {
	s := o.style
	users := map[*File]map[string][]*File{} // file -> symbol -> files using it
	for _, f := range p.Files {
		for _, e := range f.Out {
			if users[e.To] == nil {
				users[e.To] = map[string][]*File{}
			}
			for sym := range e.Syms {
				users[e.To][sym] = append(users[e.To][sym], f)
			}
		}
	}
	internalUsers := func(f *File, sym string) []string {
		var out []string
		for owner, refs := range f.Local {
			if owner != sym && refs[sym] {
				out = append(out, owner)
			}
		}
		sort.Strings(out)
		return out
	}
	localDeps := func(f *File, sym string) []string {
		var out []string
		for d := range f.Local[sym] {
			out = append(out, d)
		}
		sort.Strings(out)
		return out
	}
	any := false
	section := func(t string) {
		fmt.Fprintf(w, "\n%s\n", s.bold(t))
		any = true
	}

	// 1. cycles and the cheapest cuts
	var cycles [][]int
	for _, u := range g.Order {
		if len(g.Units[u]) > 1 {
			cycles = append(cycles, g.Units[u])
		}
	}
	if len(cycles) > 0 {
		section(fmt.Sprintf("Dependency cycles (%d)", len(cycles)))
	}
	for _, members := range cycles {
		inUnit := map[*File]bool{}
		var names []string
		for _, m := range members {
			inUnit[g.Files[m]] = true
			names = append(names, g.Files[m].Path)
		}
		fmt.Fprintf(w, "  %s %s\n", s.red(s.g('↺')), strings.Join(names, " ↔ "))
		var edges []*Edge
		for _, m := range members {
			for _, e := range g.Files[m].Out {
				if inUnit[e.To] && !e.ImportOnly {
					edges = append(edges, e)
				}
			}
		}
		sort.Slice(edges, func(a, b int) bool {
			if len(edges[a].Syms) != len(edges[b].Syms) {
				return len(edges[a].Syms) < len(edges[b].Syms)
			}
			return edges[a].From.Path+edges[a].To.Path < edges[b].From.Path+edges[b].To.Path
		})
		shown := 0
		for _, e := range edges {
			if shown == 3 || len(e.Syms) > 3 {
				break
			}
			shown++
			syms := e.SymList()
			effect := "not enough alone: another path still links them"
			if !reachableWithout(e.From, e.To, inUnit, e) {
				effect = "breaks the cycle"
				if len(members) > 2 {
					effect = "breaks this link of the cycle"
				}
			}
			fmt.Fprintf(w, "    cut %s %s %s via [%s] — %s\n", e.From.Path, s.g('→'), e.To.Path, s.symList(e.To, syms, 0, nil), effect)
			var tangled, otherUsers []string
			for _, sym := range syms {
				if d := localDeps(e.To, sym); len(d) > 0 {
					tangled = append(tangled, fmt.Sprintf("%s needs %s", sym, strings.Join(d, ", ")))
				}
				if len(internalUsers(e.To, sym)) > 0 || len(users[e.To][sym]) > 1 {
					otherUsers = append(otherUsers, sym)
				}
			}
			switch {
			case len(tangled) > 0:
				fmt.Fprintf(w, "      %s move together with local deps (%s)\n", s.dim("·"), strings.Join(tangled, "; "))
			case len(otherUsers) > 0:
				fmt.Fprintf(w, "      %s extract %s from %s into a new leaf file (also used elsewhere)\n", s.dim("·"), strings.Join(syms, ", "), e.To.Path)
			default:
				fmt.Fprintf(w, "      %s move %s: %s %s %s (its only user)\n", s.dim("·"), strings.Join(syms, ", "), e.To.Path, s.g('→'), e.From.Path)
			}
		}
		if shown == 0 {
			fmt.Fprintf(w, "    %s\n", s.dim("no cheap cut: every edge in this cycle carries > 3 symbols"))
		}
	}

	// 2. misplaced symbols: external gravity > internal gravity
	type mis struct {
		f    *File
		sym  string
		uses []*File
	}
	var miss []mis
	for _, f := range p.Files {
		if len(f.Symbols) < 2 {
			continue
		}
		for sym := range f.Symbols {
			u := users[f][sym]
			if len(u) == 0 || len(internalUsers(f, sym)) > 0 || len(localDeps(f, sym)) > 0 {
				continue
			}
			// only a stowaway if the file also serves other symbols to the outside
			servesOthers := false
			for other, us := range users[f] {
				if other != sym && len(us) > 0 {
					servesOthers = true
				}
			}
			if !servesOthers {
				continue
			}
			// only interesting when the user is in a different directory or is the sole user
			miss = append(miss, mis{f, sym, u})
		}
	}
	sort.Slice(miss, func(a, b int) bool {
		if len(miss[a].uses) != len(miss[b].uses) {
			return len(miss[a].uses) > len(miss[b].uses)
		}
		return miss[a].f.Path+miss[a].sym < miss[b].f.Path+miss[b].sym
	})
	var single, shared []string
	for _, m := range miss {
		if len(m.uses) == 1 && onlyThing(m.uses[0], m.f, m.sym) {
			single = append(single, fmt.Sprintf("    move %s: %s %s %s  %s\n", s.sym(m.f, m.sym), m.f.Path, s.g('→'), m.uses[0].Path,
				s.dim("(nothing in its file uses it; it is the only thing that file needs from here)")))
		} else if len(m.uses) >= 2 && onlyThingForAll(m.uses, m.f, m.sym) {
			var names []string
			for _, u := range m.uses {
				names = append(names, u.Path)
			}
			shared = append(shared, fmt.Sprintf("    extract %s from %s  %s %s\n", s.sym(m.f, m.sym), m.f.Path,
				s.dim(fmt.Sprintf("(%d files import it only for this:", len(m.uses))), strings.Join(names, ", ")+s.dim(")")))
		}
	}
	if len(single)+len(shared) > 0 {
		section("Misplaced symbols (external gravity > internal gravity)")
		for _, l := range append(shared, single...) {
			fmt.Fprint(w, l)
		}
	}

	// 3. files that are really several disjoint islands
	var splits []string
	for _, f := range p.Files {
		if len(f.Symbols) < 4 {
			continue
		}
		parent := map[string]string{}
		var find func(string) string
		find = func(x string) string {
			if parent[x] != x {
				parent[x] = find(parent[x])
			}
			return parent[x]
		}
		for sym := range f.Symbols {
			parent[sym] = sym
		}
		for owner, refs := range f.Local {
			if _, ok := parent[owner]; !ok {
				continue
			}
			for r := range refs {
				parent[find(r)] = find(owner)
			}
		}
		comps := map[string][]string{}
		for sym := range f.Symbols {
			comps[find(sym)] = append(comps[find(sym)], sym)
		}
		var big [][]string
		for _, c := range comps {
			if len(c) >= 2 {
				sort.Slice(c, func(a, b int) bool { return f.SymLine[c[a]] < f.SymLine[c[b]] })
				big = append(big, c)
			}
		}
		if len(big) < 2 {
			continue
		}
		sort.Slice(big, func(a, b int) bool { return len(big[a]) > len(big[b]) })
		var b strings.Builder
		fmt.Fprintf(&b, "  %s splits into %d independent groups:\n", s.bold(f.Path), len(big))
		for i, c := range big {
			fmt.Fprintf(&b, "    %d) %s\n", i+1, s.symList(f, c, o.MaxSyms*2, nil))
		}
		splits = append(splits, b.String())
	}
	if len(splits) > 0 {
		section("Split candidates (no shared symbols between groups)")
		for _, sp := range splits {
			fmt.Fprint(w, sp)
		}
	}

	// 4. fan-in / fan-out extremes
	type deg struct {
		f       *File
		in, out int
	}
	var degs []deg
	for _, f := range p.Files {
		degs = append(degs, deg{f, len(f.In), len(f.Out)})
	}
	if len(degs) > 0 {
		sort.Slice(degs, func(a, b int) bool { return degs[a].in+degs[a].out > degs[b].in+degs[b].out })
		section("Most coupled files (required by / requires)")
		for i, d := range degs {
			if i == 5 || d.in+d.out == 0 {
				break
			}
			fmt.Fprintf(w, "  %4d / %-4d %s\n", d.in, d.out, d.f.Path)
		}
	}
	if !any {
		fmt.Fprintln(w, "no suggestions")
	}
}

// onlyThing reports whether sym is the only symbol user needs from f.
func onlyThing(user, f *File, sym string) bool {
	e := user.Out[f.Path]
	return e != nil && len(e.Syms) == 1 && e.Syms[sym] != nil
}

func onlyThingForAll(us []*File, f *File, sym string) bool {
	for _, u := range us {
		if !onlyThing(u, f, sym) {
			return false
		}
	}
	return true
}

// reachableWithout reports whether `to` is reachable from `from` inside the
// cycle without traversing edge `skip`.
func reachableWithout(from, to *File, in map[*File]bool, skip *Edge) bool {
	seen := map[*File]bool{from: true}
	queue := []*File{from}
	for len(queue) > 0 {
		f := queue[0]
		queue = queue[1:]
		if f == to {
			return true
		}
		for _, e := range f.Out {
			if e == skip || !in[e.To] || seen[e.To] || e.ImportOnly {
				continue
			}
			seen[e.To] = true
			queue = append(queue, e.To)
		}
	}
	return false
}
