package main

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
)

type rawDef struct {
	Name, Kind, Owner string
	Off, NameOff      int
}

// Def is a top-level definition anchor. Methods / impl blocks are anchors
// too: their bodies are attributed to Owner (the receiver type) if that type
// is defined in the same file.
type Def struct {
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Line  int    `json:"line"`
	Owner string `json:"owner,omitempty"`
	off   int
}

type File struct {
	Path    string
	Lang    *Lang
	Pkg     string
	Defs    []Def
	Symbols map[string]string // linkable symbol -> kind
	SymLine map[string]int
	Imports []string

	// identifier -> set of local owners that mention it ("" = file scope)
	idents map[string]map[string]bool
	// owner -> local symbols it mentions (intra-file symbol graph)
	Local map[string]map[string]bool

	Direct     map[string]bool     // resolved import targets
	importSpec map[string][]string // spec -> targets

	Out map[string]*Edge
	In  map[string]*Edge
}

type Edge struct {
	From, To   *File
	Syms       map[string]map[string]bool // symbol in To -> owners in From using it
	Ambiguous  map[string]bool
	ImportOnly bool
}

func (e *Edge) SymList() []string {
	out := make([]string, 0, len(e.Syms))
	for s := range e.Syms {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

type Project struct {
	Root     string
	Files    []*File
	ByPath   map[string]*File
	all      map[string]bool     // every path in the tree (incl. manifests)
	byBase   map[string][]string // basename -> source paths
	byDir    map[string][]string // dir -> source paths
	symIndex map[string][]*File  // symbol -> files defining it
	goMods   map[string]string   // dir -> module path
}

type Options struct {
	Tests    bool
	Exclude  []string
	MaxBytes int64
}

var skipDirs = map[string]bool{
	"node_modules": true, "vendor": true, "target": true, "build": true, "dist": true,
	"out": true, "venv": true, "__pycache__": true, "bin": true, "obj": true, "testdata": false,
}

func listFiles(root string) []string {
	var out []string
	if b, err := exec.Command("git", "-C", root, "ls-files", "-co", "--exclude-standard").Output(); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			if l = strings.TrimSpace(l); l != "" {
				out = append(out, l)
			}
		}
		return out
	}
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			n := d.Name()
			if rel != "." && (strings.HasPrefix(n, ".") || skipDirs[n]) {
				return filepath.SkipDir
			}
			return nil
		}
		out = append(out, rel)
		return nil
	})
	return out
}

func skippedPath(rel string) bool {
	for _, seg := range strings.Split(path.Dir(rel), "/") {
		if skipDirs[seg] || (strings.HasPrefix(seg, ".") && seg != ".") {
			return true
		}
	}
	return false
}

func Load(root string, o Options) (*Project, error) {
	st, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", root)
	}
	p := &Project{
		Root: root, ByPath: map[string]*File{}, all: map[string]bool{},
		byBase: map[string][]string{}, byDir: map[string][]string{},
		symIndex: map[string][]*File{}, goMods: map[string]string{},
	}
	var todo []string
	for _, rel := range listFiles(root) {
		if skippedPath(rel) {
			continue
		}
		p.all[rel] = true
		if path.Base(rel) == "go.mod" {
			if b, err := os.ReadFile(filepath.Join(root, rel)); err == nil {
				for _, l := range strings.Split(string(b), "\n") {
					if f := strings.Fields(l); len(f) >= 2 && f[0] == "module" {
						p.goMods[path.Dir(rel)] = strings.Trim(f[1], `"`)
					}
				}
			}
		}
		l := langFor(rel)
		if l == nil || excluded(rel, o.Exclude) || (!o.Tests && l.IsTest != nil && l.IsTest(rel)) {
			continue
		}
		todo = append(todo, rel)
	}
	sort.Strings(todo)

	files := make([]*File, len(todo))
	var wg sync.WaitGroup
	sem := make(chan struct{}, runtime.NumCPU())
	for i, rel := range todo {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, rel string) {
			defer wg.Done()
			defer func() { <-sem }()
			abs := filepath.Join(root, rel)
			if fi, err := os.Stat(abs); err != nil || fi.Size() > o.MaxBytes {
				return
			}
			src, err := os.ReadFile(abs)
			if err != nil || bytes.IndexByte(src, 0) >= 0 {
				return
			}
			files[i] = analyzeFile(rel, langFor(rel), string(src))
		}(i, rel)
	}
	wg.Wait()

	for _, f := range files {
		if f == nil {
			continue
		}
		p.Files = append(p.Files, f)
		p.ByPath[f.Path] = f
		p.byBase[path.Base(f.Path)] = append(p.byBase[path.Base(f.Path)], f.Path)
		p.byDir[path.Dir(f.Path)] = append(p.byDir[path.Dir(f.Path)], f.Path)
		for s := range f.Symbols {
			p.symIndex[s] = append(p.symIndex[s], f)
		}
	}
	p.link()
	return p, nil
}

