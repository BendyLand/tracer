package main

import (
	"path"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Scope describes which other files a file can "see" symbols from without
// an explicit import.
type Scope int

const (
	ScopeFile       Scope = iota // only what is imported (Python, JS/TS, Rust, C, Zig)
	ScopePackageDir              // + same-directory siblings (Go, Java, Kotlin, Odin)
	ScopeGlobal                  // + every file of the same family (C#, Ruby)
)

// DefRule is a regex that captures a top-level definition. The regex must
// contain a named group "name" and/or "recv" (receiver/impl owner).
type DefRule struct {
	re   *regexp.Regexp
	kind string
}

func rule(kind, re string) DefRule { return DefRule{regexp.MustCompile(re), kind} }

// Lang is the per-language spec. Everything language specific lives here;
// the rest of the tool only sees the normalized File/Edge model.
type Lang struct {
	Name          string
	Family        string // languages that can see each other's symbols (c/cpp, js/ts)
	Exts          []string
	LineComments  []string
	BlockComments [][2]string
	Strings       []string // longest first, e.g. `"""` before `"`
	SmartChar     bool     // `'` is only a char literal if it looks like one (Rust lifetimes)
	Ident         *regexp.Regexp
	Scope         Scope
	Defs          []DefRule
	ExtraDefs     func(code string) []rawDef
	Imports       func(text string) []string
	Resolve       func(p *Project, f *File, spec string) []string
	Visible       func(sym string, sameScope bool) bool
	IsHeader      func(p string) bool
	IsTest        func(p string) bool
}

var (
	identDefault = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)
	identJS      = regexp.MustCompile(`[A-Za-z_$][A-Za-z0-9_$]*`)
)

func allVisible(string, bool) bool { return true }

func regexImports(res ...string) func(string) []string {
	var rs []*regexp.Regexp
	for _, r := range res {
		rs = append(rs, regexp.MustCompile(r))
	}
	return func(text string) []string {
		var out []string
		for _, r := range rs {
			for _, m := range r.FindAllStringSubmatch(text, -1) {
				out = append(out, strings.TrimSpace(m[1]))
			}
		}
		return out
	}
}

func hasSuffixAny(s string, sfx ...string) bool {
	for _, x := range sfx {
		if strings.HasSuffix(s, x) {
			return true
		}
	}
	return false
}

var languages []*Lang
var langByExt = map[string]*Lang{}

func register(l *Lang) {
	if l.Ident == nil {
		l.Ident = identDefault
	}
	if l.Visible == nil {
		l.Visible = allVisible
	}
	if l.Family == "" {
		l.Family = l.Name
	}
	languages = append(languages, l)
	for _, e := range l.Exts {
		langByExt[e] = l
	}
}

func langFor(p string) *Lang {
	base := path.Base(p)
	if strings.HasSuffix(base, ".d.ts") {
		return langByExt[".ts"]
	}
	return langByExt[strings.ToLower(path.Ext(base))]
}

