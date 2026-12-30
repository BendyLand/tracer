package main

import (
	"path"
	"sort"
	"strings"
)

// ---------------------------------------------------------------- path helpers

func (p *Project) existing(rels ...string) []string {
	var out []string
	for _, r := range rels {
		r = path.Clean(r)
		if _, ok := p.ByPath[r]; ok {
			out = append(out, r)
		}
	}
	return out
}

// suffix returns source files whose path equals rel or ends with "/"+rel.
func (p *Project) suffix(rel string) []string {
	rel = path.Clean(rel)
	var out []string
	for _, c := range p.byBase[path.Base(rel)] {
		if c == rel || strings.HasSuffix(c, "/"+rel) {
			out = append(out, c)
		}
	}
	return out
}

func (p *Project) dirFiles(dir, family string) []string {
	var out []string
	for _, c := range p.byDir[path.Clean(dir)] {
		if p.ByPath[c].Lang.Family == family {
			out = append(out, c)
		}
	}
	return out
}

// dirSuffix returns files of a family in any directory ending with rel.
func (p *Project) dirSuffix(rel, family string) []string {
	var out []string
	for d := range p.byDir {
		if d == rel || strings.HasSuffix(d, "/"+rel) {
			out = append(out, p.dirFiles(d, family)...)
		}
	}
	sort.Strings(out)
	return out
}

func commonPrefixLen(a, b string) int {
	as, bs := strings.Split(path.Dir(a), "/"), strings.Split(path.Dir(b), "/")
	n := 0
	for n < len(as) && n < len(bs) && as[n] == bs[n] {
		n++
	}
	return n
}

// nearest keeps only the candidates sharing the longest directory prefix with f.
func (p *Project) nearest(f *File, cands []string) []string {
	if len(cands) <= 1 {
		return cands
	}
	best, out := -1, []string(nil)
	for _, c := range cands {
		n := commonPrefixLen(f.Path, c)
		if n > best {
			best, out = n, []string{c}
		} else if n == best {
			out = append(out, c)
		}
	}
	return out
}

// ---------------------------------------------------------------- resolvers

func resolveGo(p *Project, f *File, spec string) []string {
	for dir, mod := range p.goMods {
		var target string
		switch {
		case spec == mod:
			target = dir
		case strings.HasPrefix(spec, mod+"/"):
			target = path.Join(dir, strings.TrimPrefix(spec, mod+"/"))
		default:
			continue
		}
		return p.dirFiles(target, "go")
	}
	return nil
}

func resolvePython(p *Project, f *File, spec string) []string {
	dots := len(spec) - len(strings.TrimLeft(spec, "."))
	rp := strings.ReplaceAll(spec[dots:], ".", "/")
	if dots > 0 {
		base := path.Dir(f.Path)
		for i := 1; i < dots; i++ {
			base = path.Dir(base)
		}
		if rp == "" {
			return p.existing(path.Join(base, "__init__.py"))
		}
		c := path.Join(base, rp)
		return p.existing(c+".py", c+".pyi", c+"/__init__.py")
	}
	if r := p.existing(path.Join(path.Dir(f.Path), rp+".py")); r != nil {
		return r // implicit sibling import (scripts)
	}
	c := append(p.suffix(rp+".py"), p.suffix(rp+"/__init__.py")...)
	return p.nearest(f, c)
}

