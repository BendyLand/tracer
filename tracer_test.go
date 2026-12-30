package main

import (
	"strings"
	"testing"
)

func load(t *testing.T, dir string) *Project {
	t.Helper()
	p, err := Load(dir, Options{MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func wantEdge(t *testing.T, p *Project, from, to string, syms ...string) {
	t.Helper()
	f := p.ByPath[from]
	if f == nil {
		t.Fatalf("missing file %s", from)
	}
	e := f.Out[to]
	if e == nil {
		t.Fatalf("missing edge %s -> %s (have %v)", from, to, keys(f.Out))
	}
	for _, s := range syms {
		if e.Syms[s] == nil {
			t.Errorf("edge %s -> %s missing symbol %s (have %v)", from, to, s, e.SymList())
		}
	}
}

func keys(m map[string]*Edge) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestC(t *testing.T) {
	p := load(t, "testdata/cproj")
	wantEdge(t, p, "src/main.c", "src/net/server.c", "serve_loop") // header -> impl pairing
	wantEdge(t, p, "src/main.c", "src/net/server.h", "Server")
	wantEdge(t, p, "src/net/codec.c", "src/net/server.c", "accept_peer")
	wantEdge(t, p, "src/net/codec.h", "src/core/str.h", "StrSlice")
	g := BuildGraph(p)
	if u := g.unitOf[g.idx[p.ByPath["src/net/codec.c"]]]; len(g.Units[u]) != 2 {
		t.Errorf("expected codec.c <-> server.c cycle, got %d members", len(g.Units[u]))
	}
}

func TestOtherLangs(t *testing.T) {
	p := load(t, "testdata/pyproj")
	wantEdge(t, p, "app/main.py", "app/models/user.py", "User")
	wantEdge(t, p, "app/models/user.py", "app/util.py", "slugify", "Color")

	p = load(t, "testdata/tsproj")
	wantEdge(t, p, "src/index.ts", "src/lib/server.ts", "Server")
	wantEdge(t, p, "src/index.ts", "src/lib/types.ts", "Config") // via @/ alias

	p = load(t, "testdata/rsproj")
	wantEdge(t, p, "src/net/server.rs", "src/net/codec.rs", "Frame", "decode")
	wantEdge(t, p, "src/main.rs", "src/net/server.rs", "Server")

	p = load(t, "testdata/goproj")
	wantEdge(t, p, "cmd/app/main.go", "internal/store/item.go", "Item")
	wantEdge(t, p, "internal/store/store.go", "internal/store/item.go", "Item") // same-package sibling
	if p.ByPath["cmd/app/main.go"].Out["internal/store/item.go"].Syms["validID"] != nil {
		t.Error("unexported Go symbol leaked across packages")
	}
}

func TestStripKeepsOffsets(t *testing.T) {
	src := "a := \"x // y\" // comment\nb := 'c'\n"
	text, code := strip(src, langFor("x.go"))
	if len(text) != len(src) || len(code) != len(src) {
		t.Fatal("length changed")
	}
	if strings.Contains(text, "comment") || !strings.Contains(text, "x // y") || strings.Contains(code, "x // y") {
		t.Errorf("bad strip: %q / %q", text, code)
	}
}
