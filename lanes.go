package main

import (
	"fmt"
	"io"
	"strings"
)

type RenderOpts struct {
	MaxSyms  int
	MaxLines int
	Hub      int
	OneLine  bool
	Width    int    // 0 = never wrap
	Narrow   string // auto | always | never
	style
}

func (o RenderOpts) fmt() blockFmt {
	return blockFmt{style: o.style, maxLines: o.MaxLines, maxSyms: o.MaxSyms}
}

// cells is one row of lane glyphs: a glyph per lane plus the glyph between it
// and the next lane (dropped in narrow mode).
type cells struct {
	glyph, sep []rune
	marker     int // index of the node marker, -1 if none
}

func plainCells(lanes []int) cells {
	c := cells{marker: -1}
	for _, u := range lanes {
		g := ' '
		if u >= 0 {
			g = '│'
		}
		c.glyph = append(c.glyph, g)
		c.sep = append(c.sep, ' ')
	}
	return c
}

func nodeCells(lanes []int, col int, marker rune) cells {
	c := plainCells(lanes)
	c.glyph[col] = marker
	c.marker = col
	return c
}

// branchCells draws the row under a node: its lane may continue straight down
// (cont), open new lanes (news) and/or join lanes that already lead to one of
// its dependencies (joins). Targets can be on either side of col.
func branchCells(after []int, col int, cont bool, joins, news []int) cells {
	lo, hi := col, col
	isJoin, isNew := map[int]bool{}, map[int]bool{}
	for _, t := range joins {
		isJoin[t] = true
		lo, hi = min(lo, t), max(hi, t)
	}
	for _, t := range news {
		isNew[t] = true
		lo, hi = min(lo, t), max(hi, t)
	}
	n := max(len(after), hi+1)
	c := cells{marker: -1}
	for i := 0; i < n; i++ {
		active := i < len(after) && after[i] >= 0
		var g rune
		switch {
		case i == col:
			left, right := lo < col, hi > col
			switch {
			case cont && left && right:
				g = '┼'
			case cont && right:
				g = '├'
			case cont && left:
				g = '┤'
			case cont:
				g = '│'
			case left && right:
				g = '┴'
			case right:
				g = '└'
			default:
				g = '┘'
			}
		case isNew[i] && i == hi:
			g = '┐'
		case isNew[i] && i == lo:
			g = '┌'
		case isNew[i]:
			g = '┬'
		case isJoin[i] && i == hi:
			g = '┤'
		case isJoin[i] && i == lo:
			g = '├'
		case isJoin[i]:
			g = '┼'
		case i > lo && i < hi && active:
			g = '┼'
		case i > lo && i < hi:
			g = '─'
		case active:
			g = '│'
		default:
			g = ' '
		}
		sep := ' '
		if i >= lo && i < hi {
			sep = '─'
		}
		c.glyph = append(c.glyph, g)
		c.sep = append(c.sep, sep)
	}
	return c
}

// mergeCells joins several lanes that all lead to the same node into col.
func mergeCells(lanes []int, col int, merge []int) cells {
	hi := col
	isM := map[int]bool{}
	for _, m := range merge {
		isM[m] = true
		hi = max(hi, m)
	}
	c := cells{marker: -1}
	for i := range lanes {
		active := lanes[i] >= 0 && !isM[i]
		var g rune
		switch {
		case i == col:
			g = '├'
		case isM[i] && i == hi:
			g = '┘'
		case isM[i]:
			g = '┴'
		case i > col && i < hi && active:
			g = '┼'
		case i > col && i < hi:
			g = '─'
		case active:
			g = '│'
		default:
			g = ' '
		}
		sep := ' '
		if i >= col && i < hi {
			sep = '─'
		}
		c.glyph = append(c.glyph, g)
		c.sep = append(c.sep, sep)
	}
	return c
}

func trimLanes(l []int) []int {
	for len(l) > 0 && l[len(l)-1] < 0 {
		l = l[:len(l)-1]
	}
	return l
}

func firstEmpty(l []int, from int) int {
	for i := from; i < len(l); i++ {
		if l[i] < 0 {
			return i
		}
	}
	return len(l)
}

