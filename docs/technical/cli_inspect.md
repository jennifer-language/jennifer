# Inspection: `tokens` and `ast`

`cmd/jennifer/dump.go` and `cmd/jennifer/astjson.go` implement two
read-only inspection subcommands over the front of the pipeline: `tokens`
stops after the lexer, `ast` after the parser and scope resolution. They
expose the interpreter's two intermediate representations, for debugging
and teaching.
Both live in the default `jennifer` binary and in `jennifer-tiny-dev`; the
run-only `jennifer-tiny` build stubs them. `-` as the file reads the source
from stdin ([arguments every subcommand shares](cli.md#arguments-every-subcommand-shares)).

The examples below use this three-line program, `snippet.j`:

```jennifer
use io;
def x as int init 41;
io.printf("%d\n", $x + 1);
```

## `tokens` - the lexer's stream

`tokens` runs only the lexer and prints one token per line in
column-aligned `LINE:COL TYPE [lexeme]` form:

```text
$ jennifer tokens snippet.j
1:1   USE
1:5   IDENT     "io"
1:7   SEMI
2:1   DEF
2:5   IDENT     "x"
2:7   AS
2:10  INT_TYPE
2:14  INIT
2:19  INT       "41"
2:21  SEMI
3:1   IDENT     "io"
3:3   DOT
3:4   IDENT     "printf"
3:10  LPAREN
3:11  STRING    "%d\n"
3:17  COMMA
3:19  VARREF    "x"
3:22  PLUS
3:24  INT       "1"
3:25  RPAREN
3:26  SEMI
4:1   EOF
```

Every token records its source
`LINE:COL`. The type keyword `int` scans to its own `INT_TYPE`, distinct
from the `INT` literal `41`; the `$x` use-site is a single `VARREF "x"`
with the sigil already consumed; the stream always ends in `EOF`. Comments and blank-line runs are not dropped: the lexer emits them as
trivia tokens (`COMMENT_LINE`, `COMMENT_BLOCK`, `BLANK_LINE`, and
`COMMENT_SHEBANG` for a line-1 `#!`) so `jennifer fmt` can round-trip them, and
`tokens` prints them too (the parser skips them).

## `ast` - the parsed tree as JSON

`ast` runs lex, preproc, parse and scope resolution (`parser.Resolve`)
and writes the AST as two-space-indented JSON. A resolve error is reported
as `run` would report it, and nothing is dumped. Every node carries `type`,
`file` (the resolved absolute source path; not on `Program`), `line`, `col`,
its source span `startLine`, `startCol`, `endLine`, `endCol`, plus its
node-specific fields:

```text
$ jennifer ast snippet.j
```

```json
{
  "type": "Program",
  "line": 1,
  "col": 1,
  "startLine": 1,
  "startCol": 1,
  "endLine": 4,
  "endCol": 1,
  "imports": [
    {
      "type": "ImportStmt",
      "file": "/work/snippet.j",
      "line": 1,
      "col": 1,
      "startLine": 1,
      "startCol": 1,
      "endLine": 1,
      "endCol": 8,
      "name": "io"
    }
  ],
  "moduleImports": [],
  "structs": [],
  "enums": [],
  "methods": [],
  "topLevel": [
    {
      "type": "DefineStmt",
      "file": "/work/snippet.j",
      "line": 2,
      "col": 1,
      "startLine": 2,
      "startCol": 1,
      "endLine": 2,
      "endCol": 22,
      "isConst": false,
      "exported": false,
      "varName": "x",
      "varType": "int",
      "init": {
        "type": "IntLit",
        "file": "/work/snippet.j",
        "line": 2,
        "col": 19,
        "startLine": 2,
        "startCol": 19,
        "endLine": 2,
        "endCol": 21,
        "value": 41
      }
    },
    {
      "type": "ExprStmt",
      "file": "/work/snippet.j",
      "line": 3,
      "col": 1,
      "startLine": 3,
      "startCol": 1,
      "endLine": 3,
      "endCol": 27,
      "expr": {
        "type": "QualifiedCallExpr",
        "file": "/work/snippet.j",
        "line": 3,
        "col": 1,
        "startLine": 3,
        "startCol": 1,
        "endLine": 3,
        "endCol": 26,
        "prefix": "io",
        "callee": "printf",
        "args": [
          {
            "type": "StringLit",
            "file": "/work/snippet.j",
            "line": 3,
            "col": 11,
            "startLine": 3,
            "startCol": 11,
            "endLine": 3,
            "endCol": 17,
            "value": "%d\n"
          },
          {
            "type": "BinaryExpr",
            "file": "/work/snippet.j",
            "line": 3,
            "col": 19,
            "startLine": 3,
            "startCol": 19,
            "endLine": 3,
            "endCol": 25,
            "op": "+",
            "left": {
              "type": "VarExpr",
              "file": "/work/snippet.j",
              "line": 3,
              "col": 19,
              "startLine": 3,
              "startCol": 19,
              "endLine": 3,
              "endCol": 21,
              "name": "x"
            },
            "right": {
              "type": "IntLit",
              "file": "/work/snippet.j",
              "line": 3,
              "col": 24,
              "startLine": 3,
              "startCol": 24,
              "endLine": 3,
              "endCol": 25,
              "value": 1
            }
          }
        ]
      }
    }
  ]
}
```

| Fields | Meaning |
|---|---|
| `line`, `col` | The position diagnostics report: the node's start, except a suffix's `.`, `[` or `(` (field access, index, slice, call of a value) and a binary expression's left operand's position |
| `startLine`, `startCol` | The node's first character |
| `endLine`, `endCol` | Just past the node's last token (1-based, columns in runes) |
 Because preproc runs before the parse, any
`include`d file is already spliced; `import`ed modules are not loaded (the
interpreter does that at run time). Resolution turns a `when Circle(c)` arm
into its variant / binder pattern. The tree is what the interpreter walks: `$x + 1` as a `BinaryExpr`
over a `VarExpr` and an `IntLit`, and `io.printf(...)` as a single
`QualifiedCallExpr` with a `prefix` / `callee` pair.

## Implementation

The JSON emitter is hand-rolled in `astjson.go`'s `emitNode` (a switch
over every concrete AST type). It avoids `encoding/json` because its
reflect-based marshaling is fragile under TinyGo and at odds with the
tagged-union `Value` discipline used elsewhere; a switch over about 50 node
kinds stays readable. Each field-emitter
(`emitStringField`, `emitBoolField`, `emitNodeListField`, etc.) writes
`"key": value,` and the closing `endObj` trims the trailing comma so
the output is valid JSON.

Part of the [CLI reference](cli.md).
