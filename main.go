package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

const usage = `tracer — language-agnostic cross-file dependency mapper

Usage:
  tracer [graph] [flags] [dir]        git-log style dependency graph (default)
  tracer list    [flags] [dir]        per-file defines / requires / required-by
  tracer why     [flags] FROM TO [dir] why FROM depends on TO (shortest path + symbols)
  tracer hints   [flags] [dir]        cycle cuts, misplaced symbols, split candidates
  tracer json    [flags] [dir]        machine-readable graph

Files may be given as a path relative to dir or any unique suffix (e.g. codec.c).

Flags:
`

var commands = map[string]bool{"graph": true, "list": true, "why": true, "hints": true, "json": true, "help": true}

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	cmd := "graph"
	if len(args) > 0 && commands[args[0]] {
		cmd, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("tracer", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		tests    = fs.Bool("tests", false, "include test files")
		maxSyms  = fs.Int("max-syms", 0, "hard cap on symbols per list (0 = no cap)")
		maxLines = fs.Int("max-lines", 2, "wrap each symbol list to at most N lines, then '+N more' (0 = all)")
		width    = fs.Int("width", -1, "wrap output to N columns (-1 = terminal width or 120, 0 = never wrap)")
		narrow   = fs.String("narrow", "auto", "one column per lane instead of two: auto|always|never")
		hub      = fs.Int("hub", 6, "files required by more than N files get no lane (0 = off)")
		oneline  = fs.Bool("oneline", false, "graph: only file rows, no edge details")
		ascii    = fs.Bool("ascii", false, "ASCII-only graph glyphs")
		color    = fs.String("color", "auto", "auto|always|never")
		maxBytes = fs.Int64("max-bytes", 2<<20, "skip files larger than this")
		exclude  multiFlag
	)
	fs.Var(&exclude, "exclude", "glob or directory prefix to skip (repeatable)")
	fs.Usage = func() {
		fmt.Fprint(stderr, usage)
		fs.PrintDefaults()
	}

	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			if err == flag.ErrHelp {
				return 0
			}
			return 2
		}
		if fs.NArg() == 0 {
			break
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
	if cmd == "help" {
		fs.Usage()
		return 0
	}

	root := "."
	var whyArgs []string
	switch cmd {
	case "why":
		if len(pos) < 2 || len(pos) > 3 {
			fmt.Fprintln(stderr, "usage: tracer why FROM TO [dir]")
			return 2
		}
		whyArgs = pos[:2]
		if len(pos) == 3 {
			root = pos[2]
		}
	default:
		if len(pos) > 1 {
			fs.Usage()
			return 2
		}
		if len(pos) == 1 {
			root = pos[0]
		}
	}

	useColor := *color == "always"
	if *color == "auto" {
		if f, ok := stdout.(*os.File); ok {
			if st, err := f.Stat(); err == nil && st.Mode()&os.ModeCharDevice != 0 && os.Getenv("NO_COLOR") == "" {
				useColor = true
			}
		}
	}
	w := *width
	if w < 0 {
		w = 120
		if f, ok := stdout.(*os.File); ok {
			if tw := termWidth(f); tw > 0 {
				w = tw
			}
		}
		if w == 120 {
			if c, err := strconv.Atoi(os.Getenv("COLUMNS")); err == nil && c > 0 {
				w = c
			}
		}
	}
	ro := RenderOpts{MaxSyms: *maxSyms, MaxLines: *maxLines, Width: w, Narrow: *narrow, Hub: *hub,
		OneLine: *oneline, style: style{color: useColor, ascii: *ascii}}

	p, err := Load(root, Options{Tests: *tests, Exclude: exclude, MaxBytes: *maxBytes})
	if err != nil {
		fmt.Fprintln(stderr, "tracer:", err)
		return 1
	}
	if len(p.Files) == 0 {
		fmt.Fprintln(stderr, "tracer: no supported source files found in", root)
		return 1
	}
	g := BuildGraph(p)

	switch cmd {
	case "graph":
		RenderGraph(stdout, p, g, ro)
	case "list":
		RenderList(stdout, p, ro)
	case "hints":
		RenderHints(stdout, p, g, ro)
	case "json":
		if err := RenderJSON(stdout, p, g); err != nil {
			fmt.Fprintln(stderr, "tracer:", err)
			return 1
		}
	case "why":
		var fs [2]*File
		for i, q := range whyArgs {
			m := p.find(q)
			switch len(m) {
			case 0:
				fmt.Fprintf(stderr, "tracer: no file matches %q\n", q)
				return 1
			case 1:
				fs[i] = m[0]
			default:
				fmt.Fprintf(stderr, "tracer: %q is ambiguous:\n", q)
				for _, f := range m {
					fmt.Fprintln(stderr, "  "+f.Path)
				}
				return 1
			}
		}
		if !RenderWhy(stdout, p, fs[0], fs[1], ro) {
			return 1
		}
	}
	return 0
}