func excluded(rel string, pats []string) bool {
	for _, pat := range pats {
		if pat == "" {
			continue
		}
		if ok, _ := path.Match(pat, rel); ok {
			return true
		}
		if ok, _ := path.Match(pat, path.Base(rel)); ok {
			return true
		}
		if strings.HasPrefix(rel, strings.TrimSuffix(pat, "/")+"/") {
			return true
		}
	}
	return false
}

// strip returns (src without comments, src without comments and string contents).
// Offsets and newlines are preserved so positions stay valid in both.
func strip(src string, l *Lang) (string, string) {
	a, b := []byte(src), []byte(src)
	blank := func(buf []byte, i, j int) {
		for k := i; k < j && k < len(buf); k++ {
			if buf[k] != '\n' {
				buf[k] = ' '
			}
		}
	}
	n := len(src)
	i := 0
outer:
	for i < n {
		for _, lc := range l.LineComments {
			if strings.HasPrefix(src[i:], lc) {
				end := strings.IndexByte(src[i:], '\n')
				if end < 0 {
					end = n
				} else {
					end += i
				}
				blank(a, i, end)
				blank(b, i, end)
				i = end
				continue outer
			}
		}
		for _, bc := range l.BlockComments {
			if strings.HasPrefix(src[i:], bc[0]) {
				end := strings.Index(src[i+len(bc[0]):], bc[1])
				if end < 0 {
					end = n
				} else {
					end += i + len(bc[0]) + len(bc[1])
				}
				blank(a, i, end)
				blank(b, i, end)
				i = end
				continue outer
			}
		}
		for _, q := range l.Strings {
			if !strings.HasPrefix(src[i:], q) {
				continue
			}
			if q == "'" && l.SmartChar && !looksLikeChar(src[i:]) {
				break
			}
			start := i + len(q)
			j := start
			multi := len(q) == 3 || q == "`"
			for j < n {
				if src[j] == '\\' && q != "`" {
					j += 2
					continue
				}
				if strings.HasPrefix(src[j:], q) {
					break
				}
				if src[j] == '\n' && !multi {
					break
				}
				j++
			}
			if j > n {
				j = n
			}
			blank(b, start, j)
			i = j + len(q)
			continue outer
		}
		i++
	}
	return string(a), string(b)
}

func looksLikeChar(s string) bool {
	if len(s) >= 3 && s[1] == '\\' {
		return true
	}
	if len(s) >= 3 && s[2] == '\'' {
		return true
	}
	// multibyte char literal like '→'
	for k := 2; k < len(s) && k < 6; k++ {
		if s[k] == '\'' {
			return s[1] >= 0x80
		}
	}
	return false
}

var badNames = map[string]bool{
	"if": true, "else": true, "for": true, "while": true, "switch": true, "return": true,
	"sizeof": true, "case": true, "do": true, "int": true, "char": true, "void": true,
	"unsigned": true, "signed": true, "long": true, "short": true, "float": true,
	"double": true, "const": true, "static": true, "struct": true, "enum": true,
	"union": true, "typedef": true, "extern": true, "inline": true, "bool": true,
	"main": false, "operator": true, "defined": true, "new": true, "delete": true,
	"self": true, "this": true, "super": true, "None": true, "True": true, "False": true,
	"size_t": true, "uint8_t": true, "uint16_t": true, "uint32_t": true, "uint64_t": true,
	"int8_t": true, "int16_t": true, "int32_t": true, "int64_t": true,
}

func goodName(n string) bool {
	if len(n) < 2 || badNames[n] {
		return false
	}
	if strings.HasPrefix(n, "__") && strings.HasSuffix(n, "__") {
		return false
	}
	// include guards
	if hasSuffixAny(n, "_H", "_H_", "_HPP", "_HPP_", "_INCLUDED") {
		return false
	}
	return true
}