func init() {
	cComments := []string{"//"}
	cBlock := [][2]string{{"/*", "*/"}}

	// ---------------------------------------------------------------- Go
	goBlock := regexp.MustCompile(`(?ms)^(?:type|var|const)\s*\((.*?)^\)`)
	goBlockItem := regexp.MustCompile(`(?m)^(?:\t| {4})([A-Za-z_]\w*)\b`)
	goBlockKind := regexp.MustCompile(`^(type|var|const)`)
	register(&Lang{
		Name: "go", Exts: []string{".go"},
		LineComments: cComments, BlockComments: cBlock,
		Strings: []string{"`", `"`, "'"},
		Scope:   ScopePackageDir,
		Defs: []DefRule{
			rule("method", `(?m)^func\s*\(\s*\w*\s*\*?\s*(?P<recv>\w+)(?:\[[^\]]*\])?\s*\)\s*(?P<name>\w+)`),
			rule("fn", `(?m)^func\s+(?P<name>\w+)`),
			rule("type", `(?m)^type\s+(?P<name>\w+)`),
			rule("var", `(?m)^(?:var|const)\s+(?P<name>\w+)`),
		},
		ExtraDefs: func(code string) []rawDef {
			var out []rawDef
			for _, m := range goBlock.FindAllStringSubmatchIndex(code, -1) {
				kind := goBlockKind.FindString(code[m[0]:m[1]])
				if kind != "type" {
					kind = "var"
				}
				body := code[m[2]:m[3]]
				for _, im := range goBlockItem.FindAllStringSubmatchIndex(body, -1) {
					out = append(out, rawDef{Name: body[im[2]:im[3]], Kind: kind, Off: m[2] + im[0], NameOff: m[2] + im[2]})
				}
			}
			return out
		},
		Imports: func(text string) []string {
			var out []string
			for _, m := range goImportSingle.FindAllStringSubmatch(text, -1) {
				out = append(out, m[1])
			}
			for _, m := range goImportBlock.FindAllStringSubmatch(text, -1) {
				for _, q := range goQuoted.FindAllStringSubmatch(m[1], -1) {
					out = append(out, q[1])
				}
			}
			return out
		},
		Resolve: resolveGo,
		Visible: func(sym string, same bool) bool {
			r, _ := utf8.DecodeRuneInString(sym)
			return same || unicode.IsUpper(r)
		},
		IsTest: func(p string) bool { return strings.HasSuffix(p, "_test.go") },
	})

	// ---------------------------------------------------------------- Python
	register(&Lang{
		Name: "python", Exts: []string{".py", ".pyi"},
		LineComments: []string{"#"},
		Strings:      []string{`"""`, `'''`, `"`, `'`},
		Defs: []DefRule{
			rule("fn", `(?m)^(?:async\s+)?def\s+(?P<name>\w+)`),
			rule("type", `(?m)^class\s+(?P<name>\w+)`),
			rule("var", `(?m)^(?P<name>[A-Za-z_]\w*)\s*(?::[^=\n]*)?=[^=]`),
		},
		Imports: pyImports,
		Resolve: resolvePython,
		IsTest: func(p string) bool {
			b := path.Base(p)
			return strings.HasPrefix(b, "test_") || strings.HasSuffix(b, "_test.py") || b == "conftest.py"
		},
	})

	// ---------------------------------------------------------------- JS / TS
	jsTest := func(p string) bool {
		return strings.Contains(p, "/__tests__/") || strings.HasPrefix(p, "__tests__/") ||
			regexp.MustCompile(`\.(test|spec)\.[cm]?[jt]sx?$`).MatchString(p)
	}
	jsDefs := []DefRule{
		rule("fn", `(?m)^(?:export\s+)?(?:default\s+)?(?:async\s+)?function\s*\*?\s*(?P<name>[\w$]+)`),
		rule("type", `(?m)^(?:export\s+)?(?:default\s+)?(?:abstract\s+)?class\s+(?P<name>[\w$]+)`),
		rule("type", `(?m)^(?:export\s+)?(?:declare\s+)?(?:const\s+)?(?:interface|type|enum)\s+(?P<name>[\w$]+)`),
		rule("var", `(?m)^(?:export\s+)?(?:declare\s+)?(?:const|let|var)\s+(?P<name>[A-Za-z_$][\w$]*)`),
	}
	jsImports := regexImports(`(?:\bfrom|\bimport|\brequire\s*\(|\bimport\s*\()\s*['"]([^'"\n]+)['"]`)
	for _, n := range []struct {
		name string
		exts []string
	}{{"javascript", []string{".js", ".jsx", ".mjs", ".cjs"}}, {"typescript", []string{".ts", ".tsx", ".mts", ".cts"}}} {
		register(&Lang{
			Name: n.name, Family: "js", Exts: n.exts,
			LineComments: cComments, BlockComments: cBlock,
			Strings: []string{"`", `"`, "'"},
			Ident:   identJS,
			Defs:    jsDefs, Imports: jsImports, Resolve: resolveJS, IsTest: jsTest,
		})
	}

	// ---------------------------------------------------------------- C / C++
	cDefs := []DefRule{
		rule("type", `(?m)^(?:typedef\s+)?(?:struct|union|enum(?:\s+class)?|class)\s+(?:\w+\s+)*?(?P<name>[A-Za-z_]\w*)\s*(?:final\s*)?(?::[^;{]*)?\{`),
		rule("type", `(?m)^\}\s*(?P<name>[A-Za-z_]\w*)\s*;`),
		rule("type", `(?m)^typedef\s+(?:struct|union|enum)[^{;]*\{[^{}]*\}\s*(?P<name>[A-Za-z_]\w*)\s*;`),
		rule("type", `(?m)^typedef\s+[^;{}]*?\(\s*\*\s*(?P<name>\w+)\s*\)\s*\(`),
		rule("type", `(?m)^typedef\s+[^;{}()]*?\b(?P<name>[A-Za-z_]\w*)\s*(?:\[[^\]]*\])?\s*;`),
		rule("macro", `(?m)^[ \t]*#[ \t]*define[ \t]+(?P<name>[A-Za-z_]\w*)`),
		rule("var", `(?m)^extern\s+[^;(]*?\b(?P<name>[A-Za-z_]\w*)\s*(?:\[[^\]]*\])?\s*;`),
		rule("fn", `(?m)^(?:[A-Za-z_][\w*&:<>,]*[ \t*&]+)+\**(?P<name>~?[A-Za-z_][\w:~]*)[ \t]*\([^;{}]*\)\s*(?:const\b\s*)?(?:noexcept\b\s*)?(?:override\b\s*)?(?:->[^;{]*)?(?:\{|;)`),
	}
	isHeader := func(p string) bool {
		return hasSuffixAny(strings.ToLower(p), ".h", ".hh", ".hpp", ".hxx", ".h++", ".inl")
	}
	cImports := regexImports(`(?m)^[ \t]*#[ \t]*include[ \t]*["<]([^">\n]+)[">]`)
	register(&Lang{
		Name: "c", Family: "c", Exts: []string{".c", ".h"},
		LineComments: cComments, BlockComments: cBlock,
		Strings: []string{`"`, "'"},
		Defs:    cDefs, Imports: cImports, Resolve: resolveC, IsHeader: isHeader,
		IsTest: func(string) bool { return false },
	})
	register(&Lang{
		Name: "cpp", Family: "c", Exts: []string{".cc", ".cpp", ".cxx", ".c++", ".hh", ".hpp", ".hxx", ".h++", ".inl"},
		LineComments: cComments, BlockComments: cBlock,
		Strings: []string{`"`, "'"},
		Defs:    cDefs, Imports: cImports, Resolve: resolveC, IsHeader: isHeader,
		IsTest: func(string) bool { return false },
	})

	// ---------------------------------------------------------------- Rust
	pub := `(?:pub(?:\([^)]*\))?\s+)?`
	register(&Lang{
		Name: "rust", Exts: []string{".rs"},
		LineComments: cComments, BlockComments: cBlock,
		Strings:   []string{`"`, "'"},
		SmartChar: true,
		Defs: []DefRule{
			rule("fn", `(?m)^`+pub+`(?:const\s+)?(?:async\s+)?(?:unsafe\s+)?(?:extern\s+"[^"]*"\s+)?fn\s+(?P<name>\w+)`),
			rule("type", `(?m)^`+pub+`(?:struct|enum|trait|type|union)\s+(?P<name>\w+)`),
			rule("var", `(?m)^`+pub+`(?:const|static)\s+(?:mut\s+)?(?P<name>\w+)`),
			rule("macro", `(?m)^(?:#\[macro_export\]\s*)?macro_rules!\s*(?P<name>\w+)`),
			rule("impl", `(?m)^(?:unsafe\s+)?impl(?:<[^{]*?>)?\s+(?:[\w:<>, ]+?\s+for\s+)?(?P<recv>[\w:]+)`),
		},
		Imports: rustImports,
		Resolve: resolveRust,
		IsTest:  func(p string) bool { return strings.HasPrefix(p, "tests/") || strings.Contains(p, "/tests/") },
	})

	// ---------------------------------------------------------------- JVM
	javaMods := `(?:(?:public|private|protected|static|final|abstract|sealed|non-sealed|strictfp)\s+)*`
	register(&Lang{
		Name: "java", Exts: []string{".java"},
		LineComments: cComments, BlockComments: cBlock,
		Strings: []string{`"""`, `"`, "'"},
		Scope:   ScopePackageDir,
		Defs: []DefRule{
			rule("type", `(?m)^[ \t]*`+javaMods+`(?:class|interface|enum|record|@interface)\s+(?P<name>\w+)`),
		},
		Imports: regexImports(`(?m)^\s*import\s+(?:static\s+)?([\w.]+)(?:\.\*)?\s*;`),
		Resolve: resolveDotted(".java"),
		IsTest:  func(p string) bool { return strings.Contains(p, "src/test/") || strings.HasSuffix(p, "Test.java") },
	})
	ktMods := `(?:(?:public|private|internal|protected|open|abstract|sealed|data|enum|inner|annotation|value|inline|final)\s+)*`
	register(&Lang{
		Name: "kotlin", Exts: []string{".kt", ".kts"},
		LineComments: cComments, BlockComments: cBlock,
		Strings: []string{`"""`, `"`, "'"},
		Scope:   ScopePackageDir,
		Defs: []DefRule{
			rule("type", `(?m)^[ \t]*`+ktMods+`(?:class|interface|object)\s+(?P<name>\w+)`),
			rule("type", `(?m)^`+ktMods+`typealias\s+(?P<name>\w+)`),
			rule("fn", `(?m)^`+ktMods+`(?:suspend\s+)?fun\s+(?:<[^>]*>\s*)?(?:[\w.<>]+\.)?(?P<name>\w+)`),
			rule("var", `(?m)^`+ktMods+`(?:const\s+)?(?:val|var)\s+(?P<name>\w+)`),
		},
		Imports: regexImports(`(?m)^\s*import\s+([\w.]+)`),
		Resolve: resolveDotted(".kt"),
		IsTest:  func(p string) bool { return strings.Contains(p, "src/test/") || strings.HasSuffix(p, "Test.kt") },
	})

	// ---------------------------------------------------------------- C#
	register(&Lang{
		Name: "csharp", Exts: []string{".cs"},
		LineComments: cComments, BlockComments: cBlock,
		Strings: []string{`"`, "'"},
		Scope:   ScopeGlobal, // namespaces are not tied to paths
		Defs: []DefRule{
			rule("type", `(?m)^[ \t]*(?:(?:public|private|protected|internal|static|sealed|abstract|partial|readonly|ref|unsafe|new|file)\s+)*(?:class|interface|enum|struct|record(?:\s+struct|\s+class)?)\s+(?P<name>\w+)`),
			rule("type", `(?m)^[ \t]*(?:(?:public|private|protected|internal)\s+)*delegate\s+[\w<>\[\],. ]+?\s+(?P<name>\w+)\s*[<(]`),
		},
		Imports: func(string) []string { return nil },
		Resolve: func(*Project, *File, string) []string { return nil },
		IsTest:  func(p string) bool { return strings.Contains(p, "Tests/") || strings.HasSuffix(p, "Tests.cs") },
	})

	// ---------------------------------------------------------------- Odin
	register(&Lang{
		Name: "odin", Exts: []string{".odin"},
		LineComments: cComments, BlockComments: cBlock,
		Strings: []string{"`", `"`, "'"},
		Scope:   ScopePackageDir,
		Defs: []DefRule{
			rule("fn", `(?m)^(?P<name>\w+)\s*::\s*(?:#\w+\s+)*proc\b`),
			rule("type", `(?m)^(?P<name>\w+)\s*::\s*(?:#\w+\s+)*(?:struct|enum|union|distinct|bit_set|bit_field)\b`),
			rule("var", `(?m)^(?P<name>\w+)\s*::`),
		},
		Imports: regexImports(`(?m)^\s*import\s+(?:\w+\s+)?"([^"]+)"`),
		Resolve: func(p *Project, f *File, spec string) []string {
			if strings.Contains(spec, ":") {
				return nil // core:, vendor: collections
			}
			return p.dirFiles(path.Join(path.Dir(f.Path), spec), f.Lang.Family)
		},
		IsTest: func(string) bool { return false },
	})

	// ---------------------------------------------------------------- Zig
	register(&Lang{
		Name: "zig", Exts: []string{".zig"},
		LineComments: cComments,
		Strings:      []string{`"`, "'"},
		Defs: []DefRule{
			rule("fn", `(?m)^(?:pub\s+)?(?:export\s+)?(?:inline\s+)?fn\s+(?P<name>\w+)`),
			rule("type", `(?m)^(?:pub\s+)?const\s+(?P<name>\w+)\s*=\s*(?:extern\s+|packed\s+)?(?:struct|enum|union|opaque)\b`),
			rule("var", `(?m)^(?:pub\s+)?(?:const|var)\s+(?P<name>\w+)`),
		},
		Imports: regexImports(`@import\("([^"]+)"\)`),
		Resolve: func(p *Project, f *File, spec string) []string {
			if !strings.HasSuffix(spec, ".zig") {
				return nil
			}
			return p.existing(path.Join(path.Dir(f.Path), spec))
		},
		IsTest: func(string) bool { return false },
	})

	// ---------------------------------------------------------------- Ruby
	register(&Lang{
		Name: "ruby", Exts: []string{".rb"},
		LineComments:  []string{"#"},
		BlockComments: [][2]string{{"=begin", "=end"}},
		Strings:       []string{`"`, "'"},
		Scope:         ScopeGlobal, // autoloading
		Defs: []DefRule{
			rule("type", `(?m)^[ \t]*(?:class|module)\s+(?:\w+::)*(?P<name>[A-Z]\w*)`),
			rule("fn", `(?m)^def\s+(?:self\.)?(?P<name>\w+)`),
		},
		Imports: regexImports(`(?m)^\s*require(?:_relative)?\s*\(?\s*['"]([^'"]+)['"]`),
		Resolve: func(p *Project, f *File, spec string) []string {
			if !strings.HasSuffix(spec, ".rb") {
				spec += ".rb"
			}
			if r := p.existing(path.Join(path.Dir(f.Path), spec)); r != nil {
				return r
			}
			return p.nearest(f, p.suffix(spec))
		},
		IsTest: func(p string) bool { return strings.HasPrefix(p, "spec/") || strings.HasSuffix(p, "_spec.rb") },
	})
}