var jsExts = []string{".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".mts", ".cts", ".d.ts"}

func jsCandidates(base string) []string {
	out := []string{base}
	trimmed := strings.TrimSuffix(strings.TrimSuffix(base, ".js"), ".mjs")
	for _, e := range jsExts {
		out = append(out, trimmed+e)
	}
	for _, e := range jsExts {
		out = append(out, base+"/index"+e)
	}
	return out
}

func resolveJS(p *Project, f *File, spec string) []string {
	if strings.HasPrefix(spec, ".") {
		for _, c := range jsCandidates(path.Join(path.Dir(f.Path), spec)) {
			if r := p.existing(c); r != nil {
				return r
			}
		}
		return nil
	}
	// path aliases (@/x, ~/x, #x, src/x): strip a leading alias and suffix-match
	s := spec
	for _, pre := range []string{"@/", "~/", "#/", "#", "@@/"} {
		if strings.HasPrefix(s, pre) {
			s = strings.TrimPrefix(s, pre)
			break
		}
	}
	if s == spec && !strings.Contains(spec, "/") {
		return nil // bare package like "react"
	}
	for _, c := range jsCandidates(s) {
		if r := p.nearest(f, p.suffix(c)); r != nil {
			return r
		}
	}
	return nil
}

func resolveC(p *Project, f *File, spec string) []string {
	if r := p.existing(path.Join(path.Dir(f.Path), spec)); r != nil {
		return r
	}
	return p.nearest(f, p.suffix(spec))
}

func rustModDir(f *File) string {
	switch path.Base(f.Path) {
	case "mod.rs", "main.rs", "lib.rs":
		return path.Dir(f.Path)
	}
	return strings.TrimSuffix(f.Path, ".rs")
}

func (p *Project) rustCrateRoot(f *File) string {
	for d := path.Dir(f.Path); ; d = path.Dir(d) {
		if p.all[path.Join(d, "Cargo.toml")] {
			return path.Join(d, "src")
		}
		if p.ByPath[path.Join(d, "lib.rs")] != nil || p.ByPath[path.Join(d, "main.rs")] != nil {
			return d
		}
		if d == "." || d == "/" {
			return "src"
		}
	}
}

func (p *Project) rustModFile(dir string) []string {
	if dir == "." {
		return p.existing("main.rs", "lib.rs")
	}
	for _, c := range []string{dir + ".rs", dir + "/mod.rs", dir + "/lib.rs", dir + "/main.rs"} {
		if r := p.existing(c); r != nil {
			return r
		}
	}
	return nil
}

func (p *Project) rustWalk(base string, segs []string) []string {
	for k := len(segs); k >= 1; k-- {
		c := path.Join(append([]string{base}, segs[:k]...)...)
		if r := p.existing(c+".rs", c+"/mod.rs"); r != nil {
			return r[:1]
		}
	}
	return p.rustModFile(base)
}

func resolveRust(p *Project, f *File, spec string) []string {
	if name, ok := strings.CutPrefix(spec, "mod:"); ok {
		c := path.Join(rustModDir(f), name)
		return p.existing(c+".rs", c+"/mod.rs")
	}
	segs := strings.Split(strings.TrimPrefix(spec, "use:"), "::")
	if len(segs) == 0 {
		return nil
	}
	modDir := rustModDir(f)
	switch segs[0] {
	case "crate":
		return p.rustWalk(p.rustCrateRoot(f), segs[1:])
	case "self":
		return p.rustWalk(modDir, segs[1:])
	case "super":
		base := path.Dir(modDir)
		segs = segs[1:]
		for len(segs) > 0 && segs[0] == "super" {
			base, segs = path.Dir(base), segs[1:]
		}
		return p.rustWalk(base, segs)
	case "std", "core", "alloc":
		return nil
	}
	// 2018-style path starting at a sibling module or crate-root module
	c := path.Join(modDir, segs[0])
	if p.existing(c+".rs", c+"/mod.rs") != nil {
		return p.rustWalk(modDir, segs)
	}
	root := p.rustCrateRoot(f)
	c = path.Join(root, segs[0])
	if p.existing(c+".rs", c+"/mod.rs") != nil {
		return p.rustWalk(root, segs)
	}
	return nil
}

// resolveDotted handles Java/Kotlin style "a.b.C" / "a.b.func" imports.
func resolveDotted(ext string) func(p *Project, f *File, spec string) []string {
	return func(p *Project, f *File, spec string) []string {
		segs := strings.Split(spec, ".")
		for k := len(segs); k >= 1; k-- {
			rel := strings.Join(segs[:k], "/")
			if r := p.nearest(f, p.suffix(rel+ext)); r != nil {
				return r
			}
			if k >= 2 { // package import / top-level function in a package
				if r := p.dirSuffix(rel, f.Lang.Family); r != nil {
					return r
				}
			}
		}
		return nil
	}
}

// ---------------------------------------------------------------- linking

func stem(p string) string {
	b := path.Base(p)
	if i := strings.IndexByte(b, '.'); i > 0 {
		return b[:i]
	}
	return b
}

func (f *File) isHeader() bool { return f.Lang.IsHeader != nil && f.Lang.IsHeader(f.Path) }

// link resolves imports, builds candidate sets and matches identifiers
// against the symbols those candidates define.
func (p *Project) link() {
	for _, f := range p.Files {
		for _, spec := range f.Imports {
			ts := f.Lang.Resolve(p, f, spec)
			var kept []string
			for _, t := range ts {
				if t != f.Path {
					f.Direct[t] = true
					kept = append(kept, t)
				}
			}
			if len(kept) > 0 {
				f.importSpec[spec] = kept
			}
		}
	}

	// C/C++: header -> implementation files with the same stem
	impls := map[string][]string{}
	byStem := map[string][]string{}
	for _, f := range p.Files {
		if f.Lang.Family == "c" && !f.isHeader() {
			byStem[stem(f.Path)] = append(byStem[stem(f.Path)], f.Path)
		}
	}
	for _, f := range p.Files {
		if f.isHeader() {
			impls[f.Path] = p.nearest(f, byStem[stem(f.Path)])
		}
	}

	const (
		priDirect = iota
		priTransitive
		priSibling
		priGlobal
	)
	for _, f := range p.Files {
		cands := map[string]int{}
		set := func(c string, pri int) {
			if old, ok := cands[c]; !ok || pri < old {
				cands[c] = pri
			}
		}
		for t := range f.Direct {
			set(t, priDirect)
		}
		if f.Lang.Family == "c" {
			// transitive includes through headers, plus their implementations
			seen := map[string]bool{}
			var queue []string
			for t := range f.Direct {
				queue = append(queue, t)
			}
			depth := map[string]int{}
			for len(queue) > 0 {
				h := queue[0]
				queue = queue[1:]
				if seen[h] {
					continue
				}
				seen[h] = true
				pri := priDirect
				if depth[h] > 0 {
					pri = priTransitive
				}
				set(h, pri)
				for _, im := range impls[h] {
					set(im, pri)
				}
				if hf := p.ByPath[h]; hf != nil && hf.isHeader() {
					for t := range hf.Direct {
						if !seen[t] {
							depth[t] = depth[h] + 1
							queue = append(queue, t)
						}
					}
				}
			}
		}
		if f.Lang.Scope == ScopePackageDir {
			for _, c := range p.dirFiles(path.Dir(f.Path), f.Lang.Family) {
				if f.Pkg == "" || p.ByPath[c].Pkg == f.Pkg {
					set(c, priSibling)
				}
			}
		}
		if f.Lang.Scope == ScopeGlobal {
			for _, g := range p.Files {
				if g.Lang.Family == f.Lang.Family {
					set(g.Path, priGlobal)
				}
			}
		}
		delete(cands, f.Path)

		for id, owners := range f.idents {
			var best []*File
			bestRank := 1 << 30
			for _, g := range p.symIndex[id] {
				pri, ok := cands[g.Path]
				if !ok || !g.Lang.Visible(id, pri >= priSibling) {
					continue
				}
				rank := pri
				if g.isHeader() {
					rank += 10 // prefer the definition over the declaration
				}
				if rank < bestRank {
					bestRank, best = rank, []*File{g}
				} else if rank == bestRank {
					best = append(best, g)
				}
			}
			for _, g := range best {
				e := p.edge(f, g)
				if e.Syms[id] == nil {
					e.Syms[id] = map[string]bool{}
				}
				for o := range owners {
					e.Syms[id][o] = true
				}
				if len(best) > 1 {
					e.Ambiguous[id] = true
				}
			}
		}

		// imports that resolved to exactly one file but matched no symbols
		for _, ts := range f.importSpec {
			if len(ts) != 1 || f.Out[ts[0]] != nil || len(p.ByPath[ts[0]].Symbols) == 0 {
				continue
			}
			covered := false
			for _, im := range impls[ts[0]] {
				if f.Out[im] != nil {
					covered = true
				}
			}
			if !covered {
				p.edge(f, p.ByPath[ts[0]]).ImportOnly = true
			}
		}
	}
	for _, f := range p.Files {
		for _, e := range f.Out {
			if len(e.Syms) > 0 {
				e.ImportOnly = false
			}
		}
	}
}

func (p *Project) edge(from, to *File) *Edge {
	if e := from.Out[to.Path]; e != nil {
		return e
	}
	e := &Edge{From: from, To: to, Syms: map[string]map[string]bool{}, Ambiguous: map[string]bool{}}
	from.Out[to.Path] = e
	to.In[from.Path] = e
	return e
}

// find locates a file by exact path or unique suffix.
func (p *Project) find(q string) []*File {
	q = strings.TrimPrefix(path.Clean(strings.ReplaceAll(q, "\\", "/")), "./")
	if f := p.ByPath[q]; f != nil {
		return []*File{f}
	}
	var out []*File
	for _, f := range p.Files {
		if strings.HasSuffix(f.Path, "/"+q) || path.Base(f.Path) == q {
			out = append(out, f)
		}
	}
	return out
}
