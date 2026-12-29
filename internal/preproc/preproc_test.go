// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package preproc

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/lexer"
	"jennifer-lang.dev/jennifer/internal/limits"
)

// tokenTypes returns the type slice for comparison.
func tokenTypes(toks []lexer.Token) []lexer.TokenType {
	out := make([]lexer.TokenType, len(toks))
	for i, t := range toks {
		out[i] = t.Type
	}
	return out
}

func typesEqual(a, b []lexer.TokenType) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// writeTmp returns the directory and creates `files` (name -> content) within it.
func writeTmp(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	return dir
}

func TestPassesThroughLibraryImports(t *testing.T) {
	src := `use io; func app() { io.printf(1); }`
	toks, err := lexer.Tokenize(src)
	if err != nil {
		t.Fatalf("lex: %v", err)
	}
	out, err := Process(toks, "", "")
	if err != nil {
		t.Fatalf("preproc: %v", err)
	}
	if !typesEqual(tokenTypes(toks), tokenTypes(out)) {
		t.Errorf("library import was rewritten unexpectedly")
	}
}

func TestFileIncludeSplices(t *testing.T) {
	dir := writeTmp(t, map[string]string{
		"helpers.j": `def bonus as int init 7;`,
		"main.j":    `func app() { include "helpers.j"; io.printf($bonus); }`,
	})
	mainPath := filepath.Join(dir, "main.j")
	src, _ := os.ReadFile(mainPath)
	toks, err := lexer.TokenizeWithFile(string(src), mainPath)
	if err != nil {
		t.Fatalf("lex: %v", err)
	}
	out, err := Process(toks, dir, mainPath)
	if err != nil {
		t.Fatalf("preproc: %v", err)
	}
	// We expect: func app ( ) { def bonus as int init 7 ; io.printf ( $bonus ) ; } EOF
	// (`io.printf` is `IDENT DOT IDENT` after the namespace migration.)
	wantTypes := []lexer.TokenType{
		lexer.TOKEN_FUNC, lexer.TOKEN_IDENT, lexer.TOKEN_LPAREN, lexer.TOKEN_RPAREN, lexer.TOKEN_LBRACE,
		lexer.TOKEN_DEFINE, lexer.TOKEN_IDENT, lexer.TOKEN_AS, lexer.TOKEN_INT_TYPE, lexer.TOKEN_INIT, lexer.TOKEN_INT, lexer.TOKEN_SEMI,
		lexer.TOKEN_IDENT, lexer.TOKEN_DOT, lexer.TOKEN_IDENT, lexer.TOKEN_LPAREN, lexer.TOKEN_VARREF, lexer.TOKEN_RPAREN, lexer.TOKEN_SEMI,
		lexer.TOKEN_RBRACE, lexer.TOKEN_EOF,
	}
	if !typesEqual(tokenTypes(out), wantTypes) {
		t.Errorf("after splice, types:\n got: %v\nwant: %v", tokenTypes(out), wantTypes)
	}
}

// Trivia (comments, blank lines) inside an INCLUDED file must be stripped the
// same as in the top-level file, so a nested `include /* note */ "x.j";` (or a
// comment before a statement) does not break the include recognizer one level
// deep.
func TestIncludedFileTriviaStripped(t *testing.T) {
	dir := writeTmp(t, map[string]string{
		"leaf.j": `def leaf as int init 3;`,
		"mid.j": `# a comment before an include
		include /* pinned */ "leaf.j";
		def mid as int init 4;`,
		"main.j": `func app() { include "mid.j"; io.printf($leaf); io.printf($mid); }`,
	})
	mainPath := filepath.Join(dir, "main.j")
	src, _ := os.ReadFile(mainPath)
	toks, err := lexer.TokenizeWithFile(string(src), mainPath)
	if err != nil {
		t.Fatalf("lex: %v", err)
	}
	out, err := Process(toks, dir, mainPath)
	if err != nil {
		t.Fatalf("preproc: %v", err)
	}
	// No trivia tokens should survive in the spliced output.
	for _, tk := range out {
		switch tk.Type {
		case lexer.TOKEN_COMMENT_LINE, lexer.TOKEN_COMMENT_BLOCK, lexer.TOKEN_BLANK_LINE:
			t.Errorf("trivia token %v survived the splice", tk.Type)
		}
	}
}

