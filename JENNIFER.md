# JENNIFER.md - the Jennifer language, for coding assistants

Drop this file into a project written in **Jennifer** (`.j` files) and point
your coding assistant at it: a self-contained reference to the *language* for
an assistant with no prior knowledge of it.

Jennifer is a batteries-included, interpreted language (a tree-walking
interpreter in Go/TinyGo). `jennifer run program.j` runs a program, `jennifer
repl` starts a REPL; `jennifer lsp` (language server) and `jennifer debug
--dap` (Debug Adapter Protocol) serve editors. Guides, the full library
reference and a cheatsheet of every builtin are at
<https://jennifer-lang.dev/> (fetch exact signatures there; a library's page
is `docs.jennifer-lang.dev/libraries/NAME.html`, a module's
`/modules/NAME.html`); source and issues at
<https://github.com/jennifer-language/jennifer>. Where this file and the
hosted docs disagree, the docs win: tell the maintainer.

> **Keep this file in sync with the installed interpreter - it is your job.**
> This copy goes stale as the local `jennifer` is upgraded (or the installed
> `jennifer` may already be older than it). A mismatched JENNIFER.md is the most common reason an
> assistant writes `.j` code the interpreter rejects. **You, the assistant, keep
> it aligned with the installed release** - before you rely on it, and again
> whenever code you wrote fails with an "unknown"/"not defined"/pragma-version
> error.
>
> **Cheap self-check first.** After a sync, the last line of this file is a marker
> recording the exact `jennifer version` string it was synced for
> (`<!-- jennifer-md-synced-for: ... -->`). Run `jennifer version` and compare:
> **equal -> current, do nothing**; **different, or no marker yet (a pristine
> copy) -> run the sync below**. One command and a string compare, so do it at the
> start of any `.j` work.
>
> **Sync:**
>
> 1. Read the installed version: `jennifer version` (e.g. `0.24.0`, or
>    `0.24.0-dev+N.<sha>`).
> 2. **Prefer the copy installed with the interpreter.** The Linux packages
>    (Arch, Debian, the Docker image) put one at
>    `/usr/share/doc/jennifer/JENNIFER.md`, Homebrew (once its tap is published)
>    under `$(brew --prefix)/share/doc/jennifer/`, the Windows installer beside
>    `jennifer.exe`. It was built from the same commit as the installed
>    `jennifer`, so it matches exactly (even a dev build, where `main` may be
>    ahead) and needs no network. Otherwise fetch the matching JENNIFER.md from
>    the source repo:
>    - a **development build** - any version containing `-dev` (e.g.
>      `0.24.0-dev+N.<sha>`) or the bare string `dev` - is ahead of the last
>      release, so **always** fetch the `main` branch, regardless of the `X.Y.Z`
>      it prints:
>      `https://raw.githubusercontent.com/jennifer-language/jennifer/main/JENNIFER.md`;
>    - a **clean release** `X.Y.Z` (no `-dev` suffix) fetches its own tag:
>      `https://raw.githubusercontent.com/jennifer-language/jennifer/X.Y.Z/JENNIFER.md`.
> 3. If the installed or fetched file differs from this local copy, **replace
>    this local copy with it**.
> 4. **Stamp the marker.** Whether or not step 3 replaced anything, set the last
>    line of the local copy to the full `jennifer version` string you read in
>    step 1, so the next self-check is a cheap compare:
>    `<!-- jennifer-md-synced-for: 0.24.0-dev+N.<sha> -->`. Record the whole
>    string verbatim - for a dev build it carries the commit (`+N.<sha>`), so the
>    marker changes the moment the installed interpreter is rebuilt and your check
>    catches it. (Without an installed copy, a dev build re-fetches `main` per
>    step 2, since `main` advances even when the local commit has not; the marker
>    still tells you the interpreter itself moved.)
>
> Match the **installed interpreter**, not the newest release: if the local
> `jennifer` is `0.24.0` while `0.25.0` is out, fetch the `0.24.0` JENNIFER.md. (No installed copy and no web
> access? Then note in your reply that you could not verify JENNIFER.md against
> the installed `jennifer version`, so some guidance here may not match it.)

---

## The 10 rules that trip people up

Where Jennifer differs from Python/JS/Go and an assistant usually guesses wrong:

1. **Variables are referenced with a `$` sigil: `$x`.** But the *declaration*
   uses a bare name: `def x as int init 5;` then use `$x`. Writing `def $x` is
   an error; using bare `x` in an expression is an error.
2. **Constants are referenced bare (no `$`): `MAX`.** They are `UPPER_CASE`.
   Reading one *with* `$` (`$MAX`) is a parse error - the sigil is for
   mutable variables only. A function may not share a name with a top-level
   variable or constant either (`def foo ...; func foo() {}` is rejected).
3. **Function calls are bare and take `()`: `greet()`.** The parser tells a call
   from a constant by the `(`.
4. **`/` is true division and always returns `float`** (like Python 3).
   `5 / 2 == 2.5`. Use `//` for integer/floor division: `5 // 2 == 2`. `%`
   is **floored** to match `//` (`-7 % 3 == 2`, `7 % -3 == -2`). Integer
   arithmetic that overflows `int64` is a runtime error (no silent wrap,
   including `-(MinInt64)`; `<<` is a bit operation and drops what it shifts
   out), and **float arithmetic that overflows to a
   non-finite value is an error too** (`1e308 * 10.0` raises, never
   `+Inf`/`NaN`); a mixed `int`/`float` comparison is exact (no lossy
   promotion).
5. **Identifiers are letter-initial, then letters + digits, <= 64 chars.** No
   underscores in variable/function/parameter/library names. `myVar`, `var2`,
   `sha256` are fine; `my_var` is not, and a name cannot start with a digit.
   (Constants are the *only* names that take `_`: `MAX_RETRIES`.)
6. **Statements end with `;`.** Whitespace (including newlines) is
   insignificant everywhere.
7. **Comments are `#` (line) and `/* */` (block, nests).** Not `//` - that is
   the floor-division operator.
8. **No `++`, `--`, `+=`, or any compound assignment.** Only `$x = EXPR;`.
9. **Value semantics: assignment and argument passing copy.** `$b = $a;` then
   mutating `$b` never touches `$a` (lists, maps, structs, bytes too). The copy
   is a guarantee, not always a cost: a compound parameter the function never
   writes is passed without one (a nested collection only when the argument is
   a variable of the declared type), so read-only parameters are cheap.
   Exception: when the entry file has a mutable top-level `def`, a function
   that can reach a callback builtin (`lists.sortBy`, `map`, `filter`, ...,
   `heap.push`) or a func-value call copies its compound parameters on every
   call (prefer `lists.sort` on keys, or `def const`). A module call costs what
   a local call does; `jennifer profile --allocs` shows the copies left.
10. **Logical operators are words: `and`, `or`, `not`** (not `&&`/`||`/`!`).
    `&` `|` `^` `~` are the *bitwise* operators.

---

## Lexical basics

- **Identifiers** (variables, functions, parameters, library names):
  `[A-Za-z][A-Za-z0-9]*`, <= 64 chars, no underscores (a digit-initial token is
  a number). Legal: `myVar`, `sha256`, `x2`, `toUtf8`.
- **Constant names**: uppercase chunks joined by single `_`, digits inside
  chunks: `[A-Z][A-Z0-9]*(_[A-Z][A-Z0-9]*)*`. Legal: `MAX`, `MAX_RETRIES`,
  `HTTP_OK`, `SHA256`, `HTTP2`, `SCRAM_SHA256`. Illegal: `_MAX`, `MAX_`,
  `MAX__INT`, `maxInt`, `AES_256` (write `AES256`).
- **`.j` import paths** are strings and may contain digits, `_`, `/`.
- **Reserved words** (never a variable, function, parameter or library name):
  `and` `as` `break` `catch` `const` `continue` `def` `defer` `else` `elseif`
  `enum` `errdefer` `exit` `export` `false` `for` `func` `if` `import` `in`
  `include` `init` `len` `list` `map` `match` `not` `null` `of` `or` `repeat`
  `return` `spawn` `struct` `task` `throw` `to` `true` `try` `until` `use`
  `when` `while`, plus the type keywords `int` `float` `string` `bool` `bytes`
  (legal only after `as`). `list` / `map` / `to` / `of` / `in` are keywords
  everywhere (not only in `list of T` / `map of K to V` / `for`-each); only
  `channel` is contextual (a type only in `channel of T`). So a `from`/`to`
  parameter pair fails on `to`; use `to2` / `hi` / `end`.
- A leading `#!` line is allowed: `#!/usr/bin/env -S jennifer run`, or
  `#!<PREFIX>/bin/jennifer run` without `/usr/bin/env` (Android); module dir
  `<PREFIX>/share/jennifer/modules` (`make PREFIX=<dir>`, default `/usr`;
  `jennifer version -v` prints every path). A shebang file may run **without a
  `.j` extension**; `import` / `include` targets still need `.j`.

## Types

Primitive: `null`, `int`, `float`, `string`, `bool`, `bytes`.
Compound: `list of T`, `map of K to V`, user `struct`s, user `enum`s (sum
types), `task of T` (handle to a `spawn`ed computation), `func` (first-class
function value), `channel of T` (CSP channel between goroutines).

- **int** literals: `42`, `0xff`, `0o755`, `0b1010`, `_` digit separators
  (`1_000_000`, `0xDEAD_BEEF`).
- **float** literals: a `.` (`3.14`, `0.5`) or an `[eE][+-]?` exponent
  (`6.022e23`, `1.6e-19`, `1e10` - the exponent alone makes a float); `_`
  separators in the mantissa only. Overflow (`1e400`) is an error, not
  `Infinity`; underflow (`1e-400`) rounds to `0.0`.
