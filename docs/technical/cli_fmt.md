# Formatter (`cmd/jennifer/fmt.go`)

`jennifer fmt [-w|-l] <file.j>...` rewrites Jennifer source into the one canonical
style defined in [../user-guide/style-guide.md](../user-guide/style-guide.md).
By default it prints the result to **stdout**; `-w` (or `--write`) rewrites the
named files in place; `-l` (or `--check`, `--list`) checks without rewriting.
A file argument of `-` reads the source from stdin (stdout mode only):

```sh
jennifer fmt prog.j            # preview the formatted source on stdout
jennifer fmt prog.j > out.j    # or redirect it (pipe to `sponge`, an editor, ...)
jennifer fmt -w prog.j         # rewrite prog.j in place
jennifer fmt -w a.j b.j        # rewrite several named files in place
jennifer fmt --check src/*.j   # list files that are not formatted; exit non-zero
```

`-w` skips a file whose content is already canonical (no needless mtime churn)
and preserves each file's mode; it prints `formatted <path>` to stderr for each
file it changes. Sending several files to stdout without `-w` is refused as
ambiguous.

`-l` / `--check` is the non-mutating **gate** mode: it writes the path of each file
whose canonical form differs to **stdout**, one per line, mutates nothing, and
sets the exit code to `0` (all formatted) / `1` (some need formatting) / `2` (a
read or lex error) - the same `0`/`1`/`2` split `jennifer lint` uses, so a
combined `fmt --check` + `lint` CI gate reads uniformly. It is mutually exclusive
with `-w`. There is no `-i` synonym and there are no style options: like
`gofmt`, the formatter is opinionated by design, so a whole codebase reads the
same and diffs stay minimal.

Exit codes outside `--check`: `0` success, `1` a read or lex error, a refused
read-only file or a failed write, `2` a usage error.

The write is careful about what it touches:

- **Atomic + verified.** The formatted text is written to a temp file in the same
  directory and `rename`d over the original, so a crash or a full disk can never
  leave a truncated source. Before that rename, `fmt` re-lexes its own output and
  refuses to write if the non-trivia token stream (values *and* surface spellings)
  differs from the input - a runtime guarantee that a format only ever changes
  whitespace, never a program. The same check guards the stdout output.
- **A newer text is kept.** If the file changes on disk after `fmt` read it (an
  editor saved it), it is left as it is, with exit 1. `jennifer fix -w` does the
  same.
- **Symlinks are followed.** `fmt -w link.j` rewrites the link's target and leaves
  `link.j` a symlink (it does not replace the link with a regular file).
- **Read-only files are left alone.** A source with no write permission (`chmod
  -w`) is refused with exit 1, matching `gofmt`; `chmod +w` it to format it.
- **Hard-linked files are left alone.** The rename gives the path a new file, so
  its other links would keep the old text; such a file is refused with exit 1.
- **Owner, group, ACL and attributes are kept.** The new file gets the old one's
  owner and group (Unix) and its ACL, `user.` extended attributes and SELinux
  label (Linux). When one other than the label cannot be set (a file of another
  user, without the right to give it away), the file is left as it is, with
  exit 1.
- **Line endings.** The output uses LF; a CRLF file is rewritten with LF endings,
  comments included (Jennifer source is LF). An empty file stays empty.
- **Output errors.** A failed write to stdout (a full disk) exits 2, as it does
  for `tokens`, `ast`, `lint`, `profile`, `test` and `version`. A closed pipe
  (`jennifer fmt x.j | head`) ends the process with SIGPIPE, as for any Unix
  tool.

## Selecting files: use the shell

`fmt` formats exactly the files you name; it does **no** globbing or directory
walking of its own (a directory argument is a usage error, exit 2). Selecting
files is the shell's job. A filemask works flat, and recursively via `**`:

```sh
# bash / zsh
jennifer fmt -w src/*.j                 # flat: every .j in src/
shopt -s globstar                       # bash: enable ** (zsh has it on)
jennifer fmt -w src/**/*.j              # recursive: every .j under src/
jennifer fmt -w src/**/http*.j          # recursive filemask

# fish (** is recursive by default, no setup)
jennifer fmt -w src/**.j                # recursive: every .j under src/
jennifer fmt -w src/**/http*.j          # recursive filemask
```

For anything the glob can't express, pipe from `find`:
`find src -name '*.j' | xargs jennifer fmt -w`.

## Before / after

One pass fixes spacing, indentation, brace placement and statement splitting,
and keeps parentheses, comments and imports:

```jennifer
use io;import "helpers.j" as h;
# greet the world
def   x as int init 21 ;
if($x>0){io.printf("pos\n") ;}else{ io.printf("neg\n");}


def y as int init ($x + 1)*2;   # keep the parens
def z as int init -$x;
for(def i as int init 0;$i<3;$i=$i+1){io.printf("%d\n",$i);}
func add(a as int,b as int){return $a+$b;}
```