func TestNestedFileImports(t *testing.T) {
	dir := writeTmp(t, map[string]string{
		"a.j":    `def a as int init 1;`,
		"b.j":    `include "a.j"; def b as int init 2;`,
		"main.j": `func app() { include "b.j"; io.printf($a + $b); }`,
	})
	mainPath := filepath.Join(dir, "main.j")
	src, _ := os.ReadFile(mainPath)
	toks, _ := lexer.TokenizeWithFile(string(src), mainPath)
	out, err := Process(toks, dir, mainPath)
	if err != nil {
		t.Fatalf("preproc: %v", err)
	}
	// Two DEFINE tokens (one each from a.j and b.j) and one FUNC (for app).
	defineCount := 0
	funcCount := 0
	varrefs := []string{}
	for _, tk := range out {
		switch tk.Type {
		case lexer.TOKEN_DEFINE:
			defineCount++
		case lexer.TOKEN_FUNC:
			funcCount++
		case lexer.TOKEN_VARREF:
			varrefs = append(varrefs, tk.Lexeme)
		}
	}
	if defineCount != 2 {
		t.Errorf("got %d DEFINE tokens, want 2", defineCount)
	}
	if funcCount != 1 {
		t.Errorf("got %d FUNC tokens, want 1", funcCount)
	}
	// Only the use sites carry $; defs use bare IDENT.
	wantVarrefs := []string{"a", "b"}
	if len(varrefs) != len(wantVarrefs) {
		t.Fatalf("got varrefs %v, want %v", varrefs, wantVarrefs)
	}
	for i := range varrefs {
		if varrefs[i] != wantVarrefs[i] {
			t.Errorf("varref %d: got %q, want %q", i, varrefs[i], wantVarrefs[i])
		}
	}
}

func TestDetectsCircularImport(t *testing.T) {
	dir := writeTmp(t, map[string]string{
		"a.j":    `include "b.j"; def a as int init 1;`,
		"b.j":    `include "a.j"; def b as int init 2;`,
		"main.j": `func app() { include "a.j"; }`,
	})
	mainPath := filepath.Join(dir, "main.j")
	src, _ := os.ReadFile(mainPath)
	toks, _ := lexer.TokenizeWithFile(string(src), mainPath)
	_, err := Process(toks, dir, mainPath)
	if err == nil {
		t.Fatal("expected circular-import error, got nil")
	}
	if !strings.Contains(err.Error(), "circular import") {
		t.Errorf("error doesn't mention circular import: %v", err)
	}
}

// A deep *linear* include chain (a -> b -> c -> ...) stays under the token
// budget (each file adds only its own few tokens) but recurses one Go frame per
// level; uncapped it overflows the fixed TinyGo stack. The depth guard turns it
// into a catchable positioned error.
func TestDeepIncludeChainRejected(t *testing.T) {
	files := map[string]string{}
	n := limits.MaxNestingDepth + 5
	for i := 0; i < n; i++ {
		if i < n-1 {
			files[fmt.Sprintf("f%d.j", i)] = fmt.Sprintf("include \"f%d.j\";", i+1)
		} else {
			files[fmt.Sprintf("f%d.j", i)] = "def x as int init 1;"
		}
	}
	dir := writeTmp(t, files)
	mainPath := filepath.Join(dir, "f0.j")
	src, _ := os.ReadFile(mainPath)
	toks, _ := lexer.TokenizeWithFile(string(src), mainPath)
	_, err := Process(toks, dir, mainPath)
	if err == nil || !strings.Contains(err.Error(), "include nesting exceeds") {
		t.Fatalf("expected include-nesting error, got %v", err)
	}
	// A shallow chain still splices fine.
	shallow := writeTmp(t, map[string]string{
		"a.j": `include "b.j";`,
		"b.j": `def v as int init 1;`,
	})
	ap := filepath.Join(shallow, "a.j")
	asrc, _ := os.ReadFile(ap)
	atoks, _ := lexer.TokenizeWithFile(string(asrc), ap)
	if _, err := Process(atoks, shallow, ap); err != nil {
		t.Errorf("shallow include chain should splice, got %v", err)
	}
}