- **string** literals: `"..."` is **cooked**: escapes `\n \r \t \\ \" \' \0 \{
  \}`, `\uXXXX` (exactly 4 hex, BMP), `\UXXXXXXXX` (exactly 8 hex, e.g.
  `\U0001F600`); a surrogate, out-of-range code point or wrong digit count is a
  lex error; `{expr}` **interpolates** (below). `'...'` is **raw**: no escapes,
  no interpolation, every byte to the next `'` literal, so `'\d+\.\d+'` is 8
  chars, `'{"port": 8080}'` literal JSON, and a multi-line block a `'...'`
  spanning newlines. A `'` inside needs cooked: `"it's"`. No `r"..."` prefix.
  **Default to raw `'...'` for backslashes or braces**: regex (`'\d+\.\d+'`),
  Windows paths (`'C:\Users\me'`), JSON / templates (`'{"a": 1}'`,
  `'${VAR}'`); cooked only for an escape (`\n`, `\uXXXX`), a `'` inside, or
  `{expr}`. **Typing `\\`, `\{` or `\}`? Switch to raw `'...'`.**
- **string interpolation**: each unescaped `{expr}` in a cooked `"..."` is one
  **expression**, evaluated in the current scope and stringified (the
  `convert.toString` form; no `use convert`): `"total: {$sum}, next {$n + 1}, up
  {strings.upper($s)}"`. A `;`, `def`, `if` or assignment in a slot is a parse
  error, an empty `{}` an error, an undefined variable a parse-time error.
  Literal braces: `\{` / `\}`; a bare `}` is a lex error. Trap: `["{", "}"]` is
  ONE string whose slot holds `", "` (write `['{', '}']`); `lint` flags a
  literal-only slot (L116). Raw `'...'` never interpolates; no `f"..."` prefix.
  Keep slots to variables, field / index access and arithmetic: `lint` flags a
  side-effecting or expensive **call** in a slot (L204).
- **bool**: `true`, `false`. **null**: `null`.
- **bytes** has no literal: build with `encoding.encode("utf-8", s)`
  or append into `def b as bytes;` with `$b[] = 65;`.
- **list** literals: `[1, 2, 3]`, `[]`; homogeneous (one element type).
- **map** literals: `{"a": 1, "b": 2}`, `{}`. Insertion-ordered.
- **struct** literals: `Point{x: 1, y: 2}` after `def struct Point { x as int, y
  as int };`. A field may declare a constant default, `level as int init 6`
  (a literal, `def const`, enum variant, or list / map / struct literal of
  those; anything else is refused at load): a literal may leave it out and
  `def x as T;` takes it; an explicit `0` stays 0. An optional callback is
  `cb as func(int) init null` (null fits func types only: a field, `def`,
  assignment or `func(...)` parameter); test `$x.cb != null` before calling,
  as a call through null throws `"runtime"` (lint L125). Every other field must be
  named, except: an `Error` literal may omit
  `file` / `line` / `col`; a literal of a **library** struct
  (`net.Datagram{peer: $p}`, `os.Result{...}`) or of a struct from a module
  shipped with Jennifer (`jwt.Policy{iss: $i}`) may omit any field (zero value).
  An unknown or missing field is an error at load, not when the literal runs.
  So is a declared type naming no struct or enum (a module's struct is
  `alias.T`, never bare), in code that never runs too; lint L121.
- **enum** (sum type): `def enum Shape { Circle { r as float }, Empty };` at top
  level. A value is one variant: `Shape.Circle{r: 2.0}` or payload-less
  `Shape.Empty` (cross-module: `alias.Shape.Circle{...}`). Value semantics +
  equality like structs. `def s as Shape;` zeroes to the **first** variant,
  payload zeroed (or its declared defaults). Payload only through `match` (no
  `$enum.field`). Names any case (all-`UPPERCASE` reads as a constant: avoid it
  for types).
- **func** (first-class function value): a bare function name in expression
  position **is** the value, a library or module function too
  (`lists.map($xs, math.sqrt)`, `semver.isValid`); name + `(` is a call.
  `def f as func init greet;`,
  then call through any function-valued expression: `$f(args)`, `$fns[0](x)`,
  `makeAdder(1)(2)`. Pass and return like any value (`func apply(fn as func, x
  as int) { return $fn($x); }`). Arity and argument types are checked at the
  call. A **signature** is optional: `guard as func(string, int) as bool`
  refuses a function whose declared types do not fit where it is bound, and
  checks the arguments and result of each call through that binding (not
  through a plain `func` copy). A wrong result, here or from a function's own
  `as T`, throws kind `"result"`. Immutable. Zero value (`def f as
  func;`) is a **null** function: `$f == null` is true, calling it errors. No
  `&NAME` sigil. A **func literal** `func(params) [as T] { body }` is an
  anonymous function in expression position; it **captures a copy** of the
  enclosing locals its body reads, taken when the literal is evaluated
  (read-only in the body: assigning one is a load error); globals are read
  live. `return` leaves the literal; `break` / `continue` do not cross it; no
  name of the literal may shadow an enclosing one. Powers the
  higher-order `lists` layer (`map` / `filter` / `reduce` / `find` / `any` /
  `all` / `sortBy`). A func value a module hands out runs in that module (also
  as a `lists.map` / `filter` / ... callback); a struct it throws keeps its
  `alias.Struct` identity.

  ```jennifer
  use lists;
  func dbl(n as int) { return $n * 2; }
  func isEven(n as int) { return $n % 2 == 0; }
  def xs as list of int init [1, 2, 3, 4];
  def doubled as list of int init lists.map($xs, dbl);      # [2, 4, 6, 8]
  def evens as list of int init lists.filter($xs, isEven);  # [2, 4]

  func scale(xsArg as list of int, k as int) as list of int {
      return lists.map($xsArg, func(n as int) as int {
          return $n * $k;                                    # $k captured
      });
  }
  ```

## Variables and constants

```jennifer
def x as int;                 # declare, zero value (0)
def y as int init 5;          # declare + initialize
def const MAX as int init 10; # constant, must be initialized, never reassigned
$x = 7;                       # assignment uses the $ sigil
```

- The name at the `def` site is bare (`def x`), never `def $x`.
- `const` is deep: a const list/map/struct rejects mutation at any depth.
- Top-level code runs in source order: define a constant or variable **above**
  its first use. A top-level read before its `def const` is a load-time error; a
  function may use a global defined lower down, but calling it before that
  definition ran throws (`variable $x is read before its definition has run`).
- No shadowing: a function may not reuse the name of a top-level `def`, not as
  a parameter, a `def` in its body or a loop variable.

## Operators

- Arithmetic: `+  -  *  /  //  %`. `/` is float division; `//` is floor (with a
  float, of the rounded quotient: `1.0 // 0.1` is `10.0`).
- Unary `-` (negation). `+` also concatenates two strings.
- Comparison: `<  >  <=  >=  ==  !=` -> `bool` (`!=` is `not (a == b)`).
  Ordering (`<  >  <=  >=`) takes two numbers or two strings (UTF-8 byte order);
  a string/number mix is a type error. No bare `!` (negation is `not`); a lone
  `!` is a lex error.
- Logical (words, short-circuit): `and`, `or`, `not`. Operands must be `bool`.
- Bitwise (int only): `&  |  ^  ~  <<  >>`. `>>` is arithmetic (sign-filling);
  `<<` silently drops bits shifted out, the sign bit too. A negative count is an
  error; a count >= 64 gives 0 (-1 for `>>` of a negative).
- Mixed int/float arithmetic promotes to `float`.
- Range `..`: `lo..hi` is half-open `[lo, hi)`, int bounds only,
  non-associative, looser than every other operator: a `list of int` (`def r as
  list of int init 0..n;`), a lazy for-each source (`for (def i in 0..n)`) or a
  slice (`$xs[a..b]`). `lo > hi` errors; `lo == hi` is empty. Always a fresh
  copy, never a view.
- Precedence, low to high: `..` < `or` < `and` < `not` < comparison < `|` < `^`
  < `&` < shifts < `+ -` < `* / // %` < unary `- ~`. So `$x & 0xff == 0` parses
  as `($x & 0xff) == 0`, and `1+1..2*3` as `(1+1)..(2*3)`.

## Control flow

```jennifer
if ($n > 0) { ... } elseif ($n < 0) { ... } else { ... }

while ($i < 10) { ... }

for (def i as int init 0; $i < 10; $i = $i + 1) { ... }   # C-style

for (def x in $xs) { ... }     # for-each over a list (elements)
for (def k in $m) { ... }      # for-each over a map (keys, insertion order)
for (def b in $data) { ... }   # for-each over bytes (ints 0..255)
for (def i in 0..10) { ... }   # for-each over a half-open range (lazy)
for (def v in $ch) { ... }     # receives from a channel until it is closed and drained

repeat { ... } until ($done);  # post-test loop; body runs at least once

match ($cmd) {                 # multi-way value dispatch (subject evaluated once)
    when "start" {
        start();
    }
    when "stop", "halt" {      # several values per arm (an OR of equality)
        stop();
    }
    else {                     # optional default, must be last
        unknown();
    }
}

# Over an enum subject, `match` dispatches on the variant and binds its payload.
# It must be exhaustive (cover every variant) or carry an `else`.
# Subject: a typed var, field or list/map element (`$q[$i]`), not a call result.
match ($shape) {
    when Circle(c) { area($c.r); }   # $c is the variant's payload (a mini-struct)
    when Rect(rc)  { area2($rc.w, $rc.h); }
    when Empty     { }               # payload-less variant: no binder
}

break;      # exit innermost loop
continue;   # next iteration
exit;       # terminate the whole program (exit 0); exit EXPR sets the code (Unix: 0..255, masked to 8 bits)
```