var (
	goImportSingle = regexp.MustCompile(`(?m)^import\s+(?:[\w.]+\s+)?"([^"]+)"`)
	goImportBlock  = regexp.MustCompile(`(?s)\bimport\s*\((.*?)\)`)
	goQuoted       = regexp.MustCompile(`"([^"]+)"`)
	goPackage      = regexp.MustCompile(`(?m)^package\s+(\w+)`)

	pyFrom   = regexp.MustCompile(`(?m)^[ \t]*from[ \t]+(\.*[\w.]*)[ \t]+import[ \t]+(\([^)]*\)|[^\n]*)`)
	pyImport = regexp.MustCompile(`(?m)^[ \t]*import[ \t]+([^\n]+)`)

	rustMod = regexp.MustCompile(`(?m)^\s*(?:pub(?:\([^)]*\))?\s+)?mod\s+(\w+)\s*;`)
	rustUse = regexp.MustCompile(`(?m)^\s*(?:pub(?:\([^)]*\))?\s+)?use\s+([^;]+);`)
)

func pyImports(text string) []string {
	var out []string
	for _, m := range pyFrom.FindAllStringSubmatch(text, -1) {
		mod := m[1]
		out = append(out, mod)
		names := strings.Trim(strings.TrimSpace(m[2]), "()")
		for _, n := range strings.Split(names, ",") {
			n = strings.TrimSpace(strings.Split(strings.TrimSpace(n), " as ")[0])
			if n == "" || n == "*" {
				continue
			}
			if strings.HasSuffix(mod, ".") {
				out = append(out, mod+n)
			} else {
				out = append(out, mod+"."+n)
			}
		}
	}
	for _, m := range pyImport.FindAllStringSubmatch(text, -1) {
		for _, n := range strings.Split(m[1], ",") {
			n = strings.TrimSpace(strings.Split(strings.TrimSpace(n), " as ")[0])
			if n != "" {
				out = append(out, n)
			}
		}
	}
	return out
}