// An include path is a source string literal; a preprocess error must not echo
// it whole (nor the os error that re-embeds the resolved path). The message
// stays bounded.
func TestPreprocErrorPathBounded(t *testing.T) {
	if d := truncPath(strings.Repeat("a", 5000)); len(d) > 300 || !strings.HasSuffix(d, "...") {
		t.Errorf("truncPath not bounded: len=%d", len(d))
	}
	src := `include "` + strings.Repeat("a", 5000) + `.txt";`
	toks, _ := lexer.Tokenize(src)
	_, err := Process(toks, ".", "")
	if err == nil {
		t.Fatal("expected a bad-extension error")
	}
	if n := len(err.Error()); n > 400 {
		t.Errorf("error not bounded: %d bytes", n)
	}
	if c := strings.Count(err.Error(), "a"); c > 400 {
		t.Errorf("error re-echoes the full path (%d a's)", c)
	}
}

// The visited set and cache key on the canonical (symlink-resolved) file, so a
// self-include reached through a symlink alias - two lexical spellings of one
// physical file - is still caught as circular rather than read twice.
func TestSymlinkAliasIsCanonicalized(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.j")
	alias := filepath.Join(dir, "alias.j")
	if err := os.WriteFile(target, []byte(`include "alias.j"; def v as int init 1;`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, alias); err != nil {
		t.Skipf("symlinks unsupported on this host: %v", err)
	}
	src, _ := os.ReadFile(target)
	toks, _ := lexer.TokenizeWithFile(string(src), target)
	_, err := Process(toks, dir, target)
	if err == nil || !strings.Contains(err.Error(), "circular") {
		t.Fatalf("a self-include through a symlink alias must be circular, got %v", err)
	}
}

// An oversized included file is rejected from its stat before the whole file is
// read into memory. The cap is lowered here so the test needn't write a 64 MiB
// file.
func TestOversizedIncludeRejected(t *testing.T) {
	saved := maxSourceBytes
	maxSourceBytes = 64
	defer func() { maxSourceBytes = saved }()

	dir := writeTmp(t, map[string]string{
		"main.j": `include "big.j";`,
		"big.j":  "def v as int init 1; " + strings.Repeat("# padding\n", 50),
	})
	mainPath := filepath.Join(dir, "main.j")
	src, _ := os.ReadFile(mainPath)
	toks, _ := lexer.TokenizeWithFile(string(src), mainPath)
	_, err := Process(toks, dir, mainPath)
	if err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("expected an oversized-file error, got %v", err)
	}
	// A small file still splices.
	dir2 := writeTmp(t, map[string]string{
		"a.j": `include "b.j";`,
		"b.j": `def v as int init 1;`,
	})
	ap := filepath.Join(dir2, "a.j")
	asrc, _ := os.ReadFile(ap)
	atoks, _ := lexer.TokenizeWithFile(string(asrc), ap)
	if _, err := Process(atoks, dir2, ap); err != nil {
		t.Errorf("small include should splice, got %v", err)
	}
}

func TestRejectsNonJExtension(t *testing.T) {
	src := `func app() { include "foo.go"; }`
	toks, _ := lexer.Tokenize(src)
	_, err := Process(toks, ".", "")
	if err == nil {
		t.Fatal("expected error for non-.j import, got nil")
	}
	if !strings.Contains(err.Error(), ".j") {
		t.Errorf("error should mention .j: %v", err)
	}
}

func TestRejectsUnquotedFileSplice(t *testing.T) {
	src := `func app() { include foo.j; }`
	toks, _ := lexer.Tokenize(src)
	_, err := Process(toks, ".", "")
	if err == nil {
		t.Fatal("expected error for unquoted file splice")
	}
	if !strings.Contains(err.Error(), "string literal") {
		t.Errorf("error should suggest string literal: %v", err)
	}
}

