// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo || tinygo_devtools

package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"jennifer-lang.dev/jennifer/internal/lexer"
	"jennifer-lang.dev/jennifer/internal/module"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/preproc"
)

// printDevUsage lists the development subcommands in the top-level usage
// text. Build-tag split (paired with the stub in devtools_tinygo.go) so the
// constrained TinyGo build, which omits these subcommands, doesn't advertise
// commands it will only reject. jennifer-tiny-dev (the `tinygo_devtools`
// build) lists them, but not serve: printServeUsage comes from serve.go or
// serve_tinygo.go.
func printDevUsage(w io.Writer) {
	fmt.Fprintln(w, "  jennifer tokens <file>   dump the lexer's token stream")
	fmt.Fprintln(w, "  jennifer ast <file>      dump the parsed AST as JSON")
	fmt.Fprintln(w, "  jennifer fmt [-w|-l] <file>...  format source (stdout; -w/--write rewrites in place; -l/--check lists unformatted files)")
	fmt.Fprintln(w, "  jennifer lint <file>...  report compile-legal but suspect patterns")
	fmt.Fprintln(w, "  jennifer fix [-w] <path>...  rewrite uses of deprecated APIs (diff; -w writes)")
	fmt.Fprintln(w, "  jennifer lsp             language server on stdin / stdout, for editors")
	fmt.Fprintln(w, "  jennifer doc [--index FILE] <name>  print a symbol (strings.split) or a library's / module's surface (csv)")
	fmt.Fprintln(w, "  jennifer doc --json      dump the libraries' symbols (signatures, summaries) as JSON")
	fmt.Fprintln(w, "  jennifer profile <file>  run with the evaluator instrumented; write a profile")
	fmt.Fprintln(w, "  jennifer debug <file>    run under the debugger: breakpoints, stepping, print")
	fmt.Fprintln(w, "  jennifer test <file>     discover and run the file's test functions")
	printServeUsage(w)
}

// loadProgramSource opens a Jennifer source from `path` (or stdin if path is
// "-"), returning the source text, the absolute path (or "<stdin>"), and the
// base directory used to resolve relative file imports. Errors are written to
// stderr; on failure the caller exits non-zero.
func loadProgramSource(path string) (src, label, absPath, baseDir string, ok bool) {
	if path == "-" {
		bytes, err := readSource("-")
		if err != nil {
			fmt.Fprintf(os.Stderr, "jennifer: %v\n", err)
			return "", "", "", "", false
		}
		cwd, err := os.Getwd()
		if err != nil {
			fmt.Fprintf(os.Stderr, "jennifer: %v\n", err)
			return "", "", "", "", false
		}
		return string(bytes), "<stdin>", "<stdin>", cwd, true
	}
	bytes, err := readSource(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "jennifer: %v\n", err)
		return "", "", "", "", false
	}
	if !sourceExtensionOK(path, string(bytes)) {
		fmt.Fprintf(os.Stderr, "jennifer: source file must have a .j extension or a `#!` shebang line, got %q\n", path)
		return "", "", "", "", false
	}
	// Resolve the entry path's symlinks so local imports / includes resolve
	// against the real file's directory (the same canonicalization imported
	// modules already get); the label stays the invocation path.
	abs := module.RealPath(path)
	return string(bytes), path, abs, filepath.Dir(abs), true
}

// dumpTokens prints the lexer's output for path, one token per line, in a
// column-aligned `LINE:COL TYPE [lexeme]` format. Imports are not expanded -
// the user sees the raw stream the lexer produced from the file as written.
func dumpTokens(path string) int {
	if isHelpFlag(path) {
		fmt.Fprintln(stdout, "usage: jennifer tokens <file.j | ->")
		fmt.Fprintln(stdout)
		fmt.Fprintln(stdout, "Print the lexer's tokens, one per line: LINE:COL TYPE [lexeme]. Includes")
		fmt.Fprintln(stdout, "and imports are not expanded. `-` reads the source from stdin.")
		return 0
	}
	src, label, absPath, _, ok := loadProgramSource(path)
	if !ok {
		return 1
	}
	tokens, err := lexer.TokenizeWithFile(src, absPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %s\n", label, err.Error())
		printErrorContext(src, absPath, err)
		return 1
	}
	// Compute column widths so the output aligns even with multi-line files
	// whose later tokens have larger line/col numbers.
	maxPos := 0
	maxType := 0
	for _, t := range tokens {
		p := fmt.Sprintf("%d:%d", t.Line, t.Col)
		if len(p) > maxPos {
			maxPos = len(p)
		}
		if n := len(t.Type.String()); n > maxType {
			maxType = n
		}
	}
	for _, t := range tokens {
		pos := fmt.Sprintf("%d:%d", t.Line, t.Col)
		// Show the lexeme when present and meaningful. EOF, punctuation, and
		// keyword tokens carry redundant or empty lexemes; the type name
		// alone is clearer. IDENT / VARREF / STRING / INT / FLOAT are the
		// kinds where the payload matters.
		switch t.Type {
		case lexer.TOKEN_IDENT, lexer.TOKEN_VARREF,
			lexer.TOKEN_STRING, lexer.TOKEN_INT, lexer.TOKEN_FLOAT:
			fmt.Fprintf(stdout, "%-*s  %-*s  %q\n", maxPos, pos, maxType, t.Type.String(), t.Lexeme)
		default:
			fmt.Fprintf(stdout, "%-*s  %s\n", maxPos, pos, t.Type.String())
		}
	}
	return 0
}

// dumpAST prints the parsed (post-preprocessing) AST as JSON with two-space
// indentation. The emitter is hand-rolled rather than using `encoding/json`
// for TinyGo safety: TinyGo's encoding/json relies on reflect, which we
// avoid everywhere else in this codebase for the same reason.
func dumpAST(path string) int {
	if isHelpFlag(path) {
		fmt.Fprintln(stdout, "usage: jennifer ast <file.j | ->")
		fmt.Fprintln(stdout)
		fmt.Fprintln(stdout, "Print the parsed program, includes spliced in, as JSON; each node carries")
		fmt.Fprintln(stdout, "startLine, startCol, endLine and endCol. `-` reads the source from stdin.")
		return 0
	}
	src, label, absPath, baseDir, ok := loadProgramSource(path)
	if !ok {
		return 1
	}
	tokens, err := lexer.TokenizeWithFile(src, absPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %s\n", label, err.Error())
		printErrorContext(src, absPath, err)
		return 1
	}
	tokens, err = preproc.Process(tokens, baseDir, absPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %s\n", label, err.Error())
		printErrorContext(src, absPath, err)
		return 1
	}
	prog, err := parser.ParseTokens(tokens)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %s\n", label, err.Error())
		printErrorContext(src, absPath, err)
		return 1
	}
	// Run scope analysis before emitting: it is what turns a `when Circle(c)`
	// arm from a bare CallExpr into the variant/bind pattern the dump reports,
	// and what fills in the Depth/Slot coordinates. A resolve error is the same
	// error `run` would give, so surface it rather than dumping a half-analysed
	// tree.
	if err := parser.Resolve(prog); err != nil {
		fmt.Fprintf(os.Stderr, "%s: %s\n", label, err.Error())
		printErrorContext(src, absPath, err)
		return 1
	}
	var b bytes.Buffer
	emitNode(&b, prog, 0)
	b.WriteByte('\n')
	io.WriteString(stdout, b.String())
	return 0
}