func indexOf(l []int, v int) int {
	for i, x := range l {
		if x == v {
			return i
		}
	}
	return -1
}

// laneBlock is the lane layout for one unit (a file, or a cycle of files).
type laneBlock struct {
	u, col      int
	preMerge    []int // lanes before merging, nil if no merge
	merge       []int
	before      []int // lanes on the node row(s)
	after       []int // lanes below the unit (untrimmed, for the connector)
	cont        bool
	joins, news []int
}

func layoutLanes(g *Graph, hub func(int) bool, maxLanes int) ([]laneBlock, []int, int) {
	var blocks []laneBlock
	var isolated []int
	lanes := []int{}
	widest := 0
	for _, u := range g.Order {
		if g.isolated(u) {
			isolated = append(isolated, u)
			continue
		}
		b := laneBlock{u: u}
		var cols []int
		for i, t := range lanes {
			if t == u {
				cols = append(cols, i)
			}
		}
		if len(cols) == 0 {
			b.col = firstEmpty(lanes, 0)
			if b.col == len(lanes) {
				lanes = append(lanes, -1)
			}
		} else {
			b.col = cols[0]
			if len(cols) > 1 {
				b.preMerge = append([]int(nil), lanes...)
				b.merge = cols[1:]
				for _, m := range b.merge {
					lanes[m] = -1
				}
			}
		}
		lanes[b.col] = u
		b.before = append([]int(nil), lanes...)

		nl := append([]int(nil), lanes...)
		nl[b.col] = -1
		for _, k := range g.Red[u] {
			if hub(k) {
				continue
			}
			if j := indexOf(nl, k); j >= 0 { // someone already leads there: join it
				b.joins = append(b.joins, j)
				continue
			}
			if nl[b.col] < 0 && (maxLanes == 0 || b.col < maxLanes) {
				nl[b.col] = k
				b.cont = true
				continue
			}
			j := firstEmpty(nl, 0) // reuse gaps on either side before growing
			if j == len(nl) {
				if maxLanes > 0 && len(nl) >= maxLanes {
					continue // over budget: listed under "uses", but no lane
				}
				nl = append(nl, -1)
			}
			nl[j] = k
			b.news = append(b.news, j)
		}
		b.after = nl
		lanes = trimLanes(append([]int(nil), nl...))
		widest = max(widest, len(b.before), len(nl))
		blocks = append(blocks, b)
	}
	return blocks, isolated, widest
}

// minText is the narrowest text area we lay out next to the lanes.
const minText = 60

type graphPrinter struct {
	w      io.Writer
	o      RenderOpts
	narrow bool
}

func (gp *graphPrinter) cellWidth(c cells) int {
	if gp.narrow {
		return len(c.glyph)
	}
	return 2 * len(c.glyph)
}

func (gp *graphPrinter) render(c cells, markerColor func(string) string) string {
	s := gp.o.style
	var b strings.Builder
	for i, g := range c.glyph {
		switch {
		case i == c.marker:
			b.WriteString(markerColor(s.g(g)))
		case g == ' ':
			b.WriteByte(' ')
		default:
			b.WriteString(s.dim(s.g(g)))
		}
		if !gp.narrow {
			if c.sep[i] == ' ' {
				b.WriteByte(' ')
			} else {
				b.WriteString(s.dim(s.g(c.sep[i])))
			}
		}
	}
	return b.String()
}

// emit prints rows of (lanes, text) with the text column aligned for the block.
func (gp *graphPrinter) emit(rows []cells, texts []string, col int, mc func(string) string) {
	for i, c := range rows {
		pre := gp.render(c, mc)
		w := gp.cellWidth(c)
		line := pre
		if i < len(texts) && texts[i] != "" {
			line = pre + strings.Repeat(" ", max(col-w, 0)) + " " + texts[i]
		}
		fmt.Fprintln(gp.w, strings.TrimRight(line, " "))
	}
}