func TestRejectsIncludeOfLibraryName(t *testing.T) {
	// `include foo;` (no quoted path) looks like a library import; the
	// preprocessor suggests `use foo;` instead.
	src := `include io; func app() {}`
	toks, _ := lexer.Tokenize(src)
	_, err := Process(toks, ".", "")
	if err == nil {
		t.Fatal("expected error for `include io;`")
	}
	if !strings.Contains(err.Error(), "use io") {
		t.Errorf("error should suggest `use io;`: %v", err)
	}
}

func TestModuleImportPassesThrough(t *testing.T) {
	// `import "x.j" [as NAME];` is a module import: passed through to the
	// parser unchanged (not spliced like `include`, not rejected).
	src := `import "foo.j" as foo; func app() {}`
	toks, _ := lexer.Tokenize(src)
	out, err := Process(toks, ".", "")
	if err != nil {
		t.Fatalf("module import should pass through, got: %v", err)
	}
	if out[0].Type != lexer.TOKEN_IMPORT {
		t.Errorf("import token not preserved: %v", out[0])
	}
}

func TestUnquotedImportRejected(t *testing.T) {
	// `import foo;` (unquoted) is the common mistake - a module path must be
	// a quoted string; a system library uses `use`.
	src := `import foo; func app() {}`
	toks, _ := lexer.Tokenize(src)
	_, err := Process(toks, ".", "")
	if err == nil {
		t.Fatal("expected an error for unquoted `import foo;`")
	}
	if !strings.Contains(err.Error(), "quoted") {
		t.Errorf("error should mention quoting: %v", err)
	}
}

func TestRejectsUseForFile(t *testing.T) {
	src := `use foo.j; func app() {}`
	toks, _ := lexer.Tokenize(src)
	_, err := Process(toks, ".", "")
	if err == nil {
		t.Fatal("expected error for `use foo.j;`")
	}
	if !strings.Contains(err.Error(), `include "foo.j"`) {
		t.Errorf("error should suggest `include \"foo.j\";`: %v", err)
	}
}

func TestMissingFile(t *testing.T) {
	dir := t.TempDir()
	src := `func app() { include "nope.j"; }`
	toks, _ := lexer.Tokenize(src)
	_, err := Process(toks, dir, "")
	if err == nil {
		t.Fatal("expected missing-file error, got nil")
	}
	if !strings.Contains(err.Error(), "cannot read") {
		t.Errorf("error should mention cannot read: %v", err)
	}
}

func TestIncludeAtTopLevel(t *testing.T) {
	dir := writeTmp(t, map[string]string{
		"top.j":  `func helper() { io.printf(1); }`,
		"main.j": `use io; include "top.j"; func app() { helper(); }`,
	})
	mainPath := filepath.Join(dir, "main.j")
	src, _ := os.ReadFile(mainPath)
	toks, _ := lexer.TokenizeWithFile(string(src), mainPath)
	out, err := Process(toks, dir, mainPath)
	if err != nil {
		t.Fatalf("preproc: %v", err)
	}
	// `use io;` is preserved; the file import is spliced and contributes a method def.
	if out[0].Type != lexer.TOKEN_USE || out[1].Lexeme != "io" {
		t.Errorf("first import not preserved: %v %v", out[0], out[1])
	}
}

// TestIncludeExpansionCapRejectsExponential pins the include-expansion guard: a chain where
// each file includes the previous one twice expands exponentially, and must fail
// with a positioned "too large" error rather than exhausting memory. The token
// cache makes reaching the bound fast (in-memory), not N re-reads.
func TestIncludeExpansionCapRejectsExponential(t *testing.T) {
	files := map[string]string{"f0.j": `def x0 as int init 0;`}
	for k := 1; k <= 40; k++ {
		files[fmtName(k)] = `include "` + fmtName(k-1) + `"; include "` + fmtName(k-1) + `";`
	}
	files["main.j"] = `include "f39.j";`
	dir := writeTmp(t, files)
	mainPath := filepath.Join(dir, "main.j")
	src, _ := os.ReadFile(mainPath)
	toks, err := lexer.TokenizeWithFile(string(src), mainPath)
	if err != nil {
		t.Fatalf("lex: %v", err)
	}
	_, err = Process(toks, dir, mainPath)
	if err == nil {
		t.Fatal("exponential include expansion was not rejected")
	}
	if !strings.Contains(err.Error(), "too large") {
		t.Errorf("want an expansion-too-large error, got %v", err)
	}
}