Conditions must be `bool` (no truthiness). `and` / `or` **short-circuit**
(`true or f()` never calls `f`). `break`/`continue` do not cross a function-call
or `spawn` boundary.

`match` compares the subject to each `when` value by strict `==`; the first
matching arm runs, its values evaluated left-to-right only until a match. **No
fall-through**; `match` is **not** a `break` target (`break` / `continue` in an
arm act on the enclosing loop). A bare `when Name { }` reads `Name` as a value
and `{` as the block, so a struct-literal value needs parens: `when (Point{x:
1}) { ... }`. No matching arm and no `else` is a no-op.

### Errors

```jennifer
use io;
try {
    throw Error{kind: "bad", message: "nope"};
} catch (e) {
    io.printf("%s at line %d\n", $e.message, $e.line);
}
```

`throw EXPR;` raises any value; convention: the auto-provided `Error` struct
`{kind, message, file, line, col}` (a literal may omit `file` / `line` / `col`;
`throw` stamps the throw site). `catch` also catches builtin runtime errors
(out-of-range, missing key, ...) as `Error` with `kind: "runtime"` (a program
fault). Bad input a library reads (malformed JSON, a corrupt archive, a failed
decryption, a string `convert` cannot parse, invalid UTF-8 from a file, stdin or
a child process) has the library's own kind: `"json"`, `"xml"`, `"toml"`,
`"yaml"`, `"asn1"`, `"protobuf"`, `"cbor"`, `"msgpack"`, `"encoding"`, `"compress"`, `"archive"`, `"images"`,
`"crypto"`, `"time"`, `"uuid"`, `"decimal"`, `"convert"`, `"kv"`, `"fs"`,
`"io"`, `"os"`, `"sql"`, `"serial"`, `"plugin"`. Generic kinds: `"limit"` (size / count /
depth cap), `"timeout"`, `"closed"` (a closed socket or handle, or a peer
closing mid-read; a second `close` is a no-op), `"net"` (always a
`net.NetError`), `"cancelled"` (message `task cancelled`), `"value"` (invalid
input value, some modules). Match `kind`, never the message. Runaway recursion
raises `"limit"` ("call stack too deep"). The depth budget (10000; 400 on
`jennifer-tiny`, which also throws once calls use 3 MB of its 4 MB stack) counts
nested blocks and operand evaluations too, so a simple recursion reaches about a
third of it in calls; a library passes `"limit"` from deep input on unchanged. A
literal, index, field or append write nesting a value past 1000 container
levels (64 on `jennifer-tiny`; one `N{kids: [...]}` wrap is two) throws
`"limit"` ("value nests deeper than the N-level limit").
`exit`/`return`/`break`/`continue` are control flow, not catchable.

### Cleanup with `defer`

```jennifer
use fs;
func write(path as string) {
    def f as fs.File init fs.open($path, "write");
    defer fs.close($f);         # runs when the block exits, however it exits
    fs.writeString($f, "data\n");
}
```

`defer CALL(args);` schedules a **call** (function / namespaced / module call; a
non-call is a parse error) to run when the **enclosing block** exits by any path
(`return`/`break`/`continue`/`throw`/`exit`/fall-through), **LIFO**; arguments
are evaluated at the `defer` line. Block-scoped (in a loop body: each
iteration); does not cross a function or `spawn` boundary. A deferred throw
propagates and supersedes a pending error (never an `exit`). No `finally`.

`errdefer CALL(args);`: same form and LIFO stack, but runs **only when the
block exits with a propagating error** (a `throw` or runtime error), not on
fall-through, `return`, `break`, `continue` or `exit`. The undo half of an
acquire whose resource must survive on success:

```jennifer
func connect(addr as string) {
    def c as net.Conn init net.connect($addr);
    errdefer net.close($c);     # a failed handshake closes; success keeps it open
    handshake($c);
    return Session{conn: $c};
}
```

## Functions

```jennifer
use io;

func greet(name as string) {
    io.printf("hi %s\n", $name);   # parameters referenced as $name
    return;                        # bare return -> null; or return EXPR;
}

func twice(n as int) as int {      # optional declared return type
    return $n * 2;
}

greet("ada");
```

- Bare parameter names (`name as string`), referenced inside as `$name`.
- **Return type** is optional: `func f(...) as T { ... }`. Every `return`
  (and falling off the end, which returns `null`) is checked like a `def`:
  the error names the function, both types and the `return`. `as null`
  declares a function that returns nothing: a `return EXPR;` in it is a
  parse error. Untyped, the caller's `def x as T init f();` checks the value.
- **Optional last parameter**, a struct only: `func decode(text as string,
  opts? as Options)`. Left out, it is `Options` made without fields (declared
  defaults, else zero values), as `def o as Options;` makes it. One per function,
  last; no optional scalars. In a signature: `func(string, Options?)`; a
  function bound to it must declare the slot, and one with the slot also
  fits `func(string)`.
- **Variadic last parameter**: `func sum(...xs as list of int)` collects the
  remaining arguments (zero or more) into a list; `sum(...$list)` passes a
  list, alone in that place. Not next to an optional parameter; library functions
  take no spread. In a signature: `func(...list of int)`.
- **Generic functions**: `func maxOf[T ordered](a as T, b as T) as T`. `T` is
  one concrete type per call, bound by the first argument that mentions it; the
  others must match exactly (no int to float). Nothing binds it (an empty `[]`):
  name it, `quicksort[int]([])`; naming it otherwise is a load error. Constraints
  decide what the body may do with a `T`, checked at load: none (store, pass,
  `==`, map key), `ordered` (`<`...; int, float, string), `number` (arithmetic
  too; int, float). No generic structs or func literals. A generic function is a
  `func` value too.
- Functions are **top-level only** (not nested). Recursion works.
- Bodies see globals; nothing may shadow one: a **parameter** or a
  `def` with a global's name is refused. No
  function may share a name with a builtin of an imported library.
- **No required entry point**: top-level statements run in order.

## Compound types: indexing and iteration

```jennifer
def xs as list of int init [1, 2, 3];
$xs[0];            # read -> 1
$xs[0] = 9;        # write
$xs[] = 4;         # append (write-only; lists and bytes only)
$box.items[] = 5;  # append through a chain: a struct field ...
$grid[0][] = 6;    # ... or a nested list - in place, like the bare form
# `$box.items = lists.push($box.items, v)` appends in place too ("In-place
# updates" below); `$other = lists.push($box.items, v)` copies the list.

def m as map of string to int init {"a": 1};
$m["a"];           # read (missing key is an error - test with maps.has;
                   # so is a key of another type, an int in a float map)
$m["b"] = 2;       # write

def p as Point init Point{x: 1, y: 2};
$p.x;              # field read
$p.x = 5;          # field write

$grid[i][j] = v;   # chains nest and mix [index] and .field

def mid as list of int init $xs[1..3];   # slice: half-open [1, 3) copy
$xs[2..];  $xs[..3];  $xs[..];           # open ends default to 0 / len
```

**Slicing** `$xs[a..b]` copies the half-open `[a, b)` range of a `list`, `bytes`
or `string` (rune-indexed); open ends `$xs[a..]`, `$xs[..b]`, `$xs[..]`; strict
bounds (`0 <= a <= b <= len`). **Read-only**: `$xs[a..b] = ...` is a parse
error.

**In-place updates.** `$xs[] = item;` (lists, bytes) appends in place
(amortized O(N) for N items), and so do `$s = $s + a + b;` and `$s = "{$s}a";`
on a string, its own target read first (also `$r.text = $r.text + a`); any
other `+` copies both sides. So does the update shape `$v = f(..., $v, ...)`
for `lists.push`, `binary.concat`, `binary.setInt` / `setUint` / `setFloat` and
`maps.delete` (also `$s.a = f(..., $s.a, ...)` through fields): `$v` named once
on the right, a function local or a top-level variable assigned at top level,
not a `for` variable. Otherwise the argument is copied, O(N) per call.

**Thread a growing accumulator through a call only as `$acc = f($acc, ...)`.** A `list` / `bytes` / struct argument is copied on a call, so passing
a growing accumulator to a helper each iteration is O(N^2) (tell: smaller
batches run slower). Inside a function, outside a `try`, `$acc = addTo($acc,
v);` on a local or parameter moves the value in and back: O(1) (so does `def out
init $acc;` on `$acc`'s last use). At top level it moves a top-level `$acc`
when nothing the call runs names `$acc`, calls a function value or callback
builtin, or spawns, and the program has no top-level `defer`; on a global
inside a function or in a `try` it copies. Simplest: the helper returns just the piece and the caller appends,
`$results[] = compute($v);`. `jennifer profile --allocs` ranks the lines that
copy; `jennifer lint` L205 flags a parameter mutated and returned, or copied
into a local grown with `[] =` and returned.

`len(EXPR)` is a language built-in: runes of a string, elements of a list,
entries of a map, bytes of bytes.

## Concurrency

```jennifer
use task;
def t as task of int init spawn { return expensiveThing(); };
def result as int init task.wait($t);   # also poll / discard / waitAll / waitAny
```

`spawn { ... }` runs concurrently and evaluates to a `task of T`. It deep-copies
what it reads of its enclosing scope at launch: no shared-memory data races.

**Cancellation + timeouts.** `task.cancel($t)` is cooperative: the body gets a
catchable "task cancelled" at its next loop checkpoint, and `time.sleep`,
`channel` operations, `task` waits, `os.wait`, `os.run` (its child is killed),
`fs.next` and socket reads wake with it (module code too). Loops in deferred calls run on, so cleanup completes; blocking calls there
still throw. Another blocking call (`net.accept`, `term.readByte`) sees it only when
it returns: close its socket from another task (`"closed"`) or `task.discard`
it (`cancel` + `discard` = stop and forget). `task.cancelled()` polls. A
program running to its end waits for every undiscarded task (not on `exit` or
an uncaught error). `task.waitTimeout($t, ms)` / `waitAnyTimeout` /
`waitAllTimeout` throw `"timeout"` and leave the tasks running (`0` polls,
negative or oversized throws).

**Allocation budget.** `task.setAllocBudget(bytes)` (off unless set) counts the
calling task's allocations (copies, appends, string building, literals,
builtin results; cumulative, shared with the tasks it spawns); past `bytes` the
next one throws `"limit"` in that task. A second call changes the limit and
keeps the count; `math.MAX_INT` lifts it; 0 / negative throws;
`task.allocatedBytes()` reads the count.