func RenderGraph(w io.Writer, p *Project, g *Graph, o RenderOpts) {
	s := o.style
	bf := o.fmt()
	redIn := make([]int, len(g.Units))
	for u := range g.Red {
		for _, v := range g.Red[u] {
			redIn[v]++
		}
	}
	hub := func(u int) bool { return o.Hub > 0 && redIn[u] > o.Hub }
	blocks, isolated, widest := layoutLanes(g, hub, 0)

	gp := &graphPrinter{w: w, o: o}
	switch o.Narrow {
	case "always":
		gp.narrow = true
	case "auto":
		// two columns per lane stops paying off once lanes eat a third of the screen
		gp.narrow = o.Width > 0 && widest*2 > o.Width/3
	}
	if o.Width > 0 {
		cellW := 2
		if gp.narrow {
			cellW = 1
		}
		if budget := max((o.Width-minText-3)/cellW, 4); widest > budget { // -3: gap + a node/connector column past the budget
			blocks, isolated, _ = layoutLanes(g, hub, budget)
		}
	}
	byPos := func(a, b *File) bool {
		pa, pb := g.pos[g.unitOf[g.idx[a]]], g.pos[g.unitOf[g.idx[b]]]
		if pa != pb {
			return pa < pb
		}
		return a.Path < b.Path
	}

	for _, b := range blocks {
		if b.preMerge != nil {
			gp.emit([]cells{mergeCells(b.preMerge, b.col, b.merge)}, nil, 0, s.green)
		}
		members := g.Units[b.u]
		cyc := len(members) > 1
		unit := map[*File]bool{}
		for _, m := range members {
			unit[g.Files[m]] = true
		}
		inCycle := func(f *File) bool { return cyc && unit[f] }
		marker, mc := '●', s.green
		if cyc {
			marker, mc = '◉', s.red
		} else if hub(b.u) {
			marker = '◆'
		}

		for mi, fi := range members {
			f := g.Files[fi]
			last := mi == len(members)-1
			rows := []cells{nodeCells(b.before, b.col, marker)}
			below := plainCells(b.before)
			var conn *cells
			if last {
				below = plainCells(trimLanes(append([]int(nil), b.after...)))
				if len(b.joins)+len(b.news) > 0 {
					c := branchCells(b.after, b.col, b.cont, b.joins, b.news)
					conn = &c
				}
			}
			col := gp.cellWidth(rows[0])
			col = max(col, gp.cellWidth(below))
			if conn != nil {
				col = max(col, gp.cellWidth(*conn))
			}
			avail := 1 << 20
			if o.Width > 0 {
				avail = max(o.Width-col-1, 32)
			}

			extra := ""
			if cyc && mi == 0 {
				extra = s.red(fmt.Sprintf("%s cycle of %d", s.g('↺'), len(members)))
			}
			texts := []string{bf.header(f, avail, extra)}
			if !o.OneLine {
				texts = append(texts, bf.details(f, avail, sortedOut(f, byPos), nil, inCycle)...)
			}
			for len(rows) < len(texts) {
				if len(rows) == 1 && conn != nil {
					rows = append(rows, *conn)
				} else {
					rows = append(rows, below)
				}
			}
			if len(rows) == 1 && conn != nil {
				rows = append(rows, *conn)
			}
			gp.emit(rows, texts, col, mc)
		}
	}
	if len(isolated) > 0 {
		var names []item
		for _, u := range isolated {
			pth := g.Files[g.Units[u][0]].Path
			names = append(names, item{pth, pth})
		}
		width := o.Width
		if width <= 0 {
			width = 1 << 20
		}
		fmt.Fprintf(w, "\n%s\n", s.dim(fmt.Sprintf("%d unconnected files:", len(isolated))))
		for _, l := range wrapItems(names, width-2, 0, s) {
			fmt.Fprintln(w, "  "+l)
		}
	}
}

func RenderList(w io.Writer, p *Project, o RenderOpts) {
	bf := o.fmt()
	avail := 1 << 20
	if o.Width > 0 {
		avail = max(o.Width, 48)
	}
	byPath := func(a, b *File) bool { return a.Path < b.Path }
	for _, f := range p.Files {
		fmt.Fprintln(w, bf.header(f, avail, bf.dim(f.Lang.Name)))
		for _, l := range bf.details(f, avail, sortedOut(f, byPath), sortedIn(f), nil) {
			fmt.Fprintln(w, l)
		}
		fmt.Fprintln(w)
	}
}