func rustImports(text string) []string {
	var out []string
	for _, m := range rustMod.FindAllStringSubmatch(text, -1) {
		out = append(out, "mod:"+m[1])
	}
	for _, m := range rustUse.FindAllStringSubmatch(text, -1) {
		for _, p := range expandRustUse(strings.Join(strings.Fields(m[1]), "")) {
			out = append(out, "use:"+p)
		}
	}
	return out
}

// expandRustUse turns "a::{b, c::{d, e}}" into ["a::b", "a::c::d", "a::c::e"].
func expandRustUse(s string) []string {
	i := strings.IndexByte(s, '{')
	if i < 0 {
		if j := strings.Index(s, " as "); j >= 0 {
			s = s[:j]
		}
		return []string{strings.TrimSuffix(s, "::*")}
	}
	prefix := s[:i]
	inner := strings.TrimSuffix(s[i+1:], "}")
	var parts []string
	depth, start := 0, 0
	for k, ch := range inner {
		switch ch {
		case '{':
			depth++
		case '}':
			depth--
		case ',':
			if depth == 0 {
				parts = append(parts, inner[start:k])
				start = k + 1
			}
		}
	}
	parts = append(parts, inner[start:])
	var out []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p == "" {
			continue
		}
		if p == "self" {
			out = append(out, strings.TrimSuffix(prefix, "::"))
			continue
		}
		out = append(out, expandRustUse(prefix+p)...)
	}
	return out
}
