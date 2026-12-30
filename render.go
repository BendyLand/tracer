package main

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
)

type style struct {
	color, ascii bool
}

func (s style) wrap(code, t string) string {
	if !s.color || t == "" {
		return t
	}
	return "\x1b[" + code + "m" + t + "\x1b[0m"
}
func (s style) bold(t string) string    { return s.wrap("1", t) }
func (s style) dim(t string) string     { return s.wrap("2", t) }
func (s style) red(t string) string     { return s.wrap("31", t) }
func (s style) green(t string) string   { return s.wrap("32", t) }
func (s style) yellow(t string) string  { return s.wrap("33", t) }
func (s style) cyan(t string) string    { return s.wrap("36", t) }
func (s style) magenta(t string) string { return s.wrap("35", t) }

var asciiGlyphs = map[rune]rune{
	'│': '|', '─': '-', '├': '|', '┤': '|', '┼': '+', '┬': '-', '┴': '-',
	'┐': '\\', '┌': '/', '┘': '/', '└': '\\', '●': '*', '◉': '@', '◆': '#',
	'→': '>', '↺': '!', '·': '-',
}

func (s style) g(r rune) string {
	if s.ascii {
		if a, ok := asciiGlyphs[r]; ok {
			return string(a)
		}
	}
	return string(r)
}

func (s style) sym(f *File, name string) string {
	switch f.Symbols[name] {
	case "type":
		return s.cyan(name)
	case "fn":
		return s.yellow(name)
	default:
		return s.magenta(name)
	}
}

func (s style) symList(f *File, names []string, max int, amb map[string]bool) string {
	var parts []string
	for i, n := range names {
		if max > 0 && i == max {
			parts = append(parts, s.dim(fmt.Sprintf("+%d", len(names)-max)))
			break
		}
		t := s.sym(f, n)
		if amb[n] {
			t += s.dim("?")
		}
		parts = append(parts, t)
	}
	return strings.Join(parts, ", ")
}

// symbols of a file in source order
func fileSymbols(f *File) []string {
	out := make([]string, 0, len(f.Symbols))
	for s := range f.Symbols {
		out = append(out, s)
	}
	sort.Slice(out, func(a, b int) bool {
		if f.SymLine[out[a]] != f.SymLine[out[b]] {
			return f.SymLine[out[a]] < f.SymLine[out[b]]
		}
		return out[a] < out[b]
	})
	return out
}

func ownersStr(owners map[string]bool) string {
	var l []string
	for o := range owners {
		if o == "" {
			o = "<top level>"
		}
		l = append(l, o)
	}
	sort.Strings(l)
	return strings.Join(l, ", ")
}

func RenderWhy(w io.Writer, p *Project, from, to *File, o RenderOpts) bool {
	s := o.style
	path := shortestPath(from, to)
	if path == nil {
		fmt.Fprintf(w, "%s does not depend on %s", from.Path, to.Path)
		if shortestPath(to, from) != nil {
			fmt.Fprintf(w, " (but %s depends on %s — try swapping)", to.Path, from.Path)
		}
		fmt.Fprintln(w)
		return false
	}
	for _, e := range path {
		fmt.Fprintf(w, "%s %s %s\n", s.bold(e.From.Path), s.dim(s.g('→')), s.bold(e.To.Path))
		if e.ImportOnly {
			fmt.Fprintf(w, "    %s\n", s.dim("(import only, no symbols matched)"))
		}
		for _, sym := range e.SymList() {
			kind := e.To.Symbols[sym]
			fmt.Fprintf(w, "    %-24s %s %s:%d  %s %s\n", s.sym(e.To, sym), s.dim(kind),
				e.To.Path, e.To.SymLine[sym], s.dim("used by"), ownersStr(e.Syms[sym]))
		}
	}
	return true
}

func shortestPath(from, to *File) []*Edge {
	prev := map[*File]*Edge{from: nil}
	queue := []*File{from}
	for len(queue) > 0 {
		f := queue[0]
		queue = queue[1:]
		if f == to {
			var out []*Edge
			for e := prev[to]; e != nil; e = prev[e.From] {
				out = append([]*Edge{e}, out...)
			}
			return out
		}
		keys := make([]string, 0, len(f.Out))
		for k := range f.Out {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			e := f.Out[k]
			if _, seen := prev[e.To]; !seen {
				prev[e.To] = e
				queue = append(queue, e.To)
			}
		}
	}
	return nil
}

func RenderJSON(w io.Writer, p *Project, g *Graph) error {
	type jEdge struct {
		To         string              `json:"to"`
		Symbols    map[string][]string `json:"symbols"`
		Ambiguous  []string            `json:"ambiguous,omitempty"`
		ImportOnly bool                `json:"import_only,omitempty"`
	}
	type jFile struct {
		Path     string            `json:"path"`
		Lang     string            `json:"lang"`
		Symbols  map[string]string `json:"symbols"`
		Defs     []Def             `json:"defs"`
		Requires []jEdge           `json:"requires"`
		Cycle    int               `json:"cycle,omitempty"`
	}
	var out []jFile
	for i, f := range p.Files {
		jf := jFile{Path: f.Path, Lang: f.Lang.Name, Symbols: f.Symbols, Defs: f.Defs, Requires: []jEdge{}}
		if u := g.unitOf[i]; len(g.Units[u]) > 1 {
			jf.Cycle = u + 1
		}
		for _, e := range f.Out {
			je := jEdge{To: e.To.Path, Symbols: map[string][]string{}, ImportOnly: e.ImportOnly}
			for sym, owners := range e.Syms {
				l := []string{}
				for o := range owners {
					l = append(l, o)
				}
				sort.Strings(l)
				je.Symbols[sym] = l
			}
			for a := range e.Ambiguous {
				je.Ambiguous = append(je.Ambiguous, a)
			}
			sort.Strings(je.Ambiguous)
			jf.Requires = append(jf.Requires, je)
		}
		sort.Slice(jf.Requires, func(a, b int) bool { return jf.Requires[a].To < jf.Requires[b].To })
		out = append(out, jf)
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(out)
}