func analyzeFile(rel string, l *Lang, src string) *File {
	text, code := strip(src, l)
	f := &File{
		Path: rel, Lang: l,
		Symbols: map[string]string{}, SymLine: map[string]int{},
		idents: map[string]map[string]bool{}, Local: map[string]map[string]bool{},
		Direct: map[string]bool{}, importSpec: map[string][]string{},
		Out: map[string]*Edge{}, In: map[string]*Edge{},
	}
	if m := goPackage.FindStringSubmatchIndex(code); l.Name == "go" && m != nil {
		f.Pkg = code[m[2]:m[3]]
		// the package clause is not a reference (`package main` vs func main)
		code = code[:m[0]] + strings.Repeat(" ", m[1]-m[0]) + code[m[1]:]
	}
	f.Imports = l.Imports(text)

	// line index
	lineStarts := []int{0}
	for i := 0; i < len(code); i++ {
		if code[i] == '\n' {
			lineStarts = append(lineStarts, i+1)
		}
	}
	lineOf := func(off int) int { return sort.SearchInts(lineStarts, off+1) }

	// definitions
	var raws []rawDef
	seen := map[int]bool{}
	add := func(d rawDef) {
		if seen[d.NameOff] {
			return
		}
		seen[d.NameOff] = true
		if i := strings.LastIndex(d.Name, "::"); i >= 0 { // C++ Foo::bar
			d.Owner, d.Name, d.Kind = lastSeg(d.Name[:i]), d.Name[i+2:], "method"
		}
		d.Name = strings.TrimPrefix(d.Name, "~")
		if d.Name != "" && !goodName(d.Name) {
			return
		}
		raws = append(raws, d)
	}
	for _, r := range l.Defs {
		ni, ri := r.re.SubexpIndex("name"), r.re.SubexpIndex("recv")
		for _, m := range r.re.FindAllStringSubmatchIndex(code, -1) {
			d := rawDef{Kind: r.kind, Off: m[0], NameOff: m[0]}
			if ni >= 0 && m[2*ni] >= 0 {
				d.Name, d.NameOff = code[m[2*ni]:m[2*ni+1]], m[2*ni]
			}
			if ri >= 0 && m[2*ri] >= 0 {
				d.Owner = lastSeg(code[m[2*ri]:m[2*ri+1]])
			}
			add(d)
		}
	}
	if l.ExtraDefs != nil {
		for _, d := range l.ExtraDefs(code) {
			add(d)
		}
	}
	sort.Slice(raws, func(i, j int) bool { return raws[i].Off < raws[j].Off })
	for _, d := range raws {
		if d.Kind != "method" && d.Kind != "impl" && d.Name != "" {
			if _, ok := f.Symbols[d.Name]; !ok {
				f.Symbols[d.Name] = d.Kind
				f.SymLine[d.Name] = lineOf(d.NameOff)
			}
		}
	}
	// region owners
	owners := make([]string, len(raws))
	offs := make([]int, len(raws))
	for i, d := range raws {
		f.Defs = append(f.Defs, Def{Name: d.Name, Kind: d.Kind, Line: lineOf(d.NameOff), Owner: d.Owner, off: d.Off})
		offs[i] = d.Off
		switch {
		case d.Kind == "method" || d.Kind == "impl":
			if _, ok := f.Symbols[d.Owner]; ok {
				owners[i] = d.Owner
			}
		default:
			owners[i] = d.Name
		}
	}
	ownerAt := func(off int) string {
		i := sort.SearchInts(offs, off+1) - 1
		if i < 0 {
			return ""
		}
		return owners[i]
	}

	// references
	for _, m := range l.Ident.FindAllStringIndex(code, -1) {
		id := code[m[0]:m[1]]
		if len(id) < 2 {
			continue
		}
		o := ownerAt(m[0])
		if _, local := f.Symbols[id]; local {
			if o != "" && o != id {
				if f.Local[o] == nil {
					f.Local[o] = map[string]bool{}
				}
				f.Local[o][id] = true
			}
			continue
		}
		if f.idents[id] == nil {
			f.idents[id] = map[string]bool{}
		}
		f.idents[id][o] = true
	}
	return f
}

func lastSeg(s string) string {
	if i := strings.LastIndex(s, "::"); i >= 0 {
		s = s[i+2:]
	}
	if i := strings.LastIndex(s, "."); i >= 0 {
		s = s[i+1:]
	}
	return s
}
