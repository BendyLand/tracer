package main

import (
	"fmt"
	"path"
	"sort"
	"strings"
	"unicode/utf8"
)

// ---------------------------------------------------------------- text layout
//
// Everything to the right of the graph lanes is laid out as a small block per
// file instead of one long line:
//
//   src/visuals/window/window.odin  · 8 defs · needs 4 · used by 3
//     types   Window
//     fns     sync_window_dimensions, begin_frame, end_frame, create,
//             show, step_startup_resize, +2 more
//     uses    ../layer/renderer.odin  renderer_begin_frame, renderer_flush
//             utils.odin              compute_initial_size, ctrl_held
//
// Lines are wrapped to the space left next to the lanes so the terminal never
// has to wrap them itself.

type item struct{ plain, text string }

func vlen(s string) int { return utf8.RuneCountInString(s) }

func padRight(text string, plainLen, w int) string {
	if plainLen >= w {
		return text
	}
	return text + strings.Repeat(" ", w-plainLen)
}

// wrapItems flows comma separated items into lines of at most width visible
// characters. With maxLines > 0 the overflow is summarised as "+N more".
func wrapItems(items []item, width, maxLines int, s style) []string {
	if width < 12 {
		width = 12
	}
	var lines []string
	var b strings.Builder
	n := 0
	for i := 0; i < len(items); i++ {
		it := items[i]
		sep := 0
		if n > 0 {
			sep = 2
		}
		last := maxLines > 0 && len(lines) == maxLines-1
		reserve := 0
		if last && i < len(items)-1 {
			reserve = len(fmt.Sprintf(", +%d more", len(items)-i))
		}
		if n > 0 && n+sep+vlen(it.plain)+reserve+1 > width { // +1: room for the trailing comma
			if last {
				more := fmt.Sprintf("+%d more", len(items)-i)
				if n+2+len(more) > width { // doesn't fit next to a long name: own line
					return append(lines, b.String()+s.dim(","), s.dim(more))
				}
				b.WriteString(s.dim(", " + more))
				return append(lines, b.String())
			}
			lines = append(lines, b.String()+s.dim(","))
			b.Reset()
			n = 0
			i--
			continue
		}
		if sep > 0 {
			b.WriteString(s.dim(", "))
		}
		b.WriteString(it.text)
		n += sep + vlen(it.plain)
	}
	if n > 0 {
		lines = append(lines, b.String())
	}
	return lines
}

type blockFmt struct {
	style
	maxLines int // per symbol list, 0 = unlimited
	maxSyms  int // hard cap per list, 0 = unlimited
}

const labelW = 8

var kindOrder = []string{"type", "fn", "var", "macro"}
var kindLabel = map[string]string{"type": "types", "fn": "fns", "var": "values", "macro": "macros"}

func (bf blockFmt) symItems(f *File, names []string, amb map[string]bool) []item {
	var out []item
	for i, n := range names {
		if bf.maxSyms > 0 && i == bf.maxSyms {
			more := fmt.Sprintf("+%d more", len(names)-i)
			out = append(out, item{more, bf.dim(more)})
			break
		}
		it := item{n, bf.sym(f, n)}
		if amb[n] {
			it.plain += "?"
			it.text += bf.dim("?")
		}
		out = append(out, it)
	}
	return out
}

// labeled renders `label   line1` + continuation lines indented under it.
func (bf blockFmt) labeled(label string, lines []string) []string {
	var out []string
	for i, l := range lines {
		lab := strings.Repeat(" ", labelW)
		if i == 0 {
			lab = padRight(bf.dim(label), len(label), labelW)
		}
		out = append(out, lab+l)
	}
	return out
}

// displayPath shows `to` relative to the directory of `from` when that is
// shorter and not too deep, otherwise the project-relative path.
func displayPath(from, to string) string {
	fd := path.Dir(from)
	if path.Dir(to) == fd {
		return path.Base(to)
	}
	up := 0
	d := fd
	for d != "." && d != "/" && !strings.HasPrefix(to, d+"/") {
		d = path.Dir(d)
		up++
	}
	if up > 1 {
		return to
	}
	rest := to
	if d != "." && d != "/" {
		rest = strings.TrimPrefix(to, d+"/")
	}
	rel := strings.Repeat("../", up) + rest
	if len(rel) < len(to) {
		return rel
	}
	return to
}

type depLine struct {
	path  item
	items []item
}