**Channels.** `channel of T` streams values between goroutines.
`channel.make(capacity)` (0 = unbuffered), `send` (deep-copies the value in),
`recv` (blocks; kind `"closed"` on a closed+drained channel, as `send` /
`select` on a closed one), `close`, `select([...])` (fan-in: next value from any open
channel), `recvTimeout(ch, ms)` (kind `"timeout"`, nothing taken),
`selectTimeout(chs, ms)`, `size` / `capacity`. A shared handle; the values
through it are copied. Drain with `for (def v in $ch) { ... }`: one receive
per pass (a cancellation point), ending only at close+drained; a `"closed"`
from the body propagates, `break` leaves the channel open. `channel` is a
contextual keyword (a type only in `channel of T`).

## Imports

```jennifer
use io;                 # enable a system library, addressed io.printf(...)
use strings as s;       # alias: only s.upper(...) works after this
include "helpers.j";    # textual splice of another .j file (preprocessor)
import "./util.j" as u; # load util.j as a module, addressed u.fn(...) / u.CONST
```

- `use NAME [as ALIAS];` - system library. Nothing auto-loads; every program
  states its imports. An alias renames (the canonical prefix stops working).
- `include "path.j";` - textual file splice (a string literal ending in `.j`,
  relative to the including file). A file only ever `include`d is named
  `NAME.inc.j`; `jennifer lint` then skips the names it takes from its includer
  (lint the including file).
- `import "PATH.j" [as NAME];` - **module** import (a real boundary, not a
  splice). Paths: `./x.j` / `../x.j` local, `/x.j` absolute, bare `x.j` from the
  module search path. Loads once, depth-first post-order; cycles error;
  re-import under the same alias is a no-op. Surface: `NAME.fn(args)`,
  `NAME.CONST`, `NAME.Struct` / `NAME.Struct{...}` (`NAME` = the `as` alias,
  else the file stem). A type `stem.T` whose stem is also a used library
  namespace with a `T` (`use json;` plus `import "./json.j"` declaring `Value`)
  is a load error; import it `as` another name. A **module top level is
  declarations-only**: `def const`, `def struct`, `func`, `use`, `import`; no
  mutable `def`, no free-standing statements. `use` is not transitive.
- `export` publishes a top-level `def const` / `def struct` / `func` from a
  module; unmarked names are private. A module struct type has one identity
  `(module, name)` inside the module and at the consumer (thrown ones too;
  prints as `NAME.Struct`), so `def p as NAME.Struct init NAME.make();`
  type-checks and `a.Point` / `b.Point` are distinct. An exported struct,
  enum payload or func signature may not expose a private struct (a `channel of
  Priv` may). `export` outside a module (a `run` script) is
  a parse error. A co-located `MODULE_test.j` white-box overlay runs under
  `jennifer test`.
- **Requirement header**: comment pragmas in a file's header block, checked at
  read time (program, each module and `include`d file).
  `# pragma-jennifer-version: >=0.25.0` is a floor, optionally capped
  (`>=0.25.0 <0.26.0`), one per file, no `-rc` / `+build` on a bound; a `-dev`
  build passes every floor and fails every cap.
  `# pragma-jennifer-capability: net` (`net` `exec` `sql`, none on
  `jennifer-tiny`) accumulates. A mismatch, a malformed directive or one below
  the first statement aborts. At runtime: `meta.hasCapability("net")` / `meta.CAPABILITIES`.

### Decks (packages)

A **deck** is a third-party package: `@deckyard/NAME` (community, curated),
`@skiffyard/NAME` (community, smaller), `@<user>/NAME`; versions and manuals at
<https://registry.jennifer-lang.dev/>. Bare names (`import "http.j";`) are the
bundled modules below, never decks. `jvc` (<https://jvc.jennifer-lang.dev/>)
keeps the requirements in the project's `deck.toml` (`[decks]` with
`"@deckyard/slack" = "^0.2.0"`, `[engines]` with `jennifer = ">=0.25.0"`):

```sh
jvc add "@deckyard/slack" "^0.2.0"   # record the requirement in deck.toml
jvc install                          # resolve, vendor into ./vendor/, pin camcorder.lock
jvc update                           # the newest versions the ranges allow
```

```jennifer
import "@deckyard/slack/" as slack;                       # the entry module (slack.j)
import "@deckyard/forensicgenetics/lineage.j" as lineage; # another module in it
```

- A trailing `/` imports the deck's entry module `<deck>.j`; the default alias
  is the deck name. `@scope/deck/file.j` reaches another module in the deck.
- `@` resolves only under a vendored tree: `--vendor DIR`, else
  `JENNIFER_VENDOR`, else the nearest `vendor/` above the program; a sibling
  checkout is not found (`jvc install`; `vendor/` gitignored, `camcorder.lock`
  committed). No `.` / `..` in the path.
- Deck files carry their version range and capabilities as pragmas (a deck
  needing `net` / `exec` / `sql` refuses to load on `jennifer-tiny`).

<!-- JENNIFER.md is generated from docs/jennifer-md/JENNIFER.template.md by
`make jennifer-md`: edit the template, the `-- note:` lines in
internal/libsig/<lib>.go and the modules' `@note` tags, then regenerate. -->

## Standard library (all namespaced, all opt-in via `use`)

Call as `LIB.name(...)` after `use LIB;`. Argument order everywhere (your own
modules too): handle, algorithm / format / codec name, subject, other
parameters, optional last. **`[full]`** = library (or part) needing the default
`jennifer` binary; `jennifer-tiny` stubs it. Outside data read as `string`
(`io` / `fs` text reads, `os.run` / `wait` output) throws on invalid UTF-8,
naming the byte offset; read `bytes` for binary data; `httpd` answers such a
request 400. Notation: `f(a)->T`; caps and timeouts `0=default`, `MAX_INT` (=
`math.MAX_INT`) none, `<0 throws`, in options and in a module handle's
fields (`Session` / `Conn` / `Client` `timeoutMs`) alike; `httpd`'s server
timeouts refuse `MAX_INT`. `Opts?` is an optional options struct,
last (left out: `Opts{}`, the defaults); a setting with a declared default
(`heap.Options.order` = `"min"`, shown by `jennifer doc`) refuses `""` / `0`;
a parser's fixed safety bounds (size, depth, nodes) throw `"limit"`.
A library listing an `XError` struct (`net.NetError`, `sql.SqlError`, ...)
throws it for every error of its kind: `kind`, `message`, then the fields.
`cbor msgpack toml yaml` share `json`'s API: an opaque `Value` read by JSON
Pointer, edits returning a new value.
**Deprecated** names are not listed; `jennifer lint` names the replacement at a
call of a deprecated (L301) or removed (L302) name, `jennifer fix -w`
rewrites it.

Each entry below lists names only: functions, then structs, enums, opaque
types and constants. **`jennifer doc NAME`** prints the rest from the installed
interpreter: `jennifer doc csv` a library's or module's surface, one line per
symbol, `jennifer doc strings.split` one symbol's signatures, parameters,
result, errors and examples (a unique prefix is enough).

- **`archive`** - pack unpack; structs: Entry UnpackOptions. `unpack` refuses
  absolute names, `..` and special files (`skipSpecial` drops them).
- **`asn1`** - asBool asBytes asInt asOid asString boolean decode encode
  enumerated get has ia5String integer isConstructed isNull length null
  octetString oid printableString retag sequence set tagClass tagNumber tagged
  typeOf utf8String; structs: DecodeOptions; types: Value.
- **`binary`** - bitAnd bitNot bitOr bitXor concat contains endsWith fromFloat
  fromFloats fromInt fromInts fromUint indexOf join make readFloat readFloats
  readInt readInts readUint reverseBits setFloat setInt setUint split
  startsWith. A value outside the size's range throws, never truncates.
- **`cbor`** - append asBool asBytes asDatetime asDecimal asFloat asFloats asInt
  asInts asString asStrings decode encode get has insert isDatetime isNull
  keyKinds keys length list map move remove scalar set setIntKey typeOf;
  structs: CborError DecodeOptions; types: Value.
- **`channel`** - capacity close make recv recvTimeout select selectTimeout send
  size.
- **`compress`** - discard finalize pack stream unpack update; structs:
  PackOptions Stream UnpackOptions.
- **`convert`** - fromCodepoint objectType toBool toCodepoint toFloat toInt
  toString typeOf.
- **`crc`** - compute discard finalize stream update; structs: Stream.
- **`crypto`** - agree blockDecrypt blockEncrypt csr decapsulate decrypt
  deriveKey encapsulate encrypt hashPassword jwkPublic jwkToPem keypair
  mtweiClientKey mtweiId mtweiKeygen privateKeyFromPem privateKeyPem publicKey
  publicKeyFromPem publicKeyPem randBytes randInt sign unwrap verify
  verifyPassword wrap; structs: Encapsulation KdfParams Keypair. On
  `jennifer-tiny` RSA, ECDSA, ML-KEM, ML-DSA, HPKE, PEM, JWK and `csr` throw.
  New code signs with `mldsa65` and wraps with `hpke-mlkem768x25519`; where a
  protocol lacks them, `p384`, not `p256` or `ed25519`. `deriveKey` has no
  defaults; never reuse an AEAD nonce.
