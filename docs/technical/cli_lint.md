# Linter (`cmd/jennifer/lint.go`, `internal/lint`)

`jennifer lint <file.j>...` reports patterns that are compile-legal but
stylistically or semantically suspect - the slot between `fmt` (which
normalises lexical shape) and the parser (which rejects the outright
illegal). The checks live in `internal/lint`; the subcommand in
`cmd/jennifer/lint.go` wraps them with file I/O, config resolution, and
output rendering. `-h` / `--help` prints the usage, `-` lints stdin, and a
valued flag takes `--flag=VALUE` or `--flag VALUE`
([arguments every subcommand shares](cli.md#arguments-every-subcommand-shares)).

## Check IDs

Each check has a stable ID, so suppression and configuration stay portable
and greppable. The leading digit is the group: **L0nn** source errors (the file doesn't parse, or a
directive is malformed), **L1nn** correctness, **L2nn** complexity and
style, **L3nn** API lifecycle.

| ID     | Check                       | Severity | Flags                                                              |
| ------ | --------------------------- | -------- | ------------------------------------------------------------------ |
| `L001` | lex-error                   | error    | the source could not be tokenized                                  |
| `L002` | parse-error                 | error    | the source could not be parsed                                     |
| `L003` | preproc-error               | error    | an `include` could not be spliced                                  |
| `L004` | invalid-directive           | error    | a malformed or unknown-ID `# lint-disable` comment                 |
| `L101` | unused-local                | warning  | a local `def` binding never read (skips spawn-body declarations)   |
| `L102` | dead-code-after-terminator  | warning  | a statement after `return`/`throw`/`exit`/`break`/`continue`       |
| `L103` | empty-catch                 | warning  | a `catch` block with no body                                       |
| `L104` | throw-non-error             | warning  | a `throw` whose value isn't statically Error-shaped: `Error` or a struct with `kind` and `message` string fields (of this file or a loaded imported module; a literal of an unloaded module's struct passes when it names both) - its literal, a variable / parameter of its type, a catch binding (a rethrow passes on whatever was caught), a call to a same-file function that always returns one (every `return` is one of these or such a call, and the body cannot fall off its end), or a call whose declared return type (`func f() as T`) is such a struct, or `Error`, a function of the file or an export of a loaded imported module (`throw s3.errorOf($r);`); a field or element whose static type is one (`throw $r.err;`). A call to a function the file does not define is not reported: L107 does that, or the file is a fragment whose including file defines it |
| `L105` | constant-condition          | warning  | `if (true)`, `while (true)` with no escape, `if ($x == $x)`, ...   |
| `L106` | unused-import               | warning  | a `use` / `import` whose namespace is never referenced (call, constant, value, or type; a type may name a module by its file stem under another alias) |
| `L107` | undefined-call              | warning  | an unqualified `foo(...)` whose name is not a defined function (the call analogue of L002; namespaced / `$f()` calls excluded) |
| `L108` | undefined-name              | warning  | an unqualified bare name read where nothing by that name is defined anywhere: a constant (`MISSING_CONSTANT`), or a function used as a value (`Table{ greet: greetingOf }`); a bare variable / parameter name gets a "did you mean `$x`?" hint. The bare-name analogue of L107; `ns.NAME` and `match` arm heads / pattern binders excluded |
| `L109` | call-arity                  | warning  | a call with the wrong argument count to a same-file function (also a spread list in the wrong place or into a function without a variadic parameter), an imported module's exported function (`alias.fn(...)`), or a library builtin (optional / variadic counts from its `libsig` signature); func-value calls excluded |
| `L110` | argument-type               | warning  | a call argument whose static type certainly differs from the parameter's - a same-file function's, an imported module's exported function's, or a library builtin's signature; arguments of unknown type (a user function's result, a func-value call, a catch binding - it holds whatever was thrown, an `Error` or a module's error struct) are skipped |
| `L111` | binding-type                | warning  | a value whose static type certainly differs from the declared type of where it is stored: a `def ... init`, a `$x = ...`, a struct field write or literal field, a list / map element write, a `$xs[] = ...` append |
| `L112` | undeclared-namespace        | warning  | a `ns.name` reference or a written type `ns.T` (nested ones too: `func() as ns.T`) whose namespace has no `use` / `import` (the inverse of L106; local enum / struct type prefixes and a module's file stem excluded) |
| `L113` | struct-literal-fields       | warning  | a struct / enum-variant literal - of a same-file type, or an imported module's exported one (`alias.T{...}`, `alias.E.V{...}`) - naming a field the type lacks, leaving out one without a default, or naming an unknown variant (library types are checked at load by `run`; a struct of a module in the system module dir may leave fields out, so only its unknown fields are reported) |
| `L114` | unknown-member              | warning  | a `ns.name` naming a function, constant, or type that its library does not register (`time.millis(10)`, `math.PII`, `def t as time.Tme`) or its imported module does not export (unknown, or private to it), in an expression or any written type, nested ones included (`func(m.Q) as m.P`), with a "did you mean" hint for a near miss; a surface that is not available is skipped |
| `L115` | unknown-library             | warning  | a `use NAME;` naming a library the build does not install (`use strngs;`, `use core;`), with a "did you mean" hint for a near miss; skipped when no library list is supplied |
| `L116` | literal-interpolation-slot  | warning  | a `{expr}` string slot whose whole expression is a literal (a string, raw string, number, `true` / `false` / `null`). Never needed, and nearly always a brace-quoting accident: `["{", "}"]` lexes as ONE cooked string whose slot holds `", "`, so the list has one element. The fix is a raw `'{'` or the escape `"\{"` |
| `L117` | printf-format               | warning  | a string-literal `io.printf` / `sprintf` / `eprintf` format that printf would refuse when the line runs, parsed by printf's own parser: a malformed verb or modifier (`%-20s`, `%x`, `%d|prec=2`, `%d|base=3`, a repeated modifier, a dangling `%`), a verb count other than the value count, a value whose static type its verb does not take (`%d` of a string). A format that is not a literal is not checked |
| `L118` | missing-return-type         | info     | an exported function that declares no return type (`func f(...) as T`, or `as null`): the public surface of a module or deck is typed first. Info, so a gate keeps passing while code is typed |
| `L119` | return-tag                  | warning  | a function whose docblock `@return {type}` names another type than its declared return type (spelling compared with whitespace normalised) |
| `L120` | no-effect                   | warning  | an expression statement that is only a name or a literal (`math.sqrt;` where a call was meant, `g;`, `$x;`): it can neither change anything nor throw. An index or operator is not reported, since `$xs[5];` in a `try` provokes a throw on purpose. The parser accepts the statement because the REPL and the debugger print a bare expression's value |
| `L121` | unknown-type                | warning  | a bare type name in a declaration (a function's or func literal's parameter or return, a field, variant field, `def`, element or `func` signature type) that names no struct or enum of the file or what it `include`s, nor `Error`; the interpreter refuses such a program at load. When exactly one imported module exports the name, the message names `alias.T`. A file linted alone that a `.j` file in its directory or the one above `include`s (a deck's `src/topics/`) resolves names through that file's types; an `.inc.j` fragment skips the check |
| `L122` | default-cycle               | error    | a struct or enum variant field whose `init` default builds itself without end: a struct or variant literal in it leaves out a field whose own default (or, without one, its type's zero value) leads back, as `xs as list of A init [A{}]` on struct `A`. `run` refuses the program at load with the same message; the fix is to give that field in the literal. Reported at each such field; types of other modules are not followed |
| `L123` | unknown-field               | warning  | a field access `$v.f`, read or written, where `$v`'s static type is a struct lint knows (same-file, an imported module's exported struct, a library struct, `Error`) and it has no field `f`; `run` throws "has no field" there. A value of unknown type, an enum or an opaque library value is not checked; a field the fix table renames or removes is left to L301 / L302 |
| `L124` | insecure-opt-out            | info     | an `allowInsecure...` option or `skipVerify` set to a literal `true`, in a struct literal or by assignment, so a review sees each security check a program turns off; a value computed at run time is not reported. `# lint-disable: L124` on the line records a deliberate one (a loopback demo server) |
| `L125` | null-call                   | warning  | a call `$f(...)` or `$x.cb(...)` through a func that may be null and that no guard on its path covers; `run` throws `"runtime"` there. See [Null calls (L125)](#null-calls-l125) |
| `L126` | generic-use                 | error    | a [generic function](../user-guide/functions.md#generic-functions) whose body does with a value of a type parameter what its constraint does not allow (`<` without `ordered`), whose type parameter has a type's name, or a call that names type arguments it does not take or need. `run` refuses the program at load with the same message |
| `L127` | bidi-control                | warning  | a Unicode bidirectional control character (U+202A to U+202E, U+2066 to U+2069, U+200E, U+200F, U+061C) anywhere in the source or a file it includes, comments and strings too: it is invisible and can make a line display in another order than it runs in. One finding per line; a string that needs one writes the escape (`"\u202E"`) |
| `L201` | function-too-long           | info     | function body over the statement threshold (default 60)              |
| `L202` | nesting-too-deep            | info     | block nesting over the depth threshold (default 4)                 |
| `L203` | line-too-long               | info     | a source line over the column limit (default 100), in the linted file and in every file it includes, each reported once per run; a comment line that cannot wrap (a Markdown table row, or overflow that is one URL / code span too long for a line of its own) is exempt |
| `L204` | interpolation-slot-too-complex | info  | a call or other non-trivial expression inside a `{expr}` string slot |
| `L205` | accumulator-parameter       | info     | a function that takes, mutates, and returns a `list` / `map` parameter, or grows a struct / `bytes` parameter with `[] =` and returns it (an O(n^2) copy-in / copy-out accumulator); or one that copies a parameter into a local (`def out as T init $p`), grows the local with `[] =`, and returns it. When that `def` is the parameter's last use, the local takes the value without a copy (M30.5) and the shape counts as the first; otherwise it copies on every call and is always reported. The first shape is not reported when the file sees every call and none copies the value: the function is neither exported nor used as a func value, returns an owned value, and each call, recursive ones included, is `$v = f(..., $v, ...)` or `return f(..., $v, ...)` on a function local outside a `try` (the interpreter's move, `MoveArg`), a top-level `$v = f(..., $v, ...)` the interpreter moves (`parser.TopMoves`: nothing the call runs names the global `$v`; lint counts a module call or a callback builtin as running anything, so it may report a call the interpreter moves), or passes a literal of constants (`[]`). A struct whose field is only set (`$c.timeout = $ms`) is the builder idiom and is not flagged. |
| `L301` | deprecation                 | info     | a call to a deprecated builtin (the table in `internal/libsig`), to a module function whose docblock carries `@deprecated` (or either named as a value: `def f as func init m.old;`), or a use of a field of a bundled module's struct or a call shape that the rule table [`jennifer fix`](cli_fix.md) rewrites and marks deprecated, with what to use instead and the removing release; info until the removal, so gates keep passing while code migrates |
| `L302` | removed-api                 | warning  | a call to a removed builtin (the table in `internal/libsig`, with what to use instead), an import of a module removed from the bundle that resolves to nothing (with the deck that replaced it), a call to a removed function of a bundled module, either function named as a value, or a removed call shape: `io.printf` / `sprintf` / `eprintf` with one non-string value, `lists.range(a, b)`, `convert.toString(n, radix)`, and from 0.29.0 the trailing timeouts of `net`, the positional `fs.watch` interval and `os.spawn` options map, positional caps of `compress.unpack` / `images.decode`, the two-argument `xml.decode`, a literal `"tgz"` / `"rsa-sha*"` / `sql` driver alias, a `string` password, the pin-only `gpio` calls, chained `ml` hyper-parameters, `convert.toInt` on a float, and from 0.30.0 every form of the [`jennifer fix`](cli_fix.md) rule table (module functions, struct fields, `channel.len`, the trailing tuning arguments of `net.readAll`, `compress`, `images`, `decimal`), and from 0.32.0 the `xWith` names, the second names and the unit-less duration fields 0.31.0 deprecated, and a function parameter that shares a global's name. The unknown-member (L114), struct-field (L113), arity (L109) and argument-type (L110) checks leave these to it |
| `L303` | invalid-requirement-header  | warning  | a malformed / duplicate / unknown `# pragma-jennifer-*` directive    |
| `L304` | misplaced-requirement-header | error   | a `# pragma-jennifer-*` line after the first statement of the file or of a file it includes: it is no part of the header, and `run` refuses the file at load |

The **L0nn source errors are always on and not user-selectable**: they
are produced by the pipeline (lex / preprocess / parse) or the
suppression pass (`L004`), not by an AST walk, so `--checks` can't enable
or exclude them and they carry a nil `run`. `registry` in `lint.go` marks
every other check `selectable`; `selectableIDs()` is what `--checks`
resolves against, `KnownIDs()` (all IDs) is what directive/config
validation checks against. Adding a check takes the next free number in
its group; a new group (say `L4nn` for a portability family) is a new
leading digit.

## Traversal

The parser exposes no generic visitor, so `internal/lint`
carries two: a flat `walker` (`walk.go`) with list/stmt/expr hooks for
checks that match node shapes (L102/L103/L105/L106/L107/L108/L109/L112/L113/L114/L116/L121/L201/L204 - L106,
L112, L114 and L121 also walk declared types, which the node walker does not visit, to catch a
namespace used only in a type annotation: `eachDeclType` in `typepos.go` yields every written
type, nested ones included; the walker visits struct and variant field defaults as well), and a
scope-aware traversal (`scope.go`) mirroring the resolver's frame model
for the checks that need binding visibility or static types (L101/L104/L110/L111/L117/L301/L302). Both descend
into `SpawnExpr.Body`: a read inside a spawn still marks an outer local
used, but a *declaration* inside a spawn is left unreported. The checks in `internal/lint` run on the parsed AST
and track their own bindings and declared types; they do not read the
resolver's `(Depth, Slot)` annotations. The CLI does run `parser.Resolve`
first (`lintComputeDiags`), so an undefined name, a shadowing, or an enum
`match` error that `run` would refuse surfaces as an `L002` source finding
rather than a clean lint. L202 and L205 walk statements with their own
small recursions (nesting depth, accumulator scan) instead of either
traversal.

L127 and L304 (`sourcetext.go`) read what the parser drops: the source text and
the comment tokens.

The typer keeps the type of each expression while one statement is checked, so
a deeply nested expression is typed once, not once per level.

## Format-honest errors

A lex / preprocess / parse failure does not bail
out to stderr: `lintComputeDiags` turns it into an `L0nn` source
finding that renders in whatever `--format` was asked for, so a
`--format=json` pipeline always receives valid output saying why the file
couldn't be checked. `stripPositionPrefix` peels the `FILE:LINE:COL:`
that the pipeline errors embed, since the finding carries those as
fields.

Lexing and parsing recover (`lexer.TokenizeRecover`,
`parser.ParseAllTokens`; see [Grammar > Error recovery](grammar.md#error-recovery)),
so a broken file reports every error it has, not only the first:

| Finding | Source | How many |
| ------- | ------ | -------- |
| `L001` | lex error | every one; the rest of its line is dropped |
| `L002` | parse error | every one, after resynchronising; then one `too many errors` past 100 (lex and parse errors together) |
| `L003` | preprocess error | the first; it ends the file's findings, after any `L001` |
| `L002` | resolve error | the first, only when the file parsed |

The `L001` and `L002` findings are listed in source order (by file in order
of appearance, then position). The checks run only on a file with no source
error.

```text
broken.j:5:5: error: expected SEMI to terminate define, got IDENT ("io") [L002]
broken.j:6:15: error: expected RPAREN to close call argument list, got SEMI (";") [L002]
```

## Module-overlay splice

Linting a `MODULE_test.j` white-box overlay
splices the sibling `MODULE.j` in front of the test file before parsing -
the same splice `jennifer test` applies (`overlayBaseFor` /
`tokenizeForSplice` / `spliceTokens`) - so the scope analysis
`lintComputeDiags` runs (`parser.Resolve`: undefined names, shadowing,
enum-match binding and exhaustiveness) sees the module's private consts /
structs / enums / functions. Without it the resolver reports false positives
the test run never hits: a `when Variant(bind)` arm over a
module-private enum goes unrecognised, so the bound name reads as an
undefined variable (`L002`). Findings that land in the spliced base module
(or its own includes) are dropped from the overlay's report - they belong
to `lint MODULE.j`, so a module's findings are never double-counted. A file
that is not a `*_test.j` overlay, or whose sibling module is absent, is
linted unchanged.

## Severity and exit code

A finding at or above `SeverityFloor`
(warning) makes the run exit 1; an info-only run exits 0. Exit 2 is
reserved for an invocation failure with no source position - bad flags,
unreadable file, or a bad `--checks` / `.jennifer-lint` - which prints to
stderr. A source error (`L0nn`, severity error) is a finding, so it exits
1, not 2, as with `gofmt -l` / `shellcheck`.

## Suppression

`# lint-disable: L101` (trailing) silences an ID on that
line; `# lint-disable-file: L101, L102` silences file-wide. There is no
blanket disable-all - a directive names IDs, on the line the finding
anchors to (the `func` line for `L201`, the block-introducer line for
`L202`). Because the parser strips comments, `applySuppressions` reads
directives off the raw `lexer.TokenizeWithFile` stream and correlates
them to findings by `file`/`line`. A directive must be its own `#` comment
token, so a line inside a multi-line token cannot carry one; a line directive
therefore also covers every line of a multi-line string or block comment
that **ends** on its line (`'; # lint-disable: L203`), and a directive
standing alone on its line covers the whole block comment (a `/** */`
docblock) that **starts** on the next line. Text inside a docblock is never a
directive (it is documentation, rendered by the docs tooling), so it is not
reported as `L004` either. A line comment may **end** in a directive
(`# long note # lint-disable: L203`, since a comment has no room for a second
comment token); that embedded form counts only when it parses as a line directive, so prose
that mentions a directive stays an ordinary comment rather than an `L004`, and
an embedded `lint-disable-file` is not honoured (a file-wide directive belongs
at the file head). A malformed or unknown-ID directive is
**continue-and-report**: it becomes an `L004` finding, suppresses nothing
(so the finding it meant to silence still surfaces), and the run keeps
going. A doubled marker (`## lint-disable: ...`) is an ordinary comment,
not a directive.

Selection and suppression are independent: `--checks` gates which checks
*run*, then `applySuppressions` filters the findings they produced. So
`--checks=L203` with a `# lint-disable: L203` on one line runs L203
everywhere but silences that one line. Suppression only removes findings,
so the two never conflict.

## Imported modules

`lint` resolves each `import` exactly as `run` does -
relative to the linted file's directory, then the system module dir and any
`-I DIR`, `@` decks under the vendor root - taking the same `--sysmoddir DIR`,
`-I DIR` (repeatable) and `--vendor DIR` flags. A system module dir that does
not exist (`--sysmoddir`, `JENNIFER_SYSMODDIR`) is refused, exit 2, as `run`
refuses it. Each resolved module is parsed
(`loadModuleProgram`, with its own requirement header checked) and handed to the
checks in `Config.Modules`, keyed by the prefix the import binds, so `L109`,
`L110`, `L111`, `L113` and `L114` check a call, literal or type into it against
its **exported** surface (a module's own struct type reads as `alias.T` from the
importing file, a library type it names through its own `use` as the canonical
`lib.T`). A
module that does not resolve or parse is left out silently - `run` reports that -
so the checks stay false-positive-free; an unexported or unknown member of a
loaded module is `L114`. CI passes
`--sysmoddir modules` so the bare imports of the shipped examples resolve.

## Static types (L110 / L111)

`types.go` is a small static typer: it names the type an expression *certainly* has - a literal, a reference
to a binding with a declared type (parameter, `def`, constant, a for-each
iterator over a typed list / map), a field / index / slice of one, an operator
over typed operands (`int + int` is int, a float operand makes float, `/` is
float, a comparison is bool), a struct or enum literal, a range (`list of int`),
a library call whose signature names a single return type, or a call to a
same-file or imported-module function that declares its return type (M30.21) -
and answers "unknown" for everything else, above all an untyped function's
result and a func-value call. An unknown type never produces a finding.
Types compare as the runtime's `MatchesDeclared` does (strict kinds: an `int` is
not a `float`; struct identity by name; a stamped collection's element type must
match), so a finding is a call or store the runtime would reject; a list / map
literal is checked element by element, the way the runtime validates a generic
collection. Library builtins are the one exception to element checking: a
builtin validates a collection's elements one by one, so an empty `list of int`
passes a builtin that wants strings, and a library parameter's element type is
compared only against literal elements. Struct identity is normalised to the
linted file's terms (no prefix for a same-file type, the canonical library name
for a library type whatever alias it is `use`d under, the import prefix for a
module type); a name the typer cannot place makes the type unknown. The CLI
supplies the library's registered struct shapes and constant types
(`Config.LibStructs` / `LibConsts`, read once from an interpreter with every
library installed), so a library struct's fields (`$size.rows`) and constants
(`math.PI`) are typed too.

## Null calls (L125)

`nullcall.go` follows each function body (a method, a func literal, a spawn
body, the top level) on its own. The callee must be a path: a variable, a
field chain, or an index by a literal (`$f`, `$x.o.cb`, `$xs[0].cb`); a call
through anything else is not checked.

| May be null | Not reported |
|---|---|
| a func field declared `init null` | a func field with a named default (`init byName`) never set to `null` in the file |
| a func field set to a literal `null` in the file (`$x.cb = null`, `T{cb: null}`; matched by field name) | a func field without `init`: every literal of a user struct names it, and the modules that keep one guard it with a flag of their own (`hasLimiter`) |
| a func `def` with no or a `null` initializer | a parameter, unless the function assigns it a value that may be null |
| a variable given `null`, or a field or variable that may be null | a for-each or match binding |
| a field that a struct literal leaves out (it keeps its default) | a field that the literal in the same function sets to a value that is not null (`def x as S init S{cb: f};`), nested literals included |
| a global of that kind, or one set to `null` in any function or func literal, in every function | |

| Guard | Effect |
|---|---|
| `if (P != null) { ... }`, `if (null != P)`, `not (P == null)` | P is known inside the branch |
| `A and B`, `A or B` | known inside when either / both sides know it; `B` of an `and` sees what `A` knows |
| `if (P == null) { return; }` (or `throw`, `exit`, `break`, `continue`, a call of a same-file function that always throws) | P is known after the `if` |
| `def g as func(int) init P;` where P is known | `$g` is known; so is `$y.cb` after `def y as S init $x;` when `$x.cb` is |
| `while (P == null) {...}`, `for (...; P == null; ...) {...}`, `repeat {...} until (P != null);` | P is known after the loop; with a `break` of that loop, only when P is known there too (`while (true) { ... if (P != null) { break; } }`) |
| `P = func(...) {...}` or any value that is not null | P is known until it is assigned again |

What a branch knows joins at the end of an `if`, `match` or `try`: a path
is known after it when every branch that falls through knows it. A loop body
starts from what is known before the loop, less every path the body (and a
`for` step) assigns; a spawn body starts from what is known where it is
written, a func literal from what is known there of the enclosing functions'
variables only (it reads a global when it runs). An assignment to a path forgets it and every path
through it. A guard in another function (a caller that tests the field) is
not seen: `# lint-disable: L125` on the call line, after a comment giving the
reason, records it.

## Library signatures (`internal/libsig`)

Builtins validate their own
arguments at runtime and carry no static signature, so the arity, argument
types and return type of every builtin live in a declarative side table: one
file per library, each a text block of `name(T1, T2?, T3...) R` lines in
Jennifer's type syntax (`any` for any value, `A|B` for a union, `?` optional,
`...` variadic; a builtin that dispatches on its first argument gets one line
per shape). Registration stays a name and a function, and the table compiles to
strings the tiny binary never links (only `lint` reads it). A signature is never
stricter than its builtin: lint reports only when no line accepts a call, so an
uncertain parameter is `any` and a return whose kind varies is `any` or a union
(which lint treats as unknown); a list return names its element type only when
the builtin stamps one. `TestLibsigCoversInstalledBuiltins`
(`internal/stdlib`) keeps the table in lock-step with `InstallAll`: every line
parses, every registered builtin has a line, every line names a registered
builtin, and every library type it mentions is registered. **A new builtin needs
its `libsig` line.** Because the table is complete, `L114` reads it as
the list of a library's functions: a call to a name with no line is unknown.
A library's constants and types come from the interpreter's registered tables
(`Config.LibConsts` / `LibStructs`, filled by the CLI).

## Include fragments

A file named `NAME.inc.j` is an include fragment: a part
that is only ever `include`d, free to call functions and read constants and
namespaces its includer defines. Linted on its own (`jennifer lint modules/*.j`
picks the fragments up), the undefined-name checks would flag every such borrowed
name, so the CLI drops `L107`, `L108`, `L112` and `L121` for a fragment and prints one
stderr note pointing at the including file; every other check still runs. Linting
the including file covers the fragment fully, since its tokens are spliced in and
findings anchor to the fragment's own lines.

## Configuration

`--checks=IDS` (per run) or a `.jennifer-lint` file at
the tree root (per project) select checks with one `IDS` / `!IDS`
direction - all includes ("run only these") or all excludes ("run
everything except"); mixing is an error. Unknown IDs are always an error;
naming an always-on `L0nn` source error in `--checks` is rejected too.
Error messages are terse - `unknown check ID "L999"`, no catalog dump;
`jennifer lint --help` lists the catalog. `--format=human|json|github`
picks the output shape: positioned carets (reusing `printErrorContextTo`),
a JSON array of `{id,file,line,col,message,severity}` objects, or GitHub
Actions annotations. **Multi-file `--format=json` aggregates every file's
findings into one array** (a stream of per-file `[...]` documents would
not be valid JSON); human and github stream per file.

## TinyGo

The subcommand is build-tag split: `lint.go` (`!tinygo || tinygo_devtools`)
carries the real implementation and is the only importer of
`internal/lint`, so the whole AST-walking machinery stays out of the
`jennifer-tiny` binary; `devtools_tinygo.go` (`tinygo && !tinygo_devtools`) stubs `runLint`
with an error pointing at the default `jennifer` binary, like the other
dev-tool stubs and the `os.run` / `net` stubs.

Part of the [CLI reference](cli.md).