becomes:

```jennifer
use io;
import "helpers.j" as h;
# greet the world
def x as int init 21;
if ($x > 0) {
    io.printf("pos\n");
} else {
    io.printf("neg\n");
}

def y as int init ($x + 1) * 2; # keep the parens
def z as int init -$x;
for (def i as int init 0; $i < 3; $i = $i + 1) {
    io.printf("%d\n", $i);
}
func add(a as int, b as int) {
    return $a + $b;
}
```

## What `fmt` normalises

| Aspect          | Canonical form                                                                                                            |
| --------------- | ------------------------------------------------------------------------------------------------------------------------- |
| Statements      | one per line, each terminated by `;` (`use io;import ...;` splits onto two lines).                                         |
| Indentation     | 4 spaces per block level; a `}` dedents *before* it is written, so it lands at the outer level.                            |
| Operator spacing| a single space around binary operators (`$a + $b`, `$x > 0`); **none** around a unary `-` (`-$x`).                         |
| Punctuation     | one space after each `,` and after the `;`s in a `for` header; no space *before* a `;`.                                    |
| Blocks          | `{` follows its header with a space (`if ($c) {`); the body is indented; `}` sits on its own line.                         |
| `else` / `elseif` | cuddle the preceding brace on one line (`} else {`).                                                                     |
| `for` header    | the two `;` stay on the header line (`for (init; cond; step)`), not split across lines.                                    |
| Calls / params  | arguments and parameters get one space after each comma (`add(a as int, b as int)`, `f(a, b)`).                           |
| Literals        | string and number literals keep their exact source spelling (the token's `Raw`): quote style, escapes, interpolation slots, digit separators, base prefixes. `quoteJenniferString` is only the fallback for a token with no `Raw`. |
| Line length     | soft 100-column limit (`maxLineLength`): a long expression breaks after a binary joiner with a hanging indent; a struct / enum / map / list literal that would pass the limit (or has more than `maxInlineElements` members) wraps to one element per line; a too-long `for` header breaks one clause per line; a call that would pass it puts one argument per line, except that a func literal as the last argument hugs the call when the line up to its body's `{` fits (`web.get($app, "/x", func(ctx as web.Context) {` ... `});`), its body always being a block. |
| Blank lines     | a run of blank lines collapses to a single one; blank lines at the start of the file are dropped.                                                                           |

## What `fmt` deliberately preserves

Formatting is layout-only; it never rewrites meaning. Three things are kept
exactly as written:

| Kept as written               | Why                                                                                                                     |
| ----------------------------- | ----------------------------------------------------------------------------------------------------------------------- |
| `import "file.j";` statements | `fmt` works on the token stream *before* preprocessing, so imports are re-emitted, not inlined - the opposite of a splice. |
| User-written parentheses      | `($x + 1) * 2` keeps its grouping; an AST-based formatter would erase parens the grammar makes redundant.                 |
| Comments (and blank lines)    | `#` and nesting `/* */` comments survive as trivia: a leading comment stays on its own line, a trailing one stays on the same line. |

## How it works

`fmt` is **token-level, not AST-level**: it walks the lexer's token stream,
not the parsed tree. That is what keeps imports and parentheses:

- **`import` survives.** The preprocessor consumes file imports before the
  parser sees them; an AST formatter would inline every one. The token walker
  sees `IMPORT` tokens unchanged and re-emits them.
- **User parens survive.** The AST records grouping only through nesting, so
  redundant parens vanish. A token walker preserves `LPAREN` / `RPAREN` exactly.

`formatTokens(tokens)` drives a small state machine (`fmtState`): for each token
it computes the separator (`writeSeparator` - none, a space, or a
newline-plus-indent) and then writes the token's canonical spelling
(`writeToken`). The key state fields:

| Field              | Role                                                                                                     |
| ------------------ | -------------------------------------------------------------------------------------------------------- |
| `indent`           | current block depth; bumps on `{`, drops on `}` (the closing brace dedents before it is written).        |
| `prevIsOperand`    | answers "is the next `-` binary or unary?" - flipped by `isOperandToken` after every emit.               |
| `prevIsUnaryMinus` | suppresses the right-side space after a `-` that was ruled unary, so `-$x` stays tight.                   |
| `wrapStack`        | one frame per open `(` / `[` / `{`: whether that container wraps, and (`forHeader`) whether it is a `for (...; ...; ...)` header, so `insideForHeader` is an O(1) read that keeps the two `;`s on the header line. |

Comments and blank lines flow through the same machine: the lexer emits them as
trivia tokens, and `emitTrivia` writes them in place without disturbing the
surrounding state (leading comments on their own line at the current indent,
trailing same-line comments inline, a `/* */` after a statement as a `#` one,
blank-line runs collapsed to one; block comments may nest).

Part of the [CLI reference](cli.md).