- **`decimal`** - abs add compare div divRound from isInteger mul neg normalize
  pow round scale sign sub sum toFloat toInt; structs: RoundOptions; types:
  Decimal. Operands are Decimal, int or decimal string; a float only via `from`.
  `<` throws (`compare`); `div` is exact or throws. Over 1,000,000 digits (tiny
  100,000): "limit".
- **`encoding`** - codecs decode encode fromText isAscii lenBytes lenRunes
  parseCookies parseForm parseMultipart toText; structs: FormPart. Text and
  bytes convert only via `encode` / `decode` (exact codec names); the decoders
  accept canonical input only.
- **`fs`** - appendBytes appendString chmod chown close eof exists hasEvent
  isDir isFile list listBytes makeTempDir makeTempFile mkdir mkdirAll mkfifo
  next open readBytes readChars readLine readSecretBytes readSecretString
  readString readlink realpath remove removeAll rename seek stat symlink sync
  syncDir tell walk walkBytes watch writeBytes writeNew writeString; structs:
  Event File Stat StatBytes WatchOptions Watcher. Whole-file reads over 256 MiB
  (tiny 32 MiB) throw: use a `File`. `writeNew` fails if the file exists (a
  lock).
- **`gpio`** `[full]` - close open read release setup write; structs: Chip;
  constants: IN OUT. Linux only.
- **`hash`** - compute discard equal finalize hmac stream update; structs:
  Stream. `equal` is constant-time: compare MACs with it.
- **`heap`** - new peek pop push size; structs: Options; types: Heap. A value,
  not a handle: `$h = heap.push($h, x)`.
- **`httpd`** `[full]` - accept address body close etag flush formFields
  formParts header host isOpen listen maxInFlight maxStreams method path query
  rawQuery remoteAddr removeHeader requestValue respond respondStream serveDir
  serveFile setHeader setIdleTimeout setMaxBufferBudget
  setMaxBufferBudgetFromRAM setRequestValue setWriteDeadline shutdown
  streamEnded timedOut upgrade write; structs: Options Request Server Stream. A
  pull loop: `accept` a Request, `respond` to it; `spawn` several loops for a
  pool. After `shutdown`, and on a finished request, calls throw "closed".
- **`i2c`** `[full]` - close open read readReg write writeRead writeReg;
  structs: Bus. Linux only.
- **`images`** - alphaPixels colorPixels create crop decode dither draw encode
  fill fit flip fromPixels grayscale height hex info pixel pixels resize rgb
  rotate threshold width; structs: Color DecodeOptions EncodeOptions Info
  ResizeOptions; types: Image. Immutable: edit `pixels`, rebuild with
  `fromPixels`. A `Color{}` without `a` is transparent.
- **`intl`** - formatNumber load locale setLocale tr.
- **`io`** - capture eof eprintf printf readBytes readChars readLine readLines
  sprintf. No C flags: `%-20s` is `%s|pad=20|align=left`; quote other modifier
  values: `%a|sep=" | "`.
- **`json`** - append asBool asDecimal asFloat asFloats asInt asInts asString
  asStrings decode encode encodePretty get has insert isNull keys length list
  map mergePatch move remove scalar set typeOf; structs: DecodeOptions
  EncodeOptions; types: Value. Build with `list` / `map`, not a `set` per item.
  An int past int64 reads only via `asDecimal`. A decoded `5.40` encodes and
  `asDecimal`s as `5.40`.
- **`kv`** - add close delete get getValue has incr keys open openFile set
  setValue touch update; structs: Store Update. A `Store` is a handle shared by
  copies, tasks and modules: the shared mutable state a module cannot hold.
- **`linalg`** - add cross determinant distance dot identity inverse matmul norm
  normalize scale shape solve sub trace transpose zeros.
- **`lists`** - all any concat contains filter find first indexOf last map
  mismatch push range reduce replicate reverse runs shuffle sort sortBy sortWith
  unique.
- **`maps`** - delete get has intersect keys merge values without.
- **`math`** - abs acos acosh asin asinh atan atan2 atanh beta cbrt ceil comb
  cos cosh erf erfc exp expm1 factorial floor gamma gcd hypot lbeta lcm lgamma
  ln log log10 log1p log2 max min perm pow powInt rand randInt randSeed regBetaI
  regGammaP regGammaQ round sign sin sinh sqrt tan tanh trunc; constants: E
  MAX_INT MIN_INT PI TAU. `rand` is not crypto-grade (`crypto.randInt`); `floor
  ceil round trunc` return int; no NaN: undefined results throw.
- **`meta`** - call callMain defined definedMain hasCapability signatureMain;
  constants: BUILD CAPABILITIES SYSMODDIR TOOLCHAIN VERSION.
- **`ml`** - accuracy centroids coefficients components confusionMatrix
  decisionTree decisionTreeRegressor explainedVariance f1 featureImportances
  intercept kFold kMeans kNN kNNRegressor lasso linearRegression logLoss
  logisticRegression mae minMaxScaler mse naiveBayes pca polynomialFeatures
  precision predict predictProba r2 randomForest randomForestRegressor recall
  ridge rmse rocAuc standardScaler trainTestSplit transform; structs: Confusion
  Fold ForestOptions KMeansOptions LogisticOptions Split TreeOptions; types:
  Model.
- **`msgpack`** - append asBool asBytes asDatetime asDecimal asFloat asFloats
  asInt asInts asString asStrings decode encode get has insert isDatetime isNull
  keyKinds keys length list map move remove scalar set setIntKey typeOf;
  structs: DecodeOptions MsgpackError; types: Value.
- **`net`** `[full]` - abort accept address bindToDevice close closeWrite
  connect fdOf fdToConn fdToFile fdToListener inheritedFd listen listenUDP
  lookup peerCred readAll readBytes readN readWithFds recvFrom reverseLookup
  sendTo setBroadcast setIdleTimeout setReadDeadline setWriteDeadline startTLS
  writeBytes writeWithFds; structs: Conn ConnectOptions Cred Datagram Fd FdRead
  Listener LookupOptions NetError ReadOptions TLSOptions UDPSocket. `timeoutMs`
  bounds connect and handshake only: bound reads with `setReadDeadline` /
  `setIdleTimeout`. `readBytes` is empty once the peer closed.
- **`os`** - argsBytes catchSignal cwd getEnv getEnvBytes gotSignal hasEnv
  homeDir isTerminal kill listEnv poll release run runBytes setEnv signal spawn
  tempDir unsetEnv wait waitBytes waitBytesTimeout waitTimeout; structs:
  BytesResult Process Result SpawnOptions; constants: ARCH ARGS DIRSEP EOL NCPU
  PATHSEP PLATFORM. `run spawn` and signals need the default binary; a spawned
  child's stdin is the null device unless `SpawnOptions.stdin` or `input`
  (bytes) set it. `stdio: "conn"` makes its stdin and stdout `Process.conn`, a
  `net.Conn` (Unix; end its input with `net.closeWrite`). `getEnv` and `ARGS`
  throw on non-UTF-8 (`getEnvBytes argsBytes`); flags: the `args` module.
- **`path`** - base clean dir ext isAbs join split stem. No I/O; not a filename
  sanitizer.
- **`plugin`** - constant exports function has load; structs: Module.
- **`protobuf`** - asBool asDouble asFloat asPacked asPackedText asSint asString
  asText asUint64 boolField bytesField decode delimited doubleField encode find
  first fixed32Field fixed64Field floatField messageField packedField
  readDelimited readVarint sintField stringField varintBytes varintField;
  structs: DecodeOptions DelimitedRead Field ProtobufError VarintRead. No
  schema: `decode` reads one level (nested: `decode($f.data)`).
- **`regex`** - escape find findAll matches replace split; structs: Match. RE2:
  no backreferences or lookaround; indices count runes.
- **`serial`** `[full]` - close flush open read setReadDeadline setWriteDeadline
  write; structs: Options Port. Linux only.
- **`spi`** `[full]` - close open transfer; structs: Device Options. Linux only.
- **`sql`** `[full]` - asBool asBytes asFloat asInt asString begin close
  closeRows closeStmt columns commit exec execStmt isNull next open prepare
  query queryStmt rollback stats; structs: Connection Options PoolStats Result
  Rows SqlError Statement Tx. MySQL / MariaDB and PostgreSQL, no SQLite. A
  remote host gets verified TLS (`allowInsecure` to weaken); values bind only
  through placeholders.
- **`stats`** - anova binomialCdf binomialPmf chiSquareCdf chiSquareQuantile
  chiSquareTest confidenceInterval correlation covariance describe fCdf
  fQuantile fTest geometricMean harmonicMean histogram iqr kurtosis
  linearRegression mad max mean median min mode modes normalCdf normalPdf
  normalQuantile normalSample percentile poissonCdf poissonPmf proportionCi
  quartiles range sampleCovariance sampleStddev sampleVariance skewness stddev
  sum tCdf tPdf tQuantile tTest tTest2 variance weightedMean zscore; structs:
  Interval Regression Summary Test. Population statistics unless `sample*`;
  `kurtosis` is excess.
- **`strings`** - chars contains count endsWith fold graphemes indexOf
  isNormalized join lastIndexOf lower normalize replace replicate split
  startsWith trim trimLeft trimLeftSet trimPrefix trimRight trimRightSet trimSet
  trimSuffix upper. Rune-indexed; an empty substring, separator or old string
  throws.
- **`task`** - allocatedBytes cancel cancelled discard poll setAllocBudget wait
  waitAll waitAllTimeout waitAny waitAnyTimeout waitTimeout.