// table renders `path  symbols` rows with an aligned symbol column. Paths that
// don't fit the column get a line to themselves.
func (bf blockFmt) table(label string, rows []depLine, avail int) []string {
	if len(rows) == 0 {
		return nil
	}
	inner := avail - labelW
	pw := 0
	for _, r := range rows {
		if l := vlen(r.path.plain); l > pw {
			pw = l
		}
	}
	if limit := inner * 2 / 5; pw > limit {
		pw = limit
	}
	if pw < 12 {
		pw = 12
	}
	var lines []string
	for _, r := range rows {
		symW := inner - pw - 2
		var syms []string
		if len(r.items) > 0 {
			syms = wrapItems(r.items, symW, bf.maxLines, bf.style)
		}
		indent := strings.Repeat(" ", pw+2)
		if vlen(r.path.plain) > pw {
			lines = append(lines, r.path.text)
			for _, sl := range syms {
				lines = append(lines, indent+sl)
			}
			continue
		}
		first := padRight(r.path.text, vlen(r.path.plain), pw) + "  "
		if len(syms) == 0 {
			lines = append(lines, strings.TrimRight(first, " "))
			continue
		}
		lines = append(lines, first+syms[0])
		for _, sl := range syms[1:] {
			lines = append(lines, indent+sl)
		}
	}
	return bf.labeled(label, lines)
}

func (bf blockFmt) edgeRows(f *File, edges []*Edge, incoming bool, inCycle func(*File) bool) []depLine {
	var rows []depLine
	for _, e := range edges {
		other := e.To
		if incoming {
			other = e.From
		}
		dp := displayPath(f.Path, other.Path)
		pi := item{dp, dp}
		if inCycle != nil && inCycle(other) {
			pi = item{dp + " " + "↺", bf.red(dp + " " + bf.g('↺'))}
		}
		r := depLine{path: pi}
		if e.ImportOnly {
			r.items = []item{{"(import only)", bf.dim("(import only)")}}
		} else {
			r.items = bf.symItems(e.To, e.SymList(), e.Ambiguous)
		}
		rows = append(rows, r)
	}
	return rows
}

// header is the first line of a file block.
func (bf blockFmt) header(f *File, avail int, extra string) string {
	h := bf.bold(f.Path)
	parts := []string{}
	if n := len(f.Symbols); n == 1 {
		parts = append(parts, "1 def")
	} else if n > 1 {
		parts = append(parts, fmt.Sprintf("%d defs", n))
	}
	if n := len(f.Out); n > 0 {
		parts = append(parts, fmt.Sprintf("needs %d", n))
	}
	if n := len(f.In); n > 0 {
		parts = append(parts, fmt.Sprintf("used by %d", n))
	}
	if extra != "" {
		parts = append(parts, extra)
	}
	sum := ""
	if len(parts) > 0 {
		dot := bf.g('·')
		sum = "  " + dot + " " + strings.Join(parts, " "+dot+" ")
	}
	if vlen(f.Path)+vlen(sum) <= avail {
		h += bf.dim(sum)
	}
	return h
}

// details are the indented lines under the header.
func (bf blockFmt) details(f *File, avail int, out []*Edge, in []*Edge, inCycle func(*File) bool) []string {
	avail -= 2 // indent under the header
	var lines []string
	groups := map[string][]string{}
	for _, s := range fileSymbols(f) {
		groups[f.Symbols[s]] = append(groups[f.Symbols[s]], s)
	}
	var kinds []string
	kinds = append(kinds, kindOrder...)
	for k := range groups {
		if kindLabel[k] == "" {
			kinds = append(kinds, k)
		}
	}
	for _, k := range kinds {
		syms := groups[k]
		if len(syms) == 0 {
			continue
		}
		label := kindLabel[k]
		if label == "" {
			label = k
		}
		lines = append(lines, bf.labeled(label, wrapItems(bf.symItems(f, syms, nil), avail-labelW, bf.maxLines, bf.style))...)
	}
	lines = append(lines, bf.table("uses", bf.edgeRows(f, out, false, inCycle), avail)...)
	lines = append(lines, bf.table("used by", bf.edgeRows(f, in, true, inCycle), avail)...)
	for i := range lines {
		lines[i] = "  " + lines[i]
	}
	return lines
}

func sortedOut(f *File, less func(a, b *File) bool) []*Edge {
	out := make([]*Edge, 0, len(f.Out))
	for _, e := range f.Out {
		out = append(out, e)
	}
	sort.Slice(out, func(a, b int) bool { return less(out[a].To, out[b].To) })
	return out
}

func sortedIn(f *File) []*Edge {
	in := make([]*Edge, 0, len(f.In))
	for _, e := range f.In {
		in = append(in, e)
	}
	sort.Slice(in, func(a, b int) bool { return in[a].From.Path < in[b].From.Path })
	return in
}
