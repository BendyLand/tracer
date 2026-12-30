I just had a neat idea for a coding project, but I'm wondering how viable it is. basically, the idea is some kind of static analysis tool that would be able to read a codebase and essentially see which files depend on each other and why. maybe there could be a feature where it could pull everything out into a cleaner structure and return that as well, but the main idea is identification of cross file dependencies, like type and function definitions and where that source file is required elsewhere (and also what it requires to work). the only reason I'm not sure how viable it is is because of the variance between languages; I'd want one tool that works on most general purpose languages, not to pick one language to deeply analyze (that's what the lsp is anyway). what do you think, feasible or not? 

The core dependency mapper—identifying *which* files depend on each other and *which specific types or functions* create that link—is genuinely feasible as a single, multi-language tool, provided you draw a firm line between **lexical name resolution** and **full type inference**. The automatic code-restructuring half is viable as an architectural *recommendation* engine, though actually rewriting and moving files on disk across languages gets treacherous fast.

GitHub ran into almost this exact problem when building zero-config cross-file code navigation, which led to `tree-sitter-tags` and `stack-graphs`. You don't need to adopt their stack-graph DSL (which can be notoriously tedious to author), because your goal is simpler and much cleaner to build.

### How a Language-Agnostic Architecture Works

Instead of writing deep analyzers per language, you normalize every language into a single language-agnostic intermediate representation (IR) early:

1. **Uniform Parsing via Tree-sitter:** Embed Tree-sitter grammars for your target languages into a single binary. You get fast, fault-tolerant syntax trees across dozens of languages through one C API.
2. **Declarative Extraction Queries (`.scm`):** For each language, write a small Tree-sitter query file capturing three things:
* **Definitions:** Top-level types, structs, classes, enums, functions, and constants (`@def.type`, `@def.fn`).
* **Imports / Includes:** Whatever syntax pulls another module or header into scope (`@import`).
* **References:** Identifier usages in type annotations, struct literals, and function calls (`@ref.type`, `@ref.call`).


3. **Unified Symbol & Edge Graph:** Once extracted, the rest of your tool forgets what language the code came from. Every file becomes a node containing exported/internal symbols, and every matched reference becomes a directed, labeled edge (`file_a.rs -> file_b.rs [uses: Config, parse_header]`).

### The Three Real Friction Points

Syntax extraction is straightforward; **scope and file mapping** are where general-purpose languages quietly diverge. If you design your IR around these three quirks up front, the tool stays cohesive:

* **1-File-1-Module vs. Directory Namespaces vs. Header Splits:**
* Languages like Python, TypeScript, and Rust (mostly) tie modules explicitly to files via import statements.
* Package-scoped languages like Go, Odin, C#, and Java allow multiple files in the same directory or namespace to use each other's types and functions *with zero import statements between them*. Your resolver has to treat "same-directory/namespace siblings" as an implicit shared symbol table so it still catches file-to-file links inside a package.
* C and C++ split declarations (`.h`) from implementations (`.c`/`.cpp`). Syntactically, `main.c` only `#include`s `audio.h`, never `audio.c`. To show the real dependency, your graph needs a pass that links header declarations to the `.c` translation unit that defines their bodies.


* **Import Path Resolution:** Knowing a file says `import { Foo } from "@utils/foo"` or `#include "core/arena.h"` doesn't automatically tell you which file path on disk that maps to. You generally need lightweight per-language path heuristics (checking relative paths, include roots, or basic manifest files like `tsconfig.json` or `go.mod`), or a fallback fuzzy path/symbol matcher when build flags aren't supplied.
* **Free Functions & Types vs. Method Calls (`x.process()`):**
* Explicit type references (`user: Account`, `sizeof(Packet)`), constructors, and free/namespaced function calls (`math.clamp()`) resolve cleanly across files using just imports and symbol tables.
* Method calls on local variables (`handler.run()`) are the hard ceiling of type-free static analysis. Without evaluating types, if five files define a `.run()` method, you only know the type of `handler` if it has an explicit type annotation nearby; otherwise, you either omit ambiguous method edges or mark them as heuristic/possible dependencies. In practice, type usage and direct function/constructor calls already capture the vast majority of structural coupling between files.



### About the "Pull Into a Cleaner Structure" Feature

Separating **analysis/planning** from **file mutation** makes a massive difference here:

* **Highly Viable — Structural Diagnosis & Proposed Layouts:** Once you have a weighted, symbol-labeled directed graph, language-agnostic graph algorithms give you immediate wins. You can run Tarjan's algorithm to pinpoint exact symbols causing circular dependencies ("`a` and `b` cycle *only* because `ErrorKind` lives in `a`"), find "god files" with extreme fan-in/fan-out, or run community-detection/clustering algorithms (like Louvain or min-cut) to output a suggested directory tree showing which files naturally belong together—or which single struct could be extracted into a leaf file to sever a dependency knot.
* **Mostly Infeasible Multi-Language — Automated Refactoring:** Actually moving definitions and rewriting source files across arbitrary languages hits visibility rules (`pub(crate)`, `internal`, C `static` globals, anonymous namespaces), macro hygiene, and external build scripts (`CMakeLists.txt`, `Makefile`, `meson.build`). Doing that reliably turns your lightweight analyzer back into a per-language compiler/LSP project.