- **`term`** `[full]` - makeRaw readByte readByteTimeout restore size; structs:
  Size State.
- **`testing`** - assertContains assertEqual assertFalse assertNotEqual
  assertThrows assertThrowsArgs assertTrue report reset results run runArgs;
  structs: Result.
- **`time`** - add addDays addMonths addYears after before date dateTime day
  daysInMonth equal format fromHours fromIso fromIsoWeek fromMilliseconds
  fromMinutes fromSeconds fromUnix fromUnixMilliseconds fromUnixNanos hasZone
  hour hours inZone isLeapYear iso isoWeek isoWeekYear local milliseconds minute
  minutes month nanosecond now parse parseIn second seconds sleep startOf sub
  unix unixMilliseconds unixNanos utc weekday year yearDay zone; structs:
  Duration Time Zone; constants: PROGRAM_START UTC. A `Time` keeps its offset,
  not its zone: pass the name for DST (`inZone(t, "Europe/Vienna")`,
  `addMonths(t, 1, "Europe/Vienna")`); `sleep` takes a `Duration`.
- **`toml`** - append asBool asDatetime asDecimal asFloat asFloats asInt asInts
  asLocal asString asStrings decode encode encodePretty get has insert
  isDatetime keys length list map move remove scalar set typeOf; structs:
  DecodeOptions Local; types: Value.
- **`uuid`** - isValid parse v4 v7 version; constants: NIL. `v7` is
  time-ordered, not secret: `v4` for tokens.
- **`xml`** - append attr attrNS attrs children close decode element elementNS
  encode encodePretty findAll get has hasAttr hasAttrNS localName lookupPrefix
  namespace next nextElement reader setAttr setAttrNS setText tag text typeOf;
  structs: DecodeOptions Event; types: Reader Value. Path indices `name[k]` are
  1-based; namespaced names need a prefix map argument.
- **`yaml`** - append asBool asBytes asDatetime asDecimal asFloat asFloats asInt
  asInts asString asStrings decode decodeAll encode encodePretty get has insert
  isDatetime isNull keys length list map move remove scalar set typeOf; structs:
  DecodeOptions; types: Value. YAML 1.2: 1.1 numbers (`012`, `0b11`, `1_000`)
  throw, quote them.

## Module library (Jennifer-coded, brought in with `import`)

Bundled `.j` modules (Jennifer source, unlike the Go libraries above) in the
system module dir: `import "NAME.j";` (`import "./NAME.j" as NAME;` for a local
copy), then `NAME.fn(...)` / `NAME.Struct`. Conventions for every entry:

- **`[full]`**: module (or part) needing the default (full) `jennifer` binary:
  networking, `term`, `sql`, RSA/ECDSA. The rest also runs on `jennifer-tiny`.
- **Builders are value-semantic:** they return the updated value; thread it (`$f
  = feed.add($f, $e);`). In a function that updates in place; at top level or in
  a `try` each call copies the whole value, so prefer bulk forms (`addAll`,
  `setMany`, ...).
- **Errors** are `Error{kind: "<module>"}`, except protocol clients `acme amqp
  graphql http imap jsonrpc ldap mcp memcache mqtt ntp oauth pop redis rest s3
  s3presign smtp snmp soap webdav zmq`: each throws one struct of its own for every error of
  its kind (`rest.HttpError`, `smtp.SmtpError`, ...; `kind` + `message` + the
  server's status/codes as fields). Read fields only after matching `kind`; a
  param typed `Error` does not accept them. Also `ical.IcalError`,
  `vcard.VcardError`, `web.WebError`.
- **Strict:** malformed replies, files and options throw (no silent default or
  clamp). Credentials to a host that is not loopback need TLS unless opted in:
  `allowInsecureAuth` (`imap` `pop` `ldap` `smtp` `redis` `amqp` `mqtt` `zmq`
  options), `allowInsecureHttp` (`rest` `graphql` `jsonrpc` `soap` `mcp` `s3`
  `webdav` clients, `acme.connect` options). 8-bit mail as bytes:
  `imap.fetchBytes pop.retrieveBytes mime.parseBytes`.
- **Waits:** a client's `timeoutMs` bounds a stall; `deadlineMs` (`http` `redis`
  `amqp` `memcache` options, 0 none) bounds the whole call.
- Keyword names avoided: `listObjects readDir`, not `list`.

- **`acme`** `[full]` - accept authorization challenge connect dnsRecord
  downloadCertificate fetchCertificate fetchOrder finalizeOrder keyAuthorization
  order register waitAuthorization; structs: AcmeError Authorization Certificate
  Challenge Client Options Order OrderOptions PollOptions.
- **`amqp`** `[full]` - ack bindQueue cancelConsume close confirmSelect connect
  consume declareExchange declareQueue declareQuorumQueue get nack options
  publish publishMandatory publishText qos receiveDelivery waitConfirm
  withAllowInsecureAuth withPort withVhost; structs: AmqpError Conn Delivery
  Message Options Properties QueueInfo. `qos` before `consume`; `get` sets
  `empty` when no message is ready; after `confirmSelect`, `waitConfirm` once
  per publish.
- **`ansi`** - bgColor bgColor256 black blue bold color color256 cyan dim gray
  green italic magenta red reverse rgb rgbToColor256 strike strip style
  underline white yellow. Off unless a TTY; honours `NO_COLOR` and
  `FORCE_COLOR`.
- **`args`** - asBool asFloat asInt asList asString boolFlag choices command
  count countFlag dispatch flag floatFlag has intFlag listFlag parse parser
  positional positionalList positionalList1 positionalN positionalOpt required
  usage version; structs: Arg Command Parser Result. `-h`, `--help` and
  `--version` set `Result.done` and `helpText` instead of exiting.
- **`barcode`** - encode matrix png svg terminal; structs: Options Symbol;
  enums: SymbolKind; constants: MAX_PIXELS.
- **`bloom`** - add addAll deserialize mightContain new optimal serialize union;
  structs: Filter.
- **`cron`** - matches next parse; structs: Schedule. A calculator only: run
  your own `spawn` + `time.sleep` loop.
- **`csv`** - closeReader closeWriter dialect format formatSafe fromJson
  fromRecords parse readRow reader readerEof toJson toRecords writeRow
  writeRowSafe writer; structs: Dialect Reader Writer; constants:
  MAX_JSON_FIELDS MAX_RECORD_BYTES. `formatSafe` / `writeRowSafe` defuse
  spreadsheet formulas in untrusted cells.
- **`docblock`** - parse; structs: ConstDoc Diagnostic EnumDoc FileDoc FuncDoc
  ModuleDoc ParamDoc ReturnDoc StructDoc ThrowDoc. Reports, never enforces:
  drift and orphaned comments are `Diagnostic`s; an unknown tag is ignored.
- **`doctree`** - attr checkLinks children difference dropAt extensionName
  externalLinks findAll fitTo fromHtml fromJson get gray has headingStyle
  layoutPdf level losses noFill normalize number pageBreak pdfDefaults render
  renderHtml renderPdf renderPdfDoc renderText rgb text textOf toJson transform
  transformKinds typeOf; structs: Caps ExternalLink Fill HeadingStyle
  HtmlOptions HtmlReadOptions KindCaps LinkIssue Loss Meta MissingGlyph Node
  NumberOptions PdfOptions PdfResult TextOptions; constants: ANSI_CAPS HTML_CAPS
  PDF_CAPS TEXT_CAPS.
- **`dot`** - attributedEdge attributedNode digraph edge edgeAttr graph
  graphAttr node nodeAttr render; structs: Edge Graph Node.
- **`dotenv`** - autoload load loadCascade parse read readCascade resolve
  resolveFiles; structs: Options. Each file must pass `fs.readSecretBytes`'
  checks (0600, yours) unless `allowInsecureFiles`; real env vars win.
- **`feed`** - add addAll build entry entryAuthor entryCategory entryContent
  entryEnclosure entryId entryPublished entrySummary entryUpdated feed
  feedAuthor feedCategory feedUpdated hasEnclosure kind parse; structs:
  Enclosure Entry Feed.
- **`flatdb`** - append get getOr has keys length lock open openString remove
  save saveAs saveDefaults set toSql unlock update; structs: DB Lock Options
  SaveOptions SqlTable. Thread `$db = flatdb.save($db)`; a conflicting writer
  makes `save` throw: several writers use `update`.
- **`font`** - advance advanceGid advances ascender bbox capHeight data
  descender glyph glyphId glyphIds glyphPath isCff kern lineGap name numGlyphs
  open parse unitsPerEm xHeight; structs: Contour Font Glyph Point. No shaping,
  CFF2, variable axes or hinting.
- **`graphql`** `[full]` - basic bearer client errorCodes errorMessages
  hasErrors header query queryNamed tryQuery tryQueryNamed withBackoff withCA
  withRetries withSkipVerify withTimeout; structs: Client GraphqlError. An
  `errors` array throws even on 200 (`tryQuery` returns it); mutations are never
  retried.
- **`html`** - attr attrOf boolAttr element escape findAll get has hasAttr parse
  raw render renderAll renderAllXhtml renderXhtml safeUrl text unescape;
  structs: Attr Node; enums: NodeKind. `raw` is unescaped; pass data-driven
  `href` / `src` through `safeUrl`. Selector steps match direct children; there
  is no `//`.
- **`http`** `[full]` - basic close closeStream connect connectOver
  defaultOptions delete digestAuthorization exchange exchangeBytes get getBytes
  head header isCleartextRemote openStream options patch post put readStream
  request send sendBytes sendDigestAuth sendFile sendParts; structs:
  BytesExchange BytesResponse Exchange HttpError Options Response Session Stream
  StreamRead. Only `send` and `sendBytes` follow redirects and retry; a text
  body must be UTF-8 (`getBytes` for binary), else an `HttpError` with the
  `status` (0 without a response). Transport failures are `net.NetError`.
  `Options.socket` (`unix:/path`) replaces the URL's host; `connectOver` takes
  an open `net.Conn`.