// TestIncludeDiamondStillWorks pins that a legitimate diamond (one file included
// via two paths) still expands - the cap only trips exponential growth.
func TestIncludeDiamondStillWorks(t *testing.T) {
	dir := writeTmp(t, map[string]string{
		"leaf.j": `def leaf as int init 1;`,
		"a.j":    `include "leaf.j"; def a as int init 2;`,
		"b.j":    `include "leaf.j"; def b as int init 3;`,
		"main.j": `include "a.j"; include "b.j";`,
	})
	mainPath := filepath.Join(dir, "main.j")
	src, _ := os.ReadFile(mainPath)
	toks, _ := lexer.TokenizeWithFile(string(src), mainPath)
	if _, err := Process(toks, dir, mainPath); err != nil {
		t.Fatalf("a diamond include should expand fine, got %v", err)
	}
}

func fmtName(k int) string { return "f" + itoa(k) + ".j" }
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

// `include` names a field after `.`, and before `as` or `:` (the parser takes
// keywords as field names there); only a statement-position `include` splices.
func TestIncludeAsFieldName(t *testing.T) {
	for _, src := range []string{
		`def struct S { include as bool };`,
		`def s as S init S{include: true};`,
		`io.printf("%v", $s.include);`,
	} {
		toks, err := lexer.Tokenize(src)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Process(toks, "", ""); err != nil {
			t.Errorf("%s: %v", src, err)
		}
	}
}

// An included file reached through a symlink resolves its own includes next
// to the real file, as a module does.
func TestIncludeThroughSymlinkUsesRealDir(t *testing.T) {
	dir := t.TempDir()
	for _, d := range []string{"a", "b"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "b", "helper.j"), []byte("def const H as int init 7;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b", "real.j"), []byte("include \"helper.j\";\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", "b", "real.j"), filepath.Join(dir, "a", "link.j")); err != nil {
		t.Skip("symlink:", err)
	}
	toks, err := lexer.Tokenize(`include "link.j";`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Process(toks, filepath.Join(dir, "a"), ""); err != nil {
		t.Fatalf("nested include through a symlink: %v", err)
	}
}

// `link/../x.j` is the file next to the link's target, which the OS opens, not
// the one next to the link.
func TestIncludeDotDotAfterSymlink(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "real", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, src := range map[string]string{"x.j": "def const WRONG as int init 1;\n", "real/x.j": "def const RIGHT as int init 2;\n"} {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join("real", "sub"), filepath.Join(dir, "link")); err != nil {
		t.Skip("symlink:", err)
	}
	toks, err := lexer.Tokenize(`include "link/../x.j";`)
	if err != nil {
		t.Fatal(err)
	}
	out, err := Process(toks, dir, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, tok := range out {
		if tok.Lexeme == "RIGHT" {
			return
		}
	}
	t.Error("the include took the file next to the link")
}

// A device reports size 0, so the read itself is bounded too: an include of one
// is refused at the cap instead of filling the memory.
func TestIncludeOfDeviceIsBounded(t *testing.T) {
	if _, err := os.Stat("/dev/zero"); err != nil {
		t.Skip("no /dev/zero")
	}
	saved := maxSourceBytes
	maxSourceBytes = 1 << 16
	defer func() { maxSourceBytes = saved }()
	dir := t.TempDir()
	if err := os.Symlink("/dev/zero", filepath.Join(dir, "z.j")); err != nil {
		t.Skip(err)
	}
	mainPath := filepath.Join(dir, "main.j")
	toks, err := lexer.TokenizeWithFile(`include "z.j";`, mainPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Process(toks, dir, mainPath); err == nil || !strings.Contains(err.Error(), "is too large") {
		t.Fatalf("got %v, want a too-large error", err)
	}
}
