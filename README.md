# tracer

A language-agnostic cross-file dependency mapper. It reads a codebase, works out
which files depend on each other and **which functions / types / constants make
up each link**, and prints it as a dense `git log --graph`-style view. It also
suggests what to move where (cycle cuts, misplaced symbols, file splits). It
never edits your code.

```
●    src/main.c  · 1 def · needs 4
├─┐    fns     main
│ │    uses    cli/args.c    parse_args
│ │            net/server.c  serve_loop
│ │            net/server.h  Server
● │    src/cli/args.c  · 1 def · needs 2 · used by 1
├─┼─┐    fns     parse_args
│ │ │    uses    args.h         CliFlags
│ │ │            ../core/str.c  str_eq
│ ◉ │  src/net/codec.c  · 2 defs · needs 4 · used by 1 · ↺ cycle of 2
│ │ │    fns     encode_frame, decode_frame
│ │ │    uses    server.c ↺     accept_peer
│ │ │            codec.h        CrcTable, Frame
...
```

## Usage

```
go build -o tracer .
tracer [dir]                 # graph (default)
tracer list [dir]            # per file: defines / requires / required by
tracer why main.c str.c      # shortest dependency path + the symbols on each hop
tracer hints [dir]           # cycle cuts, misplaced symbols, split candidates
tracer json [dir]            # machine readable
```

Each file is a small block: a header (`defs · needs · used by`), its
definitions grouped by kind, and a `uses` table (paths relative to the file,
symbols aligned and wrapped). Output is wrapped to the terminal width (120 when
piped) so lines never wrap on their own.

Useful flags:

- `--width N` wrap width (`0` = never wrap), `--max-lines N` lines per symbol
  list before `+N more` (`0` = show everything), `--max-syms N` hard cap
- `--oneline` headers only, `--ascii`, `--color never`
- `--narrow auto|always|never` one column per lane (auto when lanes would take
  over a third of the width)
- `--hub N` files used by more than N files get no lane, to stop "utility pipe
  explosion". Lanes are also capped so ~60 columns are left for text; the
  dependencies they would have carried are still listed under `uses`.
- `--tests`, `--exclude GLOB`

## How it works (first draft)

1. **List files** (`git ls-files` if available, else a walk skipping
   `node_modules`, `vendor`, `target`, hidden dirs, …).
2. **Lex** each file with a per-language spec ([lang.go](lang.go)): comments and
   string contents are blanked (offsets preserved), then regex rules pull out
   top-level definitions, import specs and every identifier.
3. **Resolve imports** to files with small per-language heuristics
   ([resolve.go](resolve.go)): `go.mod` module paths, Python dotted / relative
   imports, JS/TS relative paths + `@/`-style aliases, `#include` (relative then
   suffix match), Rust `mod`/`use crate::/super::/self::`, Java/Kotlin dotted
   imports.
4. **Link**: each identifier is matched against symbols defined in the files a
   file can see — direct imports, transitive C headers *and their same-stem
   `.c`/`.cpp`* (so `main.c → server.c` shows up, not just `server.h`),
   same-directory siblings for package-scoped languages (Go, Java, Kotlin,
   Odin), or the whole project for namespace languages (C#, Ruby). Go
   visibility (capitalisation) is respected. Definitions win over header
   declarations; remaining ties are marked `?`.
5. **Graph** ([graph.go](graph.go)): Tarjan SCC (cycles become `◉` blocks),
   DFS topological order, transitive reduction for the lanes.
6. **Hints** ([hints.go](hints.go)): uses the intra-file symbol graph (which
   local symbols each definition mentions) for single-symbol cycle cuts,
   external-vs-internal gravity, and connected components inside big files.

Languages: Go, Python, JavaScript, TypeScript, C, C++, Rust, Java, Kotlin, C#,
Odin, Zig, Ruby.

## Known limits / next steps

- Lexical only: `x.method()` calls and field names can create false edges when
  names collide; macros that generate definitions are invisible.
- Extraction is regex based. The `Lang` spec is designed so it can be swapped
  for Tree-sitter queries (`@def.*`, `@import`, `@ref`) later without touching
  linking, graph or rendering code.
- Only top-level definitions are symbols (methods are attributed to their
  receiver type).
- `go.mod` says `go 1.26.5`; the code only needs Go ≥ 1.21 and has no
  dependencies.