- **`ical`** - add addAlarm addAttendee addExdate addRdate addTodo alarm
  attendee describe describeTodo encode event instantOf locate occurrences parse
  recur rule todo withAllDay withDue withOrganizer withStatus withZone; structs:
  Alarm Attendee Calendar Event IcalError Todo; constants: MAX_DEPTH.
- **`idna`** - isAscii toAscii toUnicode.
- **`imap`** `[full]` - addFlags append appendFlagged connect copy createFolder
  criteria done expunge fetch fetchAll fetchAllBytes fetchBytes fetchHeaders
  fetchMessage fetchPartial fetchPartialBytes flags folders idle logout move
  pollNotification receiveNotification removeFlags search selectFolder status
  supportsIdle; structs: Criteria Folder ImapError Notification Options Session
  Status.
- **`ipnet`** - aggregate broadcast compare contains equal firstUsable hostCount
  hosts isGlobal isLinkLocal isLoopback isMulticast isPrivate isUnspecified
  lastUsable netmask networkString next overlaps parse parseAddress prev scope
  split subnetOf toString unmap version; structs: Address Network; enums: Scope.
- **`jsonl`** - appendFile closeReader closeWriter decode encode hasMore
  openReader readFile readRecord readValue reader writeFile writeValue writer;
  structs: Reader Record Writer.
- **`jsonrpc`** `[full]` - call client dispatch handle notify parseReply
  withHeader; structs: Client RpcError; constants: INTERNAL_ERROR INVALID_PARAMS
  INVALID_REQUEST METHOD_NOT_FOUND PARSE_ERROR. `dispatch` takes the methods as
  a `map of string to func(json.Value)`; `handle` instead lets a client call
  every top-level function.
- **`jwt`** - decode header jwksKeys sign signWithKid verify verifyJwks
  verifyWithKeys; structs: Policy. `decode` / `header` do not verify. Without a
  `Policy`, `iss` / `aud` go unchecked and a token without `exp` passes. RS, PS,
  ES, ML-DSA need the default binary.
- **`kvstore`** - delete fileStore get inProcessStore incrWindow remoteStore set
  touch; structs: Backend; enums: Store. `ttlSec` 0 never expires; the memcache
  / redis backends need the default binary.
- **`label`** - barcodeAt box cab image new quantity render send textAt zpl;
  structs: BarcodeOptions CabSetup Device Field Label SendOptions TextOptions.
  Units are mm; `send` (port 9100) needs the default binary.
- **`ldap`** `[full]` - add addEntry allOf anyOf approx bind bindSasl change
  close connect delete deleteEntry directory entry equals escapeDnValue
  escapeFilterValue firstValue getEntry greaterOrEqual group hasEntry
  lessOrEqual listEntries listen modify modifyDn modifyEntry negate
  openDirectory parseFilter password passwordModify present search searchPaged
  serve serveOn setAttribute startTls substrings unbind values; structs:
  Attribute Change Conn Directory Entry LdapError Result; constants:
  INVALID_CREDENTIALS MOD_ADD MOD_DELETE MOD_REPLACE SCOPE_BASE SCOPE_ONE
  SCOPE_SUB SUCCESS. Escape untrusted text: `escapeFilterValue` in a filter,
  `escapeDnValue` in a DN; an empty bind password is refused.
- **`log`** - at debug error fatal info new toFile toStderr toSyslog warn with;
  structs: Logger. `toSyslog` needs the default binary; `fatal` exits 1.
- **`markdown`** - bullets codeBlock frontMatterMeta header link numbered parse
  style table tablePretty toAnsi toHtml toPdf toXhtml write; structs:
  HtmlOptions ParseOptions WriteOptions; constants: WRITE_CAPS. Maths and front
  matter are off by default (`ParseOptions`); `toHtml` escapes raw HTML unless
  `allowRawHtml`.
- **`mcp`** `[full]` - addPrompt addResource addTool callTool connect
  connectStdio getPrompt handle initialize listPrompts listResources listTools
  promptArg property readResource schema serveStdio server withHeader; structs:
  Client McpError Prompt PromptArg Resource Server Tool. Stateless: no SSE or
  sessions; handlers are top-level `func NAME(arg as json.Value)`.
- **`memcache`** `[full]` - add cas connect decr delete get getBytes getMulti
  gets incr kvStore quit set setBytes touch; structs: Item MemcacheError Options
  Session. Absent keys: `get` returns `""`, `incr` / `decr` -1.
- **`mime`** - address attachment attachmentBytes attachments body contentType
  data decodeWord disposition encode encodeWord filename findParts headerValue
  isAttachment multipartOf parse parseBytes parts text textBodies walk
  withHeader; structs: Header Part.
- **`mqtt`** `[full]` - connect disconnect ping poll publish publishBytes
  receive reconnect subscribe subscribeQos1; structs: Client Message MqttError
  Options PublishOptions Subscription Will; constants: MAX_PENDING
  MAX_PENDING_BYTES. Messages arriving during an ack wait queue on the `Client`;
  past `maxPending` / `maxPendingBytes`: "limit".
- **`multipart`** - build buildBoundary buildParts field file fileFrom isFile
  parse text; structs: BodyPart Built Part Streamed.
- **`myst`** - check frontMatter parse toAnsi toHtml toXhtml write; structs:
  Diagnostic Options WriteOptions; constants: WRITE_CAPS. Write MyST in raw
  `'...'` strings: cooked ones interpolate `{...}`.
- **`ntp`** `[full]` - query; structs: NtpError Options Result. Never sets the
  clock.
- **`oauth`** `[full]` - authorize authorizeParams awaitCode clientAssertion
  clientCredentials clientCredentialsJwt codeFromRedirect devicePoll deviceStart
  deviceWait discover discoverMetadata exchangeCode exchangeCodeRaw isExpired
  jwtAssertion jwtBearer load refresh save; structs: AuthRequest Config
  DeviceAuth DevicePoll Discovery OAuthError Token. Provider presets:
  `@deckyard/oauthext`.
- **`orm`** `[full]` - addColumn addForeignKey aggregate all alterColumn
  belongsTo column countRows createIndex createTable delete deleteWhere distinct
  dropColumn dropForeignKey dropIndexOn dropTable exists find findBy first from
  groupBy having insert insertMany insertReturning join joinRelation leftJoin
  limit load manyToMany offset oneToMany oneToOne orHaving orWhere orWhereIn
  orderBy page pluck related relatedOne renameColumn rightJoin rows save schema
  select selectAs selectLength session toSql transaction update updateWhere
  upsert where whereBetween whereIn whereNotIn whereNotNull whereNull with;
  structs: Column ColumnOptions Condition CreateOptions DropOptions ForeignKey
  ForeignKeyOptions Having Join JoinOptions Order Query Relation RelationData
  Rendered Result Schema SelectItem Session UpdateWhereOptions UpsertOptions
  WhereOptions WriteOptions; enums: ColumnKind Dialect RelationKind. Records are
  `map of string to string` (Bool `"true"` / `"false"`, Time ISO 8601 UTC, Bytes
  base64); a NULL column is absent, an unknown key throws. On MySQL a key
  `String` needs `maxLength`.
- **`password`** - complexity generate validate withClasses withLength
  withMinimums withSymbolSet withoutAmbiguous; structs: Report Schema Strength.
- **`pdf`** - addFont addFonts addImage addImages addPage addPages beginArtifact
  beginTag bookmark bookmarks color conformance destinations document draw
  drawImage endTag foldLine getCurrentPageNr getTotalPages goTo imageFrom info
  line link loadFont loadImage measureText measureTextUnicode page pageLabel
  pdfDate rect render setFooter setHeader setLang structure text textBlock
  textBlockUnicode textGlyphs textUnicode toWinAnsi wrapText wrapTextUnicode;
  structs: Document GlyphUse Image LinkAnnot LoadedFont NamedDest OutlineEntry
  Page PageLabel StructElem StructKid; enums: DrawOp; constants: STRUCT_TAGS.
  Points, origin bottom-left; `text` takes the standard-14 fonts, other scripts
  `loadFont` + `textUnicode`.
- **`plot`** - bar bars chart floats gantt histogram hline line points scatter
  series vline writeFile; structs: Options RefLine Series Task.
- **`pop`** `[full]` - connect count deleteMessage fetchAll fetchAllBytes
  listSizes noop quit reset retrieve retrieveBytes sizes stat top topBytes uidl
  uidlOne; structs: MessageId MessageSize Options PopError Session Stat.
- **`ratelimit`** - check fixedWindow peek slidingWindow; structs: Limiter
  Result. `check` counts the request, `peek` does not; limiters on one store
  share a key's count, so name the limit in the key (`login:IP`).
- **`redis`** `[full]` - command commandBytes connect decr del discard errorOf
  exec exists get getBytes hdel hget hgetAll hset incr keys kvStore llen lpop
  lpush lrange multi ping pipeline psubscribe publish punsubscribe quit
  receiveMessage rpush sadd scan scard set setBytes sismember smembers srem
  subscribe unsubscribe; structs: Message Options RedisError Reply ScanResult
  Session; constants: MAX_PENDING MAX_PENDING_BYTES. `subscribe` returns once
  confirmed; messages meanwhile stay queued.
- **`resque`** `[full]` - enqueue enqueueNamed fail namedArgs queueLength queues
  reserve reserveBlocking size; structs: Job. `reserve` returns an empty `class`
  once drained; a malformed job is a `"resque"` error, already popped, with the
  payload's start. `enqueue` writes Ruby's positional `args`, `enqueueNamed`
  php-resque's one map.
