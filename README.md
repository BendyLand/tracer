# tracer

**A language-agnostic cross-file dependency mapper for the terminal.**

`tracer` reads a codebase and tells you which files depend on each other and
**why**: the specific functions, types and constants that create each link. It
draws the result as a dense `git log --graph`-style view, explains any
dependency chain on request, and suggests what could live somewhere else
(cycle cuts, misplaced symbols, files that are really two files).

It never modifies your code. It only analyses and recommends.

```
●    src/main.c  · 1 def · needs 4
├─┐    fns     main
│ │    uses    cli/args.c    parse_args
│ │            cli/args.h    CliFlags
│ │            net/server.c  serve_loop
│ │            net/server.h  Server
● │    src/cli/args.c  · 1 def · needs 2 · used by 1
├─┼─┐    fns     parse_args
│ │ │    uses    args.h         CliFlags
│ │ │            ../core/str.c  str_eq
│ ◉ │  src/net/codec.c  · 2 defs · needs 4 · used by 1 · ↺ cycle of 2
│ │ │    fns     encode_frame, decode_frame
│ │ │    uses    server.c ↺     accept_peer
│ │ │            ../core/str.c  str_eq
│ │ │            codec.h        CrcTable, Frame
...
```

- One static binary, pure Go, **zero dependencies** (no cgo, no grammars to download)
- Works across **13 languages** with one shared model
- Fast: files are parsed in parallel (about 0.5 s for the ~3,000-file Go `cmd` tree)
- Lexical, not semantic: no build, no compiler, no LSP, no type checking

---

## Contents