Are you picturing this primarily as a CLI tool that outputs queryable reports/graphs (like "why does X depend on Y" and cycle breakdowns), or an interactive explorer where you can drag nodes around to test decoupling ideas?

-----------

yeah no, both of those boundaries are actually completely in line with what I'm picturing. I don't care about types even a little, and I mostly meant identifying *which* things to put *where*, not actually *making* the changes. basically thing of output similar to git log --graph --oneline --all, but more densely packed with things like function names and custom defined types, rather than commits with messages and other metadata. does *that* seem feasible? 

Cutting out type evaluation and automated file rewriting makes this very feasible—and arguably much more useful than existing dependency visualizers, which usually dump unreadable Graphviz SVGs rather than something you can actually scan in a terminal.

At that scope, the front end is essentially a slightly smarter `ctags` built on Tree-sitter: for each file, you extract **top-level definitions** (functions, structs, enums, classes, typedefs), **import/include directives**, and **identifier mentions** inside function bodies and type signatures. Resolving edges is then just intersecting a file's mentions against the exported symbols of its imported modules (plus same-directory siblings for package-scoped languages like Go or Odin, and header-to-implementation pairing for C/C++).

Once you have that graph, the real engineering challenge shifts from language parsing to **1D terminal layout** and **symbol-gravity heuristics**.

### Adapting `git log --graph` to a Codebase

`git`'s column-lane renderer works smoothly on commit history because Git history is a Directed Acyclic Graph (DAG) where almost every node has only one or two parents. Source files violate both assumptions, so a terminal lane allocator needs two specific adaptations to stay dense and readable:

1. **Collapsing Cycles Before Sorting:** Because you cannot topologically sort a graph with circular dependencies, you run Tarjan's Strongly Connected Components (SCC) pass first. Files locked in a mutual cycle get grouped into an explicit cluster block (with back-edges marked inline), allowing the outer graph to stream cleanly top-to-bottom from entry points down to leaf modules.
2. **Taming "Utility Pipe Explosion":** In Git, a commit rarely has 35 parents; in a codebase, a core `types` or `alloc` file might be imported by nearly everything. If every file holds open a vertical `|` lane all the way down to a shared leaf file, your left margin balloons into 30 parallel pipes. You can keep the lanes tight by either applying **transitive reduction** (hiding redundant pass-through pipes when `A -> B -> C` already implies reachability) or collapsing high-fan-in leaf files into inline tags while reserving vertical lanes for structural spine dependencies.

A dense `--graph` output could end up looking something like this:

```text
* src/main.c               [defs: main]
|\
| * src/net/server.c       [defs: Server, serve_loop, accept_ peer]
| |\                        <- main uses: Server, serve_loop
| | * src/net/codec.c      [defs: Frame, encode_frame, decode_frame, CrcTable]
| |/                        <- server uses: Frame, decode_frame
|/|                         !! CYCLE w/ server.c (codec uses: accept_peer)
* | src/cli/args.c         [defs: CliFlags, parse_args]
 \|                         <- main uses: CliFlags, parse_args
  * src/core/str.c         [defs: StrSlice, str_eq, str_split]
                            <- server, codec, args use: StrSlice, str_eq

```

### Identifying "What Goes Where" Purely Lexically

Even without type checking, if you record **intra-file** mentions alongside **inter-file** mentions (tracking whether `fn A` mentions `struct B` inside the *same* file), you get a two-tier graph: a symbol graph nested inside a file graph. That unlocks surprisingly sharp restructuring hints using basic graph math:

* **Pinpointing Single-Symbol Cycle Cuts:** When two or three files form a cycle, it is frequently caused by one misplaced enum, error struct, or helper function. If `File A` and `File B` import each other, and `B` only references `PacketHeader` from `A`—while `PacketHeader` references nothing else inside `A`—your tool can directly print: `move PacketHeader: A -> B (or new leaf) breaks cycle`.
* **External vs. Internal Gravity (Orphaned Definitions):** For every top-level symbol, you can compare how many siblings in its *own* file reference it (internal degree) versus how many *other* files reference it (external degree). If `CrcTable` sits in `codec.c` with zero internal coupling to the rest of `codec.c`, yet three storage files import `codec.c` solely to get `CrcTable`, its external gravity outranks its internal gravity—making it an obvious candidate to extract or relocate.
* **Dead-Weight Splits ("God Files"):** Running connected-components *inside* a single large file often reveals two or three completely disjoint islands of structs and functions that share zero symbols with each other and serve totally different callers upstream. Flagging those islands gives you clean, low-risk file splits immediately.

### Where Heuristics Need Guardrails

Because it relies on lexical identifier matching without full semantic resolution, two edge cases are worth surfacing honestly in the UI rather than hiding:

* **Common Symbol Collisions:** Generic names like `Config`, `Error`, `init`, or `parse` appear in multiple modules. Scoping matches strictly to files reachable through a file's explicit imports/includes removes most false positives; in C or C++ (where `#include` chains transitively pull in headers of headers), distinguishing direct includes from transitive ones keeps false edges down.
* **Preprocessor & Macro Generation:** Heavy C macros (`DEFINE_VEC(int)`) or dynamic re-exports can hide symbol definitions from Tree-sitter queries, leaving occasional unresolved identifiers that simply won't produce an edge.

Would you want the default view to treat **files** as the primary graph rows (with connecting symbols packed onto the edges like above), or have a mode where **individual functions and types** are the graph nodes themselves?