- **`rest`** `[full]` - basic bearer client delete get getJson paginate
  paginateCursor patch patchJson post postJson put putJson withBackoff withCA
  withHeader withRedirects withRetries withSkipVerify withTimeout; structs:
  Client HttpError Response. Plain verbs return a 4xx / 5xx as a `Response`;
  `getJson` and `paginate*` throw `HttpError`. Paths are not escaped:
  `uri.encode` each segment.
- **`ringbuffer`** - capacity first isEmpty isFull last new pop push size
  toList; structs: RingBuffer.
- **`rst`** - check docinfo parse parseChecked roleLink title toAnsi toHtml
  toXhtml write; structs: Diagnostic Options Result WriteOptions; constants:
  WRITE_CAPS. Lenient by default: `check` lists the problems, `strict: true`
  throws the first.
- **`s3`** `[full]` - abortMultipartUpload commonPrefixes
  completeMultipartUpload connect copy createMultipartUpload delete errorOf get
  getBytes head isTruncated listObjects listObjectsFrom nextContinuationToken
  objectKeys presign put putBytes uploadPart; structs: Client GetOptions
  ListOptions PutOptions S3Error. Calls return the `http.Response`: check
  `status`, `errorOf` builds the `S3Error`.
- **`s3presign`** - connect presign; structs: Client S3Error. `s3`'s presigning
  without the network: swap the import.
- **`sasl`** - bearer cram loginPass loginUser negotiate plain scramClientFinal
  scramClientFirst scramFinalToken scramStart scramVerify; structs: Scram.
- **`screen`** - begin box buffer clear clearBuffer clearLine decodeKey diff
  down end enterAlt exitAlt fill get hasKey hideCursor hline home left moveTo
  nextKey pollKey render right set setMany showCursor size startInput text
  textColor textMany up vline waitKey; structs: Buffer Input Key Plot Span.
  Output runs on both binaries, input needs the default one (`term`);
  coordinates are 0-based and clipped.
- **`semver`** - clean coerce compare diff eq gt gte gtr incMajor incMinor
  incPatch intersects isPrerelease isStable isValid lt lte ltr maxSatisfying
  minSatisfying minVersion neq outside parse rsort satisfies simplifyRange sort
  subset toString validRange; structs: Version.
- **`session`** - create destroy exists load rotate save touch. `save` returns
  false for a destroyed, rotated or expired id and never adopts a client's;
  `rotate` (on login and logout) returns the new id.
- **`smtp`** `[full]` - close open send sendOn; structs: Options Session
  SmtpError.
- **`snmp`** `[full]` - agent client get getNext intVar oidVar serve serveOn set
  stringVar varbind walk; structs: Agent Client Options SnmpError Varbind;
  constants: VERSION1 VERSION2C. v1 / v2c only, no v3 or traps.
- **`soap`** `[full]` - call connect contentType envelope faultElement
  faultEnvelope handle handleUnderstood isFault operation parse parseFault
  parseWsdl requestAction send senderFault values withBasicAuth withCA
  withDigestAuth withHeader withMaxBytes withSkipVerify withSoapHeader
  withTimeout withToken withVersion wsdlCall wsdlCallAt wsdlCallTo wsdlConnect
  wsdlRequest; structs: Client DigestCredentials Envelope Fault Reply Request
  Response SoapError Wsdl WsdlBinding WsdlCall WsdlOperation WsdlOptions
  WsdlPart WsdlPort; constants: DEFAULT_MAX_BYTES ERROR_KIND FAULT_KIND
  MAX_WSDL_DOCUMENTS SOAP11_NS SOAP12_NS WSDL_NS. `call` throws on a fault,
  `send` returns it in the `Reply`.
- **`sqlmigrate`** `[full]` - migrate migrationStatus rollbackMigrations;
  structs: Migration MigrationStatus. Versions sort lexically (zero-pad). An
  applied migration whose `up` changed, or one missing from the list, throws
  before anything runs. On MySQL keep one DDL statement per migration.
- **`sse`** `[full]` - close format next open parse; structs: Event Read
  SseError Stream.
- **`tengine`** - add newSet render; structs: Set. Not auto-escaped: pipe HTML
  through `html`. A trim marker needs white space (`{{- .x -}}`); a bare word or
  undefined variable throws.
- **`totp`** - generate generateAt generateSecret generateSecretN hotp keyUri
  verify verifyAt verifyWindow verifyWindowAt; structs: Options; enums:
  Algorithm. Zero `Options` = 6 digits, 30 s, SHA-1; secrets of at least 10
  bytes.
- **`transport`** - checkReceiveSize deadlineIn encrypted isLoopback timeLeft;
  structs: Deadline; enums: Security; constants: MAX_RECEIVED_BYTES. `redis`,
  `amqp` and `mqtt` refuse `Starttls`.
- **`uri`** - build buildQuery decode decodeForm encode encodeForm parse
  parseQuery resolve; structs: Uri. `parse` splits without validating; bad `%`
  escapes throw.
- **`validate`** - boolean byField check checkValue custom datetime email ensure
  ensureValue integer localize max maxLen messages min minLen noneOf number ok
  oneOf password pattern required url withMessage; structs: Failure Rule;
  constants: ERROR_KIND. Absent or blank fields pass every rule but `required`;
  anchor `pattern`s.
- **`vcard`** - addAddress addCategory addEmail addEmailTyped addPhone
  addPhoneTyped address addressTyped card encode encodeAll parse withBday
  withFullName withName withNickname withNote withOrg withPhoto withUrl;
  structs: Address Card Typed VcardError.
- **`web`** `[full]` - allocBudget basicAuth bearerToken before body bodyJson
  close cookie cors csrfCheck csrfToken delete etag events flush form formValue
  get header html isOpen joinRoute method mount multipartForm new notFound
  onError onServerError param patch path post put query rawQuery redirect
  remoteAddr remoteHost renewSession resetForError respond route run sendGzip
  sendJson serveDir serveFile serveOn sessionId setCookie setHeader stream text
  write writeBytes; structs: App BasicCredentials Context CookieOptions
  CorsOptions Place ResponseStream Route WebError. Handlers run concurrently:
  they read globals live, assigning one throws "runtime"; share state via `kv`,
  `session` or a channel. A throw is a logged 500. `path` is the matched route's
  form (`/admin/` reads `/admin`); `httpd.path` is the path as sent.
- **`webapi`** `[full]` - alias attach authenticator delete denied deprecate
  deprecatedSince discovery evaluate fail failFields feature formData get guard
  identity jsonData limitKey limiter mount negotiate new notFound onError page
  patch post public put queryData sendJson sendPage unauthorized validated
  wants; structs: Api Decision Identity Mount Page RouteDef RouteEntry Spec;
  enums: Auth Produces. Read checked input only via `validated(a, ctx)`.
- **`webdav`** `[full]` - clark cleanPath connect copy decodeHref delete
  encodeHref exists get mkdir mkdirAll move multistatus parseMultistatus
  propfind proppatch put readDir stat walk withBasicAuth withCA withHeader
  withSkipVerify withTimeout withToken; structs: Client GetOptions PutOptions
  Resource WebdavError; constants: DAV_NS ERROR_KIND MAX_WALK.
- **`webhook`** - sign signSlack signStripe signTimestamped signedHeaders verify
  verifySlack verifyStripe verifyTimestamped. Sign and verify the raw body; an
  empty secret throws.
- **`websocket`** `[full]` - close connect defaultOptions ping receive send
  sendBytes; structs: Conn Message Options.
- **`zmq`** `[full]` - accept acceptConn address close closeListener connect
  defaultOptions handshakeOn listen poll receive reply send sendText subscribe
  text unsubscribe; structs: Listener Message Options Socket ZmqError. One
  socket per peer connection; SUB receives nothing until `$s = zmq.subscribe($s,
  prefix)`; no CURVE, ipc, inproc or reconnect.
- **Decks since 0.28.0, no longer bundled** - `discord`, `gotify`, `influxdb`,
  `mactelnet`, `mikrotik`, `prometheus`, `slack`, `statsd`, `telegram`: `jvc add
  "@deckyard/NAME" ...`, `import "@deckyard/NAME/" as NAME;`
  ([Decks](#decks-packages)).

## Two complete programs

Hello, with a helper and a loop:

```jennifer
use io;

func fib(n as int) {
    if ($n < 2) { return $n; }
    return fib($n - 1) + fib($n - 2);
}

for (def i as int init 0; $i < 10; $i = $i + 1) {
    io.printf("fib(%d) = %d\n", $i, fib($i));
}
```

Structs, a list, and JSON:

```jennifer
use io;
use json;

def struct User {
    name as string,
    age as int
};

def users as list of User init [User{name: "ada", age: 36}, User{name: "bob", age: 41}];

for (def u in $users) {
    io.printf("%s is %d\n", $u.name, $u.age);
}

io.printf("%s\n", json.encode($users));   # [{"name":"ada","age":36},...]
```

## Common mistakes checklist (for the assistant)

- A variable without `$`? Add it. `$` on a constant or a `def` name? Remove it.
- `//` as a comment? It is floor division; comments are `#`. `5 / 2` is `2.5`.
- `&&` `||` `!`? `and` `or` `not`. `x += 1` or `x++`? `$x = $x + 1;`.
- A digit first or `_` in a variable name? Not allowed (only constants take `_`).
- `int(x)` / `string(x)`? `convert.toInt(x)` / `convert.toString(x)`.
- A map key that may be absent? Guard with `maps.has($m, key)`.
- `io.printf` without `use io;`? Every library is imported.
- A mutated copy expected to change the original? Value semantics: it does not.