- [Install](#install)
- [Quick start](#quick-start)
- [Commands](#commands)
- [Reading the graph](#reading-the-graph)
- [Hints](#hints)
- [JSON output](#json-output)
- [Flags](#flags)
- [Supported languages](#supported-languages)
- [How it works](#how-it-works)
- [Limitations](#limitations)
- [Project layout](#project-layout)
- [Development](#development)

---

## Install

Requires Go 1.21+.

```sh
git clone <this repo> tracer && cd tracer
go build -o tracer .
# or: go install .
```

## Quick start

```sh
tracer                      # graph of the current directory
tracer path/to/project      # graph of another directory
tracer hints                # what to move where
tracer why main.c str.h     # why does main.c depend on str.h?
tracer list | less -R       # every file: defines / uses / used by
tracer json > deps.json     # for scripts and other tools
```

Try it on the bundled fixtures: `tracer testdata/cproj`.

## Commands

```
tracer [graph] [flags] [dir]          git-log style dependency graph (default)
tracer list    [flags] [dir]          per-file defines / uses / used by
tracer why     [flags] FROM TO [dir]  shortest dependency path + symbols on each hop
tracer hints   [flags] [dir]          cycle cuts, misplaced symbols, split candidates
tracer json    [flags] [dir]          machine-readable graph
tracer help
```

Flags can go before or after positional arguments. Wherever a file is
expected, you can give its path relative to `dir` or **any unique suffix**
(`codec.c`, `net/codec.c`).

### `graph`

The default view, described under [Reading the graph](#reading-the-graph).
Use `--oneline` to show only the header row of each file.

### `list`

The same per-file blocks without the graph, plus a `used by` table. Files are
in alphabetical order. Good for grepping or piping into a pager.

```
src/net/server.c  · 2 defs · needs 4 · used by 2 · c
  fns     accept_peer, serve_loop
  uses    ../core/str.h  StrSlice
          codec.c        decode_frame
          codec.h        Frame
          server.h       Server
  used by ../main.c     serve_loop
          codec.c       accept_peer
```

### `why FROM TO`

Finds the shortest dependency path from `FROM` to `TO`. For each hop it shows
every symbol involved, where it's defined, and which definitions in the
depending file use it.

```
$ tracer why main.c str.h
src/main.c → src/cli/args.h
    CliFlags                 type src/cli/args.h:3  used by main
src/cli/args.h → src/core/str.h
    StrSlice                 type src/core/str.h:3  used by CliFlags
```

If there's no path, it says so. If the dependency runs the other way, it tells
you to swap the arguments. Exit status is `1` when no path exists, which makes
it handy in scripts and CI checks:

```sh
# fail the build if the UI layer ever reaches into the database layer
! tracer why src/ui/app.ts src/db/client.ts >/dev/null
```

### `hints`

Restructuring suggestions, described under [Hints](#hints).

### `json`

Everything `tracer` knows, described under [JSON output](#json-output).

## Reading the graph

Each file is one block:

```
│ ◉ │  src/net/codec.c  · 2 defs · needs 4 · used by 1 · ↺ cycle of 2
│ │ │    fns     encode_frame, decode_frame
│ │ │    uses    server.c ↺     accept_peer
│ │ │            codec.h        CrcTable, Frame
```

| Part | Meaning |
|---|---|
| `●` | a file |
| `◉` (red) | a file that's part of a dependency cycle; members of a cycle are printed together |
| `◆` | a hub: a file needed by so many others that it doesn't get its own lane (see `--hub`) |
| header | path, number of definitions, how many files it needs, how many files use it |
| `types` / `fns` / `values` / `macros` | top-level definitions in the file, grouped by kind, in source order |
| `uses` | one row per dependency: target path, then the symbols this file uses from it |
| `↺` after a path | that dependency is in the same cycle as this file |
| `?` after a symbol | ambiguous: more than one visible file defines that name, so an edge was added to each |
| `(import only)` | the file imports it, but no symbol usage could be matched |

**Order.** Files are in dependency order: a file always appears *above*
everything it depends on, so entry points float to the top and leaf utilities
sink to the bottom.

**Lanes.** The vertical lines on the left connect each file to the files it
depends on. To keep this readable on big codebases:

- Redundant lanes are dropped (transitive reduction). If `A → B → C`, there's
  no separate `A → C` lane. That dependency still appears in `A`'s `uses`
  table.
- When a lane already leads to a file, other files that depend on it **join**
  that lane instead of opening a new one.
- Free columns are reused, and lanes switch to one character wide when they
  would take more than a third of the screen (`--narrow`).
- Lanes are capped so at least ~60 columns remain for text. Dependencies that
  don't get a lane are still listed under `uses`.

**Paths** in `uses` tables are shown relative to the current file when that's
shorter (`codec.h`, `../core/str.c`), otherwise relative to the project root.

**Wrapping.** Output is wrapped to your terminal width (120 columns when piped),
so the terminal never wraps lines itself. Each symbol list shows at most two
lines and then `+N more`. Use `--max-lines 0` to see everything, or
`--width 0` to turn wrapping off.

**Color** is on automatically in a terminal: types are cyan, functions yellow,
values and macros magenta, and cycles red. Use `--color never` or `NO_COLOR=1`
to turn it off, and `--ascii` to replace the box-drawing characters.

Files with no dependencies in either direction are listed at the end as
`unconnected files`.

## Hints

`tracer hints` uses two levels of graph: the file graph, and inside each file,
which definitions mention which other definitions. From these it reports up to
four sections. Sections with nothing to report are left out.

```
Dependency cycles (1)
  ↺ src/net/codec.c ↔ src/net/server.c
    cut src/net/codec.c → src/net/server.c via [accept_peer] — breaks the cycle
      · extract accept_peer from src/net/server.c into a new leaf file (also used elsewhere)
    cut src/net/server.c → src/net/codec.c via [decode_frame] — breaks the cycle
      · move decode_frame: src/net/codec.c → src/net/server.c (its only user)

Most coupled files (required by / requires)
     2 / 4    src/net/server.c
     5 / 0    src/core/str.h
```

1. **Dependency cycles.** For each cycle, the cheapest links to cut: links that
   carry three symbols or fewer, fewest first. Each one says whether removing
   it actually breaks the cycle, and how:
   - *move* the symbol to the file that uses it, if nothing else uses it;
   - *extract* it into a new leaf file, if others use it too;
   - or warn that it must *move together with* the local definitions it
     depends on.
2. **Misplaced symbols.** A definition that nothing in its own file uses, that
   doesn't use anything in its own file, and that is the *only* reason other
   files import that file, while the file also serves other symbols to the
   outside. These are prime candidates to move or extract.
3. **Split candidates.** Files with at least 4 definitions whose definitions
   fall into two or more unrelated groups that never mention each other. Such
   files can usually be split along those lines with little risk.
4. **Most coupled files.** The top five files by total dependencies in and
   out.

## JSON output

`tracer json` prints an array with one object per analysed file, sorted by
path:

```json
[
  {
    "path": "src/net/codec.c",
    "lang": "c",
    "symbols": { "decode_frame": "fn", "encode_frame": "fn" },
    "defs": [
      { "name": "encode_frame", "kind": "fn", "line": 4 },
      { "name": "decode_frame", "kind": "fn", "line": 5 }
    ],
    "requires": [
      { "to": "src/core/str.c", "symbols": { "str_eq": ["decode_frame"] } },
      { "to": "src/core/str.h", "symbols": { "StrSlice": ["decode_frame"] } },
      {
        "to": "src/net/codec.h",
        "symbols": { "CrcTable": ["", "encode_frame"], "Frame": ["decode_frame", "encode_frame"] }
      },
      { "to": "src/net/server.c", "symbols": { "accept_peer": ["decode_frame"] } }
    ],
    "cycle": 7
  }
]
```

| Field | Meaning |
|---|---|
| `path` | path relative to the analysed directory, always with `/` |
| `lang` | detected language (`go`, `python`, `typescript`, `c`, `cpp`, …) |
| `symbols` | symbols other files can link to → kind (`type`, `fn`, `var`, `macro`) |
| `defs` | every top-level definition in source order, including methods and `impl` blocks, which have an `owner` (the receiver type) |
| `requires[].to` | a file this file depends on (sorted by path) |
| `requires[].symbols` | symbol in `to` → the definitions in *this* file that use it (`""` means file level, outside any definition) |
| `requires[].ambiguous` | symbols that more than one visible file defines (*omitted if empty*) |
| `requires[].import_only` | `true` if the file imports `to` but no symbol usage was matched (*omitted if false*) |
| `cycle` | **cycle group ID**: files with the same number form one cycle (the red `◉` files). *Omitted for files that aren't in a cycle.* |

About `cycle`:

- It's a group ID, not a flag. Two separate cycles get two different numbers.
- The numbers have no meaning beyond grouping, and they aren't consecutive.
  They're stable for the same code but can change when the code changes, so
  only compare them for equality.
- A "cycle" here means a set of files where every file can reach every other
  through dependencies, so one group can contain several overlapping loops.
- A `requires` entry points back into the cycle when its target has the same
  `cycle` value.

```sh
# all cycle groups, one line each
tracer json | jq -r 'map(select(.cycle)) | group_by(.cycle)[] | map(.path) | join("  ↔  ")'

# the 10 files the most other files depend on
tracer json | jq -r '[.[].requires[].to] | group_by(.) | map({f: .[0], n: length}) | sort_by(-.n)[:10][] | "\(.n)\t\(.f)"'
```

## Flags

| Flag | Default | Description |
|---|---|---|
| `--width N` | `-1` | wrap width. `-1` = terminal width (120 when piped, or `$COLUMNS`), `0` = never wrap |
| `--max-lines N` | `2` | lines per symbol list before `+N more` (`0` = show everything) |
| `--max-syms N` | `0` | hard cap on symbols per list (`0` = no cap) |
| `--oneline` | off | graph: header rows only |
| `--hub N` | `6` | files that more than N files depend on don't get lanes (`0` = off) |
| `--narrow MODE` | `auto` | one column per lane: `auto`, `always`, `never` |
| `--ascii` | off | ASCII instead of box-drawing characters |
| `--color MODE` | `auto` | `auto`, `always`, `never` (also respects `NO_COLOR`) |
| `--tests` | off | include test files (skipped by default) |
| `--exclude GLOB` | — | skip matching files or directory prefixes; repeatable. Matched against the full relative path and the file name |
| `--max-bytes N` | 2 MiB | skip files larger than this |

**Which files are analysed.** Inside a git repository, `tracer` uses
`git ls-files` (tracked plus untracked, honouring `.gitignore`). Otherwise it
walks the directory tree. Either way it skips hidden directories, `vendor`,
`node_modules`, `target`, `build`, `dist`, `out`, `bin`, `obj`, `venv` and
`__pycache__`. Binary files are ignored.

**Test files** skipped by default include `*_test.go`, `test_*.py`,
`*_test.py`, `conftest.py`, `*.test.ts`, `*.spec.js`, `__tests__/`,
`src/test/` (Java/Kotlin), `*Tests.cs`, Rust `tests/`, and Ruby `spec/`.

## Supported languages

| Language | Extensions | Imports resolved | Also sees, without an import |
|---|---|---|---|
| Go | `.go` | import paths via every `go.mod` in the tree | other files of the same package in the same directory. Exported (capitalised) names only across packages |
| Python | `.py` `.pyi` | `import a.b`, `from a.b import c` (`c` may be a submodule), relative `from ..x import y`, plain sibling imports | — |
| JavaScript / TypeScript | `.js` `.jsx` `.mjs` `.cjs` `.ts` `.tsx` `.mts` `.cts` `.d.ts` | relative paths with extension and `index.*` lookup, `.js` → `.ts` mapping, `@/` `~/` `#` aliases | — |
| C / C++ | `.c` `.h` `.cc` `.cpp` `.cxx` `.hpp` `.hh` `.hxx` `.inl` | `#include` relative to the file, then by path suffix | headers included indirectly, **and the `.c`/`.cpp` file with the same name as each header** |
| Rust | `.rs` | `mod x;`, `use crate::` / `self::` / `super::` / 2018-style paths, `{a, b}` groups | — |
| Java | `.java` | dotted imports, wildcard imports, static imports | same-directory (package) files |
| Kotlin | `.kt` `.kts` | dotted imports | same-directory (package) files |
| C# | `.cs` | — | all C# files (namespaces aren't tied to paths) |
| Odin | `.odin` | `import "dir"` (relative, not `core:`) | same-directory (package) files |
| Zig | `.zig` | `@import("file.zig")` | — |
| Ruby | `.rb` | `require_relative`, `require` | all Ruby files (autoloading) |

**C/C++ header pairing.** `main.c` only includes `server.h`, but the function
bodies live in `server.c`. `tracer` links each header to the source file with
the same name (preferring the closest one in the tree). When a symbol is both
declared in a header and defined in a source file, the edge goes to the
**definition**. That's why you see `main.c → server.c: serve_loop` *and*
`main.c → server.h: Server` (a type that only exists in the header).

Adding a language means adding one `Lang` entry in [lang.go](lang.go):
comment and string syntax, definition regexes, an import extractor, a path
resolver, and a visibility scope.

## How it works

```mermaid
flowchart LR
  A["list files<br/>(git ls-files / walk)"] --> B["lex each file<br/>(parallel)"]
  B --> C["resolve imports<br/>to files"]
  C --> D["match identifiers<br/>to visible symbols"]
  D --> E["file graph<br/>+ symbol graph"]
  E --> F["SCC · topo order ·<br/>transitive reduction"]
  F --> G["graph / list / why /<br/>hints / json"]
```

1. **Lex.** Each file is scanned once to blank out comments, then string
   contents, keeping every byte offset and newline in place. Imports are read
   from the comment-free text. Definitions and identifiers are read from the
   fully blanked text, so names inside strings and comments never count.
2. **Extract.** Per-language regexes find **top-level** definitions (types,
   functions, values, macros). Methods and `impl` blocks are recorded too, and
   their bodies count as part of the receiver type. Each identifier is
   attributed to the definition whose body it appears in, which gives the
   symbol graph inside each file.
3. **Resolve.** Import specs are mapped to files on disk with lightweight
   per-language rules (see the table above).
4. **Link.** For each file, `tracer` builds the set of files it can see: direct
   imports, indirectly included C headers and their source files,
   same-package siblings, or the whole project, depending on the language. It
   then looks up every identifier the file uses (and doesn't define itself) in
   a project-wide symbol index. When more than one file matches, it prefers
   definitions over header declarations, then direct imports over indirect
   ones or siblings. Ties that remain are marked `?`.
5. **Graph.** Tarjan's algorithm groups cycles into single units. A
   depth-first ordering puts each file above its dependencies while keeping
   chains together. Transitive reduction removes redundant lanes.
6. **Render.** The lane layout deduplicates and reuses columns. Text is laid
   out in blocks and wrapped to the space left next to the lanes.

## Limitations

`tracer` matches names; it doesn't understand types. That's what lets it work
across languages without a compiler. In practice, type references and plain
function calls capture most of the real coupling between files, but expect
the following:

- **Method calls and fields.** In `handler.run()` or `p->len`, `run` and `len`
  can match an unrelated top-level `run` or `len` in a visible file. Most
  noticeable in C. Go and Java are less affected because methods aren't
  linkable symbols.
- **Shadowing.** A local variable named like a visible top-level symbol counts
  as a use of that symbol.
- **Generated definitions.** Macros like `DEFINE_VEC(int)`, code generation,
  and dynamic re-exports are invisible.
- **Regex extraction.** Unusual formatting can hide a definition, such as a C
  function signature split oddly across lines or nested type definitions.
  Only top-level definitions (plus Java/C#/Kotlin types at any depth) are
  symbols.
- **Path resolution is heuristic.** No `tsconfig.json` `paths`, include-path
  flags, Python `sys.path` tweaks, or Cargo workspaces beyond the nearest
  `Cargo.toml`. Unresolved imports simply produce no edge.
- **Rust** fully qualified paths used inline without a `use` (`crate::a::B`)
  aren't followed. **C#** and **Ruby** match against the whole project, so
  common names produce more `?` edges.
- **Hints are suggestions**, based on graph shape only. They don't know about
  visibility rules, build systems or semantics.

## Project layout

| File | Responsibility |
|---|---|
| [main.go](main.go) | CLI: subcommands, flags, terminal and color detection |
| [lang.go](lang.go) | per-language specs: comment and string syntax, definition rules, import extractors |
| [project.go](project.go) | file discovery, parallel loading, comment/string stripping, definition and identifier extraction |
| [resolve.go](resolve.go) | import path resolution per language, header pairing, identifier → symbol linking |
| [graph.go](graph.go) | Tarjan SCC, topological order, transitive reduction |
| [lanes.go](lanes.go) | lane layout and the `graph` / `list` renderers |
| [layout.go](layout.go) | per-file text blocks: kind groups, `uses` tables, wrapping |
| [render.go](render.go) | colors and glyphs, `why`, `json` |
| [hints.go](hints.go) | cycle cuts, misplaced symbols, split candidates, coupling |
| [term_unix.go](term_unix.go) / [term_other.go](term_other.go) | terminal width detection |
| [testdata/](testdata) | small sample projects in C, Python, TypeScript, Rust and Go |

## Development

```sh
go test ./...                 # extraction / resolution tests against testdata/
go vet ./...
go run . testdata/cproj       # try a change on a fixture
go run . hints testdata/cproj
```

When adding or changing a language, add a small project under `testdata/` and
assert the edges you expect in [tracer_test.go](tracer_test.go) with
`wantEdge(t, p, from, to, symbols...)`.

### Possible next steps

- Swap the regex extractors for Tree-sitter queries in languages where they
  struggle (C++ in particular). The `Lang` interface was designed so linking,
  graph and rendering code wouldn't change.
- `in_cycle` flag on JSON edges, and a symbol-level mode where definitions are
  the graph nodes instead of files.
- Read `tsconfig.json` `paths` and `compile_commands.json` include directories.
- Suggested directory layout via community detection (Louvain) on the file
  graph.
