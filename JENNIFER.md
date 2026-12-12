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
  as int };`. Every field must be named, except: an `Error` literal may omit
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
  payload zeroed. Payload only through `match` (no `$enum.field`). Names any
  case (all-`UPPERCASE` is a constant, so no all-caps types).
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
  `&NAME` sigil, no anonymous-function / closure literal (yet). Powers the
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
- No shadowing: a function body may not `def` a name a top-level `def` uses (not
  even as a loop variable).

## Operators

- Arithmetic: `+  -  *  /  //  %`. `/` is float division; `//` is floor.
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
- Functions are **top-level only** (not nested). Recursion works.
- Bodies see globals; a **parameter** may shadow one (a `def` may not). No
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
$m["a"];           # read (missing key is an error - test with maps.has)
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
(amortized O(N) for N items). So does the update shape `$v = f(..., $v, ...)`
for `lists.push`, `binary.concat`, `binary.setInt` / `setUint` / `setFloat` and
`maps.delete` (also `$s.a = f(..., $s.a, ...)` through fields): `$v` named once
on the right, a function local or a top-level variable assigned at top level,
not a `for` variable. Otherwise the argument is copied, O(N) per call.

**Thread a growing accumulator through a call only as `$acc = f($acc, ...)` in a
function.** A `list` / `bytes` / struct argument is copied on a call, so passing
a growing accumulator to a helper each iteration is O(N^2) (tell: smaller
batches run slower). Inside a function, outside a `try`, `$acc = addTo($acc,
v);` on a local or parameter moves the value in and back: O(1) (so does `def out
init $acc;` on `$acc`'s last use); at top level, on a global or in a `try` it
copies. Simplest: the helper returns just the piece and the caller appends,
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
`channel` operations, `task` waits and socket reads wake with it (module code
too). Another blocking call (`net.accept`, `term.readByte`) sees it only when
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
`select` on a closed one - drain with `while ($open) { try {
process(channel.recv($ch)); } catch (e) { if ($e.kind != "closed") { throw $e; }
$open = false; } }`), `close`, `select([...])` (fan-in: next value from any open
channel), `recvTimeout(ch, ms)` (kind `"timeout"`, nothing taken),
`selectTimeout(chs, ms)`, `size` / `capacity`. A shared handle; the values
through it are copied. `channel` is a contextual keyword (a type only in
`channel of T`).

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
  type-checks and `a.Point` / `b.Point` are distinct. An exported struct/func
  may not expose a private struct. `export` outside a module (a `run` script) is
  a parse error. A co-located `MODULE_test.j` white-box overlay runs under
  `jennifer test`.
- **Requirement header**: comment pragmas in a file's header block, checked at
  read time (program, each module and `include`d file).
  `# pragma-jennifer-version: >=0.25.0` is a floor, optionally capped
  (`>=0.25.0 <0.26.0`), one per file, no `-rc` / `+build` on a bound; a `-dev`
  build passes every floor and fails every cap.
  `# pragma-jennifer-capability: net` (`net` `exec` `sql`, none on
  `jennifer-tiny`) accumulates. A mismatch or malformed directive aborts. At
  runtime: `meta.hasCapability("net")` / `meta.CAPABILITIES`.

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

## Standard library (all namespaced, all opt-in via `use`)

Call as `LIB.name(...)` after `use LIB;`. Argument order everywhere (your own
modules too): handle, algorithm / format / codec name, subject, other
parameters, optional last. **`[full]`** = library (or part) needing the default
`jennifer` binary; `jennifer-tiny` stubs it. Outside data read as `string`
(`io` / `fs` text reads, `os.run` / `wait` output) throws on invalid UTF-8,
naming the byte offset; read `bytes` for binary data; `httpd` answers such a
request 400. Notation: `f(a)->T`; caps and timeouts `0=default`, `MAX_INT` (=
`math.MAX_INT`) none, `<0 throws`. An `xWith` takes one options struct, last;
a parser's fixed safety bounds (size, depth, nodes) throw `"limit"`.
**Deprecated** names are not listed; `jennifer lint` names the replacement at a
call of a deprecated (L301) or removed (L302) name, `jennifer fix -w`
rewrites it.

- **`io`** - `printf` (stdout)/`eprintf` (stderr)/`sprintf` (to string); verbs
  `%d %f %s %t %v %a`, modifiers `%verb|key=value` (`pad`, `align`, `base`,
  `prec`, `sign`, `fill`, `group`, `case`, ...); `%a` (list/map) takes `prec
  trim sci base sign mode case` per element (`%a|prec=2`). A bare modifier value
  ends at the first non-`[A-Za-z0-9_]` char; quote others: `%a|sep=" | "`. No C
  flags: `%-20s` is `%s|pad=20|align=left`; lint L117 checks them. `prec` rounds
  half-even on the shortest decimal (`2.345` -> `2.34`). Input `readLine
  readLines eof`, binary `readBytes readChars`.
- **`convert`** - `toInt toFloat toString toBool` (type names are keywords),
  `typeOf`, `objectType`, `fromCodepoint toCodepoint`. `toInt(s, radix)`: bare
  digits, base 2/8/10/16 (strip `0x`); inverse `io.sprintf("%d|base=16", n)`.
  Text->bytes: `encoding.encode("utf-8", s)`; float->int: `math.trunc round
  floor ceil` (`toInt` takes only an integral float).
- **`math`** - `abs min max sqrt pow floor ceil round trunc sign cbrt hypot`;
  `sin cos tan asin acos atan atan2 sinh cosh tanh asinh acosh atanh` (radians);
  `exp expm1 ln log10 log2 log1p log`(x, base); `factorial comb perm gcd lcm`;
  `rand randInt randSeed` (not crypto-grade); `erf erfc gamma lgamma beta lbeta
  regGammaP regGammaQ regBetaI`; `PI E TAU MAX_INT MIN_INT`. `floor ceil round
  trunc` -> int; undefined results throw (no NaN).
- **`decimal`** - exact base-10 in opaque `decimal.Decimal`; operands Decimal,
  `int` or decimal string (`"12.34"`), never float (`from(f)` converts). `add
  sub mul sum`/`pow(d, n)`; `div(a, b)` exact or throws, `divRound(a, b,
  scale)`/`divRoundWith(a, b, scale, RoundOptions{mode})` round; `round(d,
  scale)`/`roundWith(d, scale, RoundOptions{mode})`; modes `"half-even"` (default)
  `"half-up"` `"half-down"` `"up"` `"down"` `"ceiling"` `"floor"`. `==` numeric
  (`1.0 == 1.00`), `%v` keeps scale; order via `compare(a, b)` (`<` throws);
  `sign scale isInteger normalize neg abs`; `toInt` (exact only)/`toFloat`;
  text: `convert.toString` or `%v`. Big integers = scale-0; >1,000,000 digits (tiny
  100,000): `"limit"`.
- **`stats`** - over `list of int`/`float`: `mean median mode modes
  geometricMean harmonicMean weightedMean variance stddev sampleVariance
  sampleStddev range iqr mad skewness kurtosis percentile quartiles min max sum
  zscore correlation covariance sampleCovariance describe` (population unless
  `sample*`; `kurtosis` excess; `min max mode modes range sum` keep the input
  kind; `describe -> Summary`); `normalPdf/Cdf/Quantile/Sample`,
  `tPdf/tCdf/tQuantile`, `chiSquareCdf/Quantile`, `fCdf/fQuantile`,
  `binomialPmf/Cdf`, `poissonPmf/Cdf`; `linearRegression` (multiple: `ml`),
  `confidenceInterval`, `proportionCi` (wald/wilson/clopper-pearson), `tTest
  tTest2`, `chiSquareTest`, `fTest`, `anova`, `histogram` -> `Regression
  Interval Test`.Undefined results throw; no `prob` library.
- **`ml`** - a fit returns an immutable `ml.Model` for `predict transform
  predictProba`. `linearRegression ridge lasso kNNRegressor
  decisionTreeRegressor randomForestRegressor kNN naiveBayes logisticRegression
  decisionTree randomForest kMeans pca standardScaler minMaxScaler`;
  hyper-parameters: `xWith(X, y, LogisticOptions`/`TreeOptions
  ForestOptions`/`KMeansOptions)`. `coefficients intercept centroids
  components explainedVariance featureImportances`; `trainTestSplit -> Split`,
  `kFold -> list of Fold`, `polynomialFeatures`; `accuracy precision recall f1
  confusionMatrix rocAuc logLoss rmse mse mae r2`.X: rows (`list of list of
  float/int`), y: list; `math.randSeed` repeats.
- **`linalg`** - vectors (`list of float`): `dot distance cross normalize`;
  matrices (`list of list of float`): `transpose trace determinant inverse solve
  identity zeros shape`; either: `norm scale add sub`; `matmul` matrix*matrix,
  matrix*vector, vector*matrix (two vectors: `dot`).Bad shapes, singular
  matrices, zero vector `normalize`, overflow throw.
- **`strings`** - `upper lower fold contains startsWith endsWith indexOf
  lastIndexOf count trim trimLeft trimRight trimPrefix trimSuffix replace
  replicate split chars join`, `trimSet trimLeftSet`/`trimRightSet(s, cutset)`
  (any rune of `cutset`); rune-indexed (`indexOf(s, sub[, from])`); empty `sub
  sep old` throws. `graphemes(s)`: user-perceived characters (UAX #29, "e" +
  U+0301 or a flag is one). `fold` strips Latin diacritics, keeps case: compare
  `lower(fold(a)) == lower(fold(b))`.
- **`lists`** - `push first last reverse sort contains indexOf mismatch concat
  replicate shuffle unique`, `range(a, b, step)` (stepped/counting down; consecutive
  ints: `a..b`); higher-order `map filter reduce find any all sortBy sortWith`
  (take `func` values; `sortWith` `cmp(a, b)` int, <0 puts `a` first).
  Non-mutating. `mismatch(a, b[, from])`: first differing index or `-1`.
- **`heap`** - priority queue as a value: `new(keyFn) -> heap.Heap`,
  `newWith(keyFn, heap.Options{order: "max"})`, `$h = push($h, x)`, `peek`,
  `$h = pop($h)` (smallest key first, largest with `"max"`; equal keys in
  push order), `size`. Keys: int/float, string or bool, one kind per heap.
  Persistent (copies are free). Empty `peek`/`pop` throws.
- **`binary`** - bulk `bytes` ops (`bytes` is a keyword): `make(n[, fill])` (`n`
  <= 256 MiB, 32 MiB tiny; the only sized buffer), `concat`, `join(parts[,
  sep])`, `indexOf(haystack, needle[, from[, limit]])` (byte offsets; `limit`
  bounds the scan), `contains`, `split`, `startsWith`, `endsWith`, `bitXor
  bitAnd`/`bitOr(data, key)`(key repeated), `bitNot(data)`; `readInt`/
  `readUint(order, b, offset, size)` (size 1/2/4/8, order `"le"`/`"be"`),
  `readFloat` (4/8; NaN/Inf throw), `readInts`/`readFloats(order, b, offset,
  count, size[, stride])`. Writers: `fromInt`/`fromUint`/`fromFloat(order, n,
  size)`, `fromInts`/`fromFloats(order, xs, size)` -> bytes; `setInt`/`setUint`/
  `setFloat(order, b, offset, n, size)` return a copy (`$b = ...`). Out of the
  size's range (`fromUint(.., 256, 1)`, beyond float32) throws, never
  truncates; float32 rounds to nearest. `concat` in a loop is O(n^2): append
  `$out[] = byte` or `join` a `list of bytes`.
- **`maps`** - `keys values has delete merge`, `without(m, keys)` (one copy),
  `intersect(a, b)` (a's entries with a key in b). `has` before reading a
  maybe-missing key. A set is a `map of K to bool`.
- **`os`** - `getEnv setEnv unsetEnv hasEnv` (true for `""`), `getEnvBytes`,
  `argsBytes()` (`getEnv ARGS` throw `"os"` on non-UTF-8; flags: `args` module),
  `isTerminal`, `cwd homeDir tempDir`. Blocking `run(argv[, stdin]) ->
  Result{exitCode, stdout, stderr}`; `spawn(argv)`/`spawnWith(argv,
  SpawnOptions{stdout, stderr, dir, env, cleanEnv, group})` -> `Process{handle,
  pid}`, `wait`/`waitTimeout(p, ms)` (`"timeout"`, child keeps running)/`poll
  kill release`; `runBytes waitBytes waitBytesTimeout` -> `BytesResult{exitCode,
  stdout, stderr as bytes, truncated}`; streams `""` (capture), `"inherit"`,
  `"discard"` or a path with `/`. `env` adds to the inherited environment
  (`cleanEnv: true`: only `env`); `group: true` (Unix) makes the child a process
  group leader, and `signal(p, name)` (`"term" "kill" "int" "hup" "quit" "usr1"
  "usr2"`) then reaches the whole group; `kill` = TERM to the child alone.
  `catchSignal(name)`/`gotSignal(name)`: `"int" "term" "hup" "usr2"` (`"usr1"`
  reserved). `PLATFORM ARCH NCPU EOL DIRSEP PATHSEP ARGS`.
- **`path`** - path strings, no I/O: `base dir ext stem join clean isAbs`,
  `split(p) -> [dir, file]`, host separator. Not a filename sanitizer.
- **`json`** - `encode encodePretty decode` into opaque `json.Value`, read by
  JSON Pointer (`get asInt asString typeOf has keys length`/...; lists `asFloats
  asInts asStrings`), edited by non-mutating `set insert append remove move`.
  `typeOf(v, ptr)` = `"missing"` for an absent pointer. Repeated key: decode
  error. Integer past int64 keeps its digits: `asInt` refuses, `asDecimal ->
  decimal.Decimal` reads it (also `yaml`; `toml` refuses at decode); `asFloat`
  refuses an int a float cannot hold. Build in one step: `json.list(xs)`/
  `json.map(m)`, not a `set` per item; one scalar: `json.scalar(x)` (also
  `yaml toml cbor msgpack`). `encodeWith(v, EncodeOptions{indent
  sortKeys rawHtml canonical})`; `mergePatch(target, patch)` RFC 7386.
  `decodeWith(s, DecodeOptions{maxDepth, maxNodes})`only lowers caps (1000/2M);
  cap reached: `"limit"`. Same `decodeWith` in `toml`, `yaml`, `xml`, `asn1`
  (asn1 takes bytes, xml adds `namespaces`).
- **`asn1`** - BER decode/DER encode, `json`-shaped: `decode(bytes)`/
  `decodeWith` `-> asn1.Value` with child-index pointers (`typeOf tagClass
  tagNumber isConstructed get has length asInt asBool asString asBytes asOid
  isNull`); build `integer enumerated boolean null octetString utf8String
  printableString ia5String oid sequence set`, `tagged` (explicit)/`retag`
  (implicit), then `encode(v)`.
- **`protobuf`** - wire format, no schema: `decode(b) -> list of Field{number,
  wire, value, data}` (one level, wire order; `wire` `"varint" "fixed64"
  "bytes" "fixed32"`; nested: `decode($f.data)`), `decodeWith(b, DecodeOptions{maxFields})` (lower only), `encode(fields)`, `find`/
  `first(fields, n)`. Read `asSint` (zigzag/sfixed) `asUint64` (>= 2^63 throws)
  `asBool asFloat asDouble asString`, `asPacked(kind, f) -> list` (`"int32"
  "sint64" "double" "bool"`/...); exact text of any value (uint64 >= 2^63,
  `"NaN"`, `"Infinity"`, shortest float32 digits): `asText(kind, f)`,
  `asPackedText(kind, f) -> list of string`; build `varintField sintField fixed32Field
  fixed64Field floatField doubleField boolField stringField bytesField
  messageField packedField(kind, n, values)`. Framing: `varintBytes`,
  `readVarint(b, off) -> VarintRead{value, next}`, `delimited`,
  `readDelimited -> DelimitedRead{data, next}`. Groups refused; errors
  `ProtobufError{kind, message, offset}`.
- **`cbor`** - RFC 8949, the `json` API on `cbor.Value` (`decode(bytes)`,
  `encode -> bytes`: sorted keys, shortest floats) plus `asBytes`, tags 0/1 as
  datetime, int map keys (`"/-1"`, `keyKinds`, `setIntKey(v, ptr, k, val)`,
  int keys of a Jennifer map). Other tags, `undefined`, duplicate keys, ints
  past int64: `CborError{kind, message, offset}`.
- **`msgpack`** - the same on `msgpack.Value`: smallest formats, map order
  kept, timestamp ext -> datetime, other ext types refused; `MsgpackError`.
- **`toml`** - TOML 1.0, the `json` API name for name, plus `asDatetime` (offset
  date-time only) and `asLocal -> toml.Local{year, month, day, hour, minute,
  second, nanosecond}` (`typeOf` `"local-datetime" "local-date" "local-time"`).
  Jennifer's config format.
- **`xml`** - `decode encode encodePretty` over an `xml.Value` element tree:
  `tag text attr hasAttr attrs children typeOf`; paths `name`, `name[k]`
  (1-based), `*`, `*:local` in `get findAll has`; build `element setAttr setText
  append`. Namespaces: `localName namespace lookupPrefix attrNS hasAttrNS`, a
  prefix map as 3rd path argument (`xml.findAll($r, "k:Document", {"k":
  KML_URI})`), fragments via `decodeWith($frag, DecodeOptions{namespaces: {"p":
  URI}})`; build `elementNS setAttrNS`. C0 controls but tab/LF/CR, U+FFFE,
  U+FFFF: error. Streaming: `reader(string|bytes)`/`readerWith(src,
  DecodeOptions)`, `next nextElement(r, step[, ns])`, optional `close` ->
  `xml.Event{kind tag text depth node}`; copies share the cursor.
- **`yaml`** - YAML 1.2, the `json` API name for name (`decode` one document,
  `decodeAll`; `encode` flow, `encodePretty` block), plus `asDatetime isDatetime
  isNull asBytes` (`!!binary`). Anchors, aliases, `<<` merges resolve. YAML 1.1
  numbers (`012`, `0b11`, `1_000`) are errors: quote.
- **`intl`** - message catalogs: `load(lang, catalog)` (first = default),
  `setLocale locale`, `tr(key[, params])`, `%name%` placeholders (`%%` for `%`),
  fallback locale -> base language -> default -> key. Not `i18n`; no `_()`.
  `formatNumber(locale, value, digits)` (int/float/`decimal.Decimal`, 0-20
  digits, half-even): CLDR separators and grouping (`de` `1.234,5`). Locale
  tags: `_` = `-`, any case; `setLocale` needs a catalog for the tag or its
  language; misuse throws `"runtime"`.
- **`httpd`** `[full]` - HTTP/1.1 server engine, a pull loop: `listen(addr) ->
  Server`/`listenWith(addr, Options{maxBodyBytes, maxInFlight,
  respondTimeoutMs, bodyTimeoutMs, writeTimeoutMs, maxHeaderBytes, dirListing,
  followSymlinks, etag, certPem, keyPem, minVersion, keyExchange})`(`certPem` +
  `keyPem`: TLS + HTTP/2, 1.2 suites AEAD only; `minVersion` `"1.2"`/`"1.3"`,
  `keyExchange` `"default"`/`"hybrid"` (ML-KEM hybrids only, TLS 1.3)/
  `"classical"`, `""` = default, other values `"runtime"`);
  `maxInFlight x maxBodyBytes` must fit `setMaxBufferBudget(bytes)`/
  `setMaxBufferBudgetFromRAM(fraction)`. Loop `accept($srv) -> Request`,
  `respond($req, status, body)`; `method path query rawQuery header host body
  remoteAddr`, `setHeader`, `serveFile serveDir`, `etag($req, tag)` (true = 304
  sent, stop), `isOpen timedOut`, `setRequestValue requestValue`, `shutdown`.
  Paths never hold `.`/`..`; path/query/headers are UTF-8 (else 400);
  `serveDir` hides dotfiles but `.well-known/`, 404s a symlink out of `root`
  (`followSymlinks`). `spawn` several accept loops for a pool. After `shutdown`
  and on a finished request, calls throw `"closed"`.
- **`term`** `[full]` - `makeRaw(stream) -> State`/`restore(state)`,
  `size(stream) -> Size{rows, cols}` (throws off a terminal), `readByte()`/
  `readByteTimeout(ms)` (`0` polls; `"closed"` at end of input, `"timeout"`).
  Not in the REPL. Output-only TUIs: `ansi` + `os.isTerminal`.
- **`serial`**, **`spi`**, **`i2c`**, **`gpio`** `[full]`, Linux only -
  `serial.open(path, baud) -> Port` (raw 8N1, exclusive; `read write flush
  close`; parity error `"serial"` with offset; `openWith(path, Options)` adds
  `flowControl` `"none"|"rtscts"|"xonxoff"`, `shared`; `setReadDeadline
  setWriteDeadline` as in `net`; `"timeout"`, `"closed"` also on hangup);
  `spi.open(path)` = `openWith(path, Options{mode, speedHz, bitsPerWord})` ->
  `Device`, `transfer(dev, bytes)` (over spidev bufsiz: `"limit"`);
  `i2c.open(path, addr) -> Bus`, `read write`/`readReg(bus, reg, n)`/
  `writeReg`/`writeRead(bus, data, n)` (repeated start; >8192 bytes:
  `"limit"`); `gpio.open(path) -> Chip` over `/dev/gpiochipN`, `setup(chip, pin,
  IN | OUT)`/`read write release`/`close(chip)`.
- **`sql`** `[full]` - MySQL/MariaDB/PostgreSQL (no SQLite): `open(driver, dsn)`
  = `openWith(driver, dsn, Options{allowInsecure, queryTimeoutMs})`, driver
  `"mysql" "postgres"` (`queryTimeoutMs` 0=30 s). A DSN to another host gets
  verified TLS (`sslmode=verify-full`/`tls=true`), weaker modes need
  `allowInsecure`; Unix socket/loopback used as written (`localhost` dials
  127.0.0.1/::1, never DNS). `query(target, sql,
  params...) -> Rows`/`exec -> Result{affected, lastId}` (-1 unknown) on a
  Connection or Tx; `next` + `asInt asFloat asString asBool asBytes isNull`
  (column index or name), `columns(rows) -> list of string`; `begin commit
  rollback`; `prepare(conn, sql) -> Statement`, `queryStmt(stmt, params...)`/
  `execStmt closeStmt`. Values bind only through placeholders (one `list`
  argument spreads). Closed handle or ended Tx: `"closed"`; `close closeStmt
  closeRows`, `rollback` of an ended Tx: no-ops (defer-safe); second `commit`
  throws. Errors `"sql"` (always `SqlError{kind, message, code, sqlState}`),
  `"timeout"`, `"net"`.
- **`time`** - `Time Duration Zone`. `now`; `unix unixMilliseconds unixNanos`,
  `fromUnix fromUnixMilliseconds fromUnixNanos`; `year month day hour minute
  second nanosecond weekday`; durations `fromSeconds fromMilliseconds
  fromMinutes fromHours`, `seconds milliseconds minutes hours` (not `toMillis`);
  `add sub before after equal`; `zone inZone local utc`; `sleep` (`0` returns,
  <0 throws); strftime `format parse` (`%d|pad=0` unpadded); `iso fromIso`;
  `UTC`, `PROGRAM_START`. IANA names with DST: `inZone($t, "Europe/Vienna")`,
  `parseIn(s, layout, name)` (gap: offset before it; overlap: earlier
  instant), `hasZone`. A `Time` keeps the offset, not the zone.
- **`fs`** - whole file `readString readBytes` (>256 MiB, tiny 32 MiB: error,
  use a handle), `writeString writeBytes`, `appendString`/`appendBytes(path,
  content)` (creates), `writeNew(path, content)` (fails if it exists: the lock
  primitive), `readSecretBytes readSecretString` (refuse a non-regular file,
  group/other bits, or not yours; read-only mount, e.g. `/run/secrets`: only
  group/other write bits; `"fs"`; >1 MiB `"limit"`), `exists isFile isDir stat
  realpath readlink symlink mkfifo chmod chown mkdir mkdirAll remove removeAll
  rename` (atomic replace: write temp, `sync`, rename, then `syncDir(dir)`
  makes the name durable; no-op on Windows), `list walk` (non-UTF-8 name:
  `"fs"`, also `readlink realpath`; `listBytes walkBytes` give `bytes` names),
  `makeTempFile makeTempDir`, `fs.File` handles (`open`, `readLine`, ...,
  `sync`, `close`; `seek(f, offset)` from the start, not on append; `tell(f)`
  = logical position), polling `watch(path)`/`watchWith(path,
  WatchOptions{intervalMs})` -> `Watcher` (`next hasEvent close`).
- **`net`** `[full]` - TCP `connect(addr)`/`connectWith(addr,
  ConnectOptions{timeoutMs, tls, tlsOptions})`/`listen accept
  readBytes` (empty once the peer closed)/`writeBytes readAll readN` (>256 MiB
  per call: `"limit"`, also `recvFrom`; `readAllWith(conn,
  ReadOptions{maxBytes})`, `math.MAX_INT` none). `timeoutMs` (0=30 s) bounds connect +
  handshake or a lookup, never later reads; for streams `setReadDeadline
  setWriteDeadline` (ms, whole exchange) and `setIdleTimeout` (a stall), `0`
  clears. Errors `"timeout"`, `"closed"`, `"net"` = `NetError{kind, message, op,
  reason, sent, replied}` (reason `refused reset unreachable dns tls closed
  other`); bad address `"runtime"`. `abort(conn)` resets. TLS `connectTLS(addr[,
  TLSOptions])`/`startTLS(conn[, TLSOptions])`/`startTLSWith(conn,
  ConnectOptions)` (`TLSOptions{skipVerify, caCert, minVersion, keyExchange}`,
  the last two as in `httpd.Options`); UDP `listenUDP sendTo`/
  `recvFrom -> Datagram{data, peer, truncated}`/`setBroadcast bindToDevice`;
  DNS `lookup reverseLookup lookupWith reverseLookupWith` (`LookupOptions{
  timeoutMs, dnsServers}`; `dnsServers` `"ip"`/`"ip:port"`: only those); `close address`. `unix:path`/`unix:@abs`
  streams, `unixgram:` on the UDP calls; `peerCred`; `Fd`: `fdOf writeWithFds
  readWithFds fdToFile fdToConn fdToListener inheritedFd` (`close` takes a `Fd`). Resolver: `$JENNIFER_RESOLV_CONF`/
  `$JENNIFER_HOSTS`, else `<PREFIX>/etc`, `/etc`.
- **`regex`** - RE2: `matches find findAll replace split escape`; `Match{text,
  start, end, groups, groupsNamed}` (rune indices, `start == -1` = no match).
  Patterns cached.
- **`hash`** - `compute(algo, b)` (`"md5" "sha256" "sha3-256"
  "blake2b-256"`/...), `hmac(algo, message, key)`, constant-time `equal`,
  streaming `stream update finalize discard` (then `update finalize` throw
  `"closed"`).
- **`crc`** - CRC-32/CRC-64 over `bytes`, shaped like `hash`.
- **`crypto`** - `randBytes(n)`/`randInt(lo, hi)` (crypto-grade);
  `deriveKey(algo, secret, salt, length, KdfParams{...})` (`"hkdf-<hash>"`
  `info`, `"pbkdf2-<hash>"` `iterations`, `"argon2id"` `time memoryKiB threads`,
  `"scrypt"` `n r p`; no defaults); `hashPassword(algo, pw) -> string`
  (`"argon2id" "bcrypt" "scrypt"`)/`verifyPassword(pw, hash) -> bool` (`pw` is
  `bytes`). `encrypt(algo, plaintext, key, nonce, aad)`/`decrypt` (`"aes-gcm"
  "chacha20-poly1305"` nonce 12, `"xchacha20-poly1305"` 24; never reuse; tag
  appended); `blockEncrypt(algo, data, key, iv)`/`blockDecrypt`
  (`"aes-ecb-nopad"`/`-pkcs7`, `"aes-cbc-*"`, `"aes-ctr"`, `"aes-cfb"`, `"rc4"`; no
  MAC, interop only); `sign(algo, msg, priv)`/`verify(algo, msg, sig, pub)`
  (`"ed25519"`, `"mldsa44" "mldsa65" "mldsa87"`, `"rsa-pkcs1-sha256"`..,
  `"rsa-pss-sha256"`.., `"ecdsa-sha256"`.. JOSE R||S); `keypair(algo) ->
  Keypair{public, private}`/`publicKey(algo, priv)` (`"ed25519" "x25519"
  "mlkem768" "mlkem1024" "mlkem768x25519" "mlkem1024p384" "mlkem768p256"
  "mldsa44"`.. raw bytes,
  `"rsa2048"`../`"p256"`.. PEM); `agree("x25519", priv, peerPub)`;
  `encapsulate("mlkem768"|"mlkem1024", pub)`/`decapsulate`; `wrap(algo,
  plaintext, pub)`/`unwrap` (`"rsa-oaep-sha256"`/`-sha1`, `"nacl-sealedbox"`,
  `"hpke-mlkem768x25519"`, `"hpke-mlkem1024p384"`, `"hpke-mlkem768p256"`
  post-quantum hybrids); `privateKeyPem`/`publicKeyPem(algo, key)` and
  `privateKeyFromPem`/`publicKeyFromPem(algo, pem)` (`"ed25519" "x25519"
  "mldsa44"`..: PKCS#8 / PKIX); `jwkPublic`/`jwkToPem -> bytes`/`csr` (RSA,
  EC, Ed25519, ML-DSA PEM). `[full]`: RSA, ECDSA, ML-KEM, HPKE, ML-DSA, JWK,
  CSR, PEM.
- **`compress`** - `pack unpack` for `"gzip" "zlib" "deflate"` (`packWith` /
  `streamWith` take `PackOptions{level}`: `"fast" "default" "best"`) and
  `"lzw"` (PDF / TIFF, early change), streaming
  `compress.Stream` (as `hash`; not lzw). `unpack(algo, b)` output cap 256 MiB
  (`"limit"`); `unpackWith(algo, b, UnpackOptions{maxBytes, lateChange})`.
  zlib/deflate/lzw refuse trailing bytes; gzip reads every member.
- **`images`** - opaque immutable 8-bit RGBA `images.Image`. `decode(bytes)`/
  `decodeWith(bytes, DecodeOptions{maxPixels})` (PNG/JPEG/GIF; 64 Mpx, tiny 8
  Mpx; `"limit"`), `info(bytes) -> Info{format, width, height}`, `encode("png" |
  "jpeg" | "gif", img)`/`encodeWith(..., EncodeOptions{quality})`; `create(w,
  h[, color])`/`fromPixels(w, h,
  rgba)`; `width height`/`pixel(img, x, y) -> Color{r, g, b, a}`/
  `pixels(img)` (RGBA)/`colorPixels` (RGB)/`alphaPixels`; `rgb`/
  `hex("#rrggbb[aa]")` (`Color{}` omitted `a` is 0); `crop`/`resize(img, w,
  h)` (0 keeps aspect)/`fit`, `resizeWith`/`fitWith(..., ResizeOptions{filter:
  "catmullrom" | "bilinear" | "nearest"})`/`rotate flip
  grayscale threshold dither fill`/`draw(dst, src, x, y)`. No `setPixel`: edit
  `pixels`, `fromPixels`.
- **`archive`** - tar/zip/tar.gz over `bytes`: `pack unpack` of `list of
  Entry{name, data, mode, mtime, stored}` (`stored`: a zip member written
  uncompressed, no extra field: ODF / EPUB `mimetype` first). `unpack`
  refuses absolute names, `..`, special files (`unpackWith(format, b,
  UnpackOptions{skipSpecial: true})` skips them).
- **`encoding`** - `isAscii lenBytes lenRunes`; `toText fromText` with `hex
  base32 base64 base64-url ascii85 z85 quoted-printable uri-percent
  uri-form`(decode canonical only: no line breaks, exact padding, `=XX`; hex
  either case); text <-> bytes only via `encode`/`decode(codec, ...)`:
  `utf-8`, `utf-16 utf-32` (`le be` no mark; plain: BOM, else big-endian),
  `ascii`, `iso-8859-*`, `windows-*`, `macintosh`, `ebcdic`; strict, exact
  names. Request parsers `parseForm(text)`/`parseCookies(header)`/
  `parseMultipart(contentType, body)` (malformed `"encoding"`, caps `"limit"`).
- **`uuid`** - `v4()` (crypto-grade)/`v7()` (time-ordered, not secret), `parse
  isValid version`, `NIL`.
- **`meta`** - `VERSION BUILD SYSMODDIR CAPABILITIES`, `hasCapability(name)`
  (`"net" "exec" "sql"`); `call(name, args...)`/`defined(name)`, `callMain
  definedMain` (in the entry program: a module calls its host's handlers).
- **`plugin`** - `load(path) -> Module{name, path}`: a `.j` module picked at run
  time, resolved like an `import` there, run once (`"plugin"` if it cannot
  load); `call(m, name, args...)`, `function(m, name) -> func`, `constant has
  exports`.
- **`testing`** - `run(name)` (catches `exit`),
  `assertEqual`/.../`assertThrows`/`assertThrowsArgs(name, args, kind)` (kind
  `"assertion"`), `results reset`, `report` (`text tap junit`). `jennifer test`
  builds on it.
- **`kv`** - in-process key/value store with TTL: `open()`/`openFile(path)` ->
  `kv.Store`; `set(store, k, v, ttl)`/`add get has`/`keys(store[,
  prefix])`/`delete touch`/`incr(store, k, delta)`/`close`; `setValue
  getValue` share an opaque `json.Value` uncopied (in-memory only). A `Store` is
  a handle: copies, `spawn`ed tasks and modules share one map (thread-safe,
  `incr` atomic), the shared mutable state a `.j` module cannot hold. `"kv"`:
  malformed file, or another writer changed it (nothing written; reopen);
  `<path>.lock` held >15 s: `"timeout"`; misuse (negative `ttl`): `"runtime"`.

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
  graphql imap jsonrpc ldap mcp memcache mqtt ntp oauth pop redis rest s3
  s3presign smtp snmp soap webdav zmq`: each throws one struct of its own for every error of
  its kind (`rest.HttpError`, `smtp.SmtpError`, ...; `kind` + `message` + the
  server's status/codes as fields). Read fields only after matching `kind`; a
  param typed `Error` does not accept them. Also `ical.IcalError`,
  `vcard.VcardError`, `web.WebError`.
- **Strict:** malformed replies, files and options throw (no silent default or
  clamp). Credentials need TLS unless opted in: `allowInsecureAuth` (`imap`
  `pop` `ldap` `smtp` Options), `allowInsecureHttp` (`graphql` `jsonrpc` `soap`
  `mcp` `s3` `webdav` clients, `acme.connectWith`). 8-bit mail as bytes:
  `imap.fetchBytes pop.retrieveBytes`.
- Keyword names avoided: `listObjects readDir`, not `list`.

- **`acme`** `[full]` - ACME (RFC 8555) client: `connect(directoryUrl,
  accountKey)` -> `register(client, email)` -> `order(client, domains)` ->
  `authorization` + `challenge(kind, authz)` -> HTTP-01
  `keyAuthorization(client, token)`/DNS-01 `dnsRecord(client, token)` ->
  `accept` + `pollAuthorization` -> `finalize(client, order, csr, ...)`
  (`crypto.csr`) -> `downloadCertificate`.JWS `RS256 ES256`.
- **`amqp`** `[full]` - AMQP 0-9-1 (RabbitMQ). `connect(amqp.options(host, user,
  password))` (`withPort withVhost`) -> `Conn`; `declareQueue(c, name, durable)
  -> QueueInfo{name, messageCount, consumerCount}`/`declareQuorumQueue
  declareExchange bindQueue`; `publish(c, exchange, routingKey, body)`/
  `publishText`/`publishWith(..., Properties)`/`publishMandatory(c,
  exchange, routingKey, body, props)`; `get(c, queue, autoAck) -> Message{empty,
  deliveryTag, exchange, routingKey, body}` (loop until `empty`); `qos(c,
  prefetchCount)` before `consume`, blocking `receiveDelivery`; `ack nack`;
  `confirmSelect waitConfirm` (once per publish); `close`. `AmqpError`
  scope/`replyCode`: `"connection"` 403 bad credentials, `"return"` 312
  unroutable mandatory. `Options.security`: no `Starttls`.
- **`ansi`** - string wrappers: `color(s, name)`/`bgColor`/`style(s, name)`
  (bold/dim/italic/underline/reverse/strike)/`color256 bgColor256`/`rgbToColor256(r,
  g, b)`/`rgb strip`, shortcuts (`ansi.red(s)`, `ansi.bold(s)`); nest. Off
  unless a TTY; `NO_COLOR FORCE_COLOR`.
- **`args`** - CLI parser over `os.ARGS`: `parser(prog, help) -> Parser`, then
  `flag intFlag floatFlag boolFlag` (long, short, default, help), `countFlag`
  (`-vvv`), `listFlag`, `positional positionalOpt positionalList positionalList1
  positionalN`, `required(p)`/`choices(p, allowed)`, `command(p, name, help,
  sub)`, `version(p, ver)`. `parse($p, os.ARGS) -> Result`: `asString asInt
  asFloat asBool asList count has`, `$r.command`; `-h`/`--help`/`--version`
  set `$r.done` + `$r.helpText`; bad input throws. `dispatch($r, handlers)` runs
  the subcommand's `func(r as Result)` from a `map of string to func`.
- **`barcode`** - barcodes as images. `encode(symbology, data, opts) -> Symbol`:
  `"qr"` (`opts.ecLevel` L/M/Q/H), `"datamatrix"`, `"code128" "code93" "ean13"
  "ean8" "upca" "upce" "itf" "code39" "gs1-128"`. `svg(sym, opts)`/`png(sym,
  opts) -> bytes`/`terminal(sym)` (2D)/`matrix(sym) -> list of list of bool`;
  `defaults()` -> `Options` (`ecLevel`, scale, colours, `maxPixels` 0 =
  `MAX_PIXELS` 64 Mpx PNG cap, `math.MAX_INT` none; past it `"limit"`, ...).
- **`bloom`** - Bloom filter of strings: `new(size, hashes)`/`optimal(n,
  fpr)`, `add addAll`, `mightContain(f, item)` (no false negatives), `serialize
  deserialize`, `union merge` (same shape).
- **`cron`** - pure calculator: `parse(expr) -> Schedule`, `matches(schedule,
  t)`, `next(schedule, after) -> time.Time`. Five fields, `*` `,` `-` `/n`,
  month/day names, `@daily @hourly`/... Run your own `spawn` + `time.sleep`
  loop.
- **`csv`** - RFC 4180, strict: `parse(s)`/`format(rows)` (CRLF), `toRecords
  fromRecords` (header-keyed maps), `fromJson(v, header)` (JSON list of
  objects -> rows, `[]` = keys first seen; nested refused)/`toJson(rows) ->
  json.Value` (all strings), `formatSafe(rows)` (defuses formulas),
  `dialect(delim)` -> `Dialect` for `parseDialect formatDialect
  formatSafeDialect` (quote, comment, trim, `width` 0 = first record/n/-1 =
  any), streaming `reader`/`readerDialect readRow writer`/`writerDialect
  writeRow writeRowSafe` over an
  `fs.File` (a record over `MAX_RECORD_BYTES`, 16 MiB, is `"limit"`). Bad
  quoting, ragged records, mismatched keys throw `csv` with line and column.
- **`docblock`** - the `/** ... */` doc-comment format (summary, description,
  `@param @field @return @throws @since @deprecated @see @example @internal
  @module`, types in `{...}`): `parse(source) -> FileDoc` with `Diagnostic`s for
  drift/orphans.
- **`doctree`** - the document tree `markdown rst myst` build, and its
  renderers. A `Node` (`kind`, `children`, `attrs`) is walked with `typeOf
  children text level attr get findAll has`. `render("html" | "xhtml" | "ansi",
  doc)`, `renderHtml(doc, HtmlOptions{ allowRawHtml, xhtml, onLoss, standalone})`; `renderPdf(doc,
  opts) -> bytes`/`renderPdfDoc -> pdf.Document`/`layoutPdf ->
  PdfResult{doc, missing}`, `pdfDefaults()` -> `PdfOptions` (fonts, embedded
  faces `bodyFace`/... as `pdf.LoadedFont`, `images` keyed by URL from
  `pdf.loadImage`, metadata, ...); a char no font of its role has is drawn
  `unencodable` and listed in `missing` (`MissingGlyph`); `pageBreak()`.
  `toJson(doc) -> json.Value` / `fromJson(v as json.Value) -> Node` save and load a tree (text: `json.encode` / `json.decode`)
  (`{"doctree":N,"root":...}`, every field; read strictly, kind `"doctree"`;
  `fromJson` reads versions 1-2, `toJson` writes the oldest that holds the tree).
  `transform(tree, fn as func(Node) as Node)` (post-order), `normalize(tree)`
  (adjacent text joined, empty inlines dropped; reader trees are normal),
  `textOf(node)` (plain text, blocks on lines, cells tab-separated).
  `losses(tree, caps) -> list of Loss{pointer, kind, what}` (what: `"kind"`,
  a field, `"attrs/<name>"`) against `Caps{name, kinds as map of string to
  KindCaps{fields attrs attrPattern inner unwrapped}}`: `HTML_CAPS` (XHTML too)
  `ANSI_CAPS PDF_CAPS`. `HtmlOptions`/`PdfOptions` `onLoss`: `"drop"`/`""`
  (default) or `"refuse"` (kind `"doctree"`, names the first loss).
  `Node` also has `line col` (source position, 1-based, 0 unknown; readers set
  them on blocks; `normalize` zeroes them) and `meta as Meta{title subtitle
  authors date lang keywords extra}` (document root only); `standalone` writes
  a full page with a head from `meta`, `layoutPdf` fills empty Info fields
  from it. Kinds `math` / `math_inline` (TeX in `text`; HTML `<div|span
  class="math">` with `\[ \]` / `\( \)`), `underline`, `toc` (attrs `depth`
  1-6, `title`: the headings as nested links, a `class` `title` heading left
  out) and `ref` (`url` `"#id"`: its children or the target's title as a
  link; a missing target is `#id` text). JSON v2 adds `line col meta` and
  these kinds, and refuses `level` outside headings.
  `fromHtml(html.parse(h), HtmlReadOptions{strict})` -> document (renderHtml's
  output reads back unchanged; scripts, styles, forms dropped; URLs via
  `safeUrl`; strict: unknown element `"doctree"`; spans over 1000, 4 MiB text
  `"limit"`). `renderText(doc, TextOptions{width bullet headingStyle onLoss})`
  plain text (`TEXT_CAPS`; `onLoss` default refuse). Writers: `fitTo(tree,
  caps, onLoss, where)` (normal form, losses refused or dropped),
  `difference(want, got)` (pointer of the first difference or `""`).
  Extensions: a `container` / `span` with class `x-<owner>-<name>`, data in
  `data-*` attrs; `extensionName(node)`; `Caps.extensions` `""` (a loss),
  `"kind"` (written as container/span) or `"whole"` (a hook writes it).
  `number(tree, NumberOptions{firstLevel lastLevel perChapter})` sets
  `attrs.number` on headings (`1.2`), captioned figures, titled tables;
  renderers print "1.2 Title" / "Figure 3: ..." / "Table 2: ..."; a textless
  `ref` shows "Section 1.2". `checkLinks(tree) -> list of LinkIssue{pointer
  line col kind id what}` (`"missing" "duplicate" "fragment"`),
  `externalLinks(tree) -> list of ExternalLink{pointer line col kind url}`.
  PDF: links clickable (URI, `#id` GoTo to a destination per node `id`),
  `PdfResult.unresolved`; `PdfOptions.tagged` (PDF/UA-1: image alt or
  `decorative="true"`, h1 first, no skipped level, title, `meta.lang`) and
  `pdfa: "2b"` refuse standard-14 fonts.
  Rendering caps: 200 levels, 500,000 nodes, heading level 1-6.
- **`dot`** - Graphviz DOT text: `digraph(name)`/`graph(name)`, `node`/
  `attributedNode(g, id, attrs)`, `edge(g, src, dst)`/`attributedEdge`,
  `graphAttr nodeAttr edgeAttr`, `render(g)`.
- **`dotenv`** - `.env` files: `parse(text)`/`read(path) -> map`, `load(path)`
  (also `os.setEnv`). Cascade `.env` -> `.env.local` -> `.env.<profile>` ->
  `.env.<profile>.local`, real env vars win: `readCascade(dir, profile)`/
  `resolve loadCascade` (unset keys only)/`autoload(dir)` (profile from
  `JENNIFER_ENV`).
- **`feed`** - RSS 2.0/Atom 1.0. `Feed{title, link, updated, entries, author,
  categories}` of `Entry` (+ `Enclosure{url, length, type}`); `feed(title,
  link)`/`entry(title, link)`/`add addAll feedUpdated entryId entryPublished
  entrySummary entryContent entryAuthor entryCategory entryEnclosure
  hasEnclosure`; `build("rss" | "atom", f)`/`parse(text)`/`kind(text)`.
- **`flatdb`** - crash-atomic JSON file store (small data). `open(path) -> DB`
  (empty if absent)/`openWith(path, Options{maxBytes, waitMs, skipDirSync})`/
  `openString(text)` (read-only); JSON Pointer `get`/`getOr(db, ptr,
  fallback)`/`has keys length set append remove`; `$db = flatdb.save($db)`
  (atomic; throws on a conflicting writer)/`saveWith(db, opts)`
  (`SaveOptions{pretty, backup, skipDirSync}` from `saveDefaults()`; backup
  `<path>.bak`; `skipDirSync` for a VirtualBox shared folder)/`saveAs(db,
  path)`/`saveAsWith(db, path, opts)`. Several writers: `update(path,
  transform)` (locked read-modify-write, `func(db as DB) -> DB`, 120 s stale
  window), `updateWith(path, transform, Options)`; raw `lock` (5 s)/
  `lockWith(path, Options)`/`unlock`. `Options` 0 = default (`waitMs` 5000,
  `maxBytes` none; `skipDirSync` for `updateWith`'s save; a field the call does
  not read must be 0). `toSql(db, "mysql" | "postgres" | "ansi",
  [SqlTable{pointer, name, key}]) -> string`:
  an SQL dump (`CREATE TABLE` + `INSERT`s, types from the values, nested as
  JSON) of lists or objects of rows, for moving to a database.
- **`font`** - TrueType/OpenType parser: `parse(b)`/`open(path) -> Font`;
  `unitsPerEm name`/`advance(f, cp)`/`kern(f, l, r)`/`ascender descender
  lineGap capHeight xHeight`; `glyphPath(f, cp)` (SVG `d`)/`glyph(f, cp) ->
  Glyph`.`glyf`/CFF outlines; no shaping, `CFF2`, variable axes, hinting.
- **`graphql`** `[full]` - `client(endpoint)`, `bearer basic header withCA
  withSkipVerify withTimeout withRetries withBackoff`; `query(c, query,
  variables) -> json.Value` (data under `/data`; an `errors` array throws, even
  on 200). `tryQuery` returns the envelope (`hasErrors errorMessages
  errorCodes`); `queryNamed tryQueryNamed` add `operationName`. Never retries
  mutations.
- **`html`** - escaped HTML5: `element(tag, attrs, children)`/`text(s)`/
  `raw(s)`/`attr(n, v)`/`boolAttr(name)`, `render renderAll renderXhtml
  renderAllXhtml`; `escape(s)` (text, quoted attributes);
  `safeUrl(url)`(http/https/mailto, else `"#"`; gate data-driven `href src`).
  Tolerant `parse(src)` -> `Node`, `get(node, sel)`/`findAll has` (`/
  `-paths, `*`, `name[k]`), `attrOf hasAttr`.
- **`http`** `[full]` - HTTP/1.1 client; only `http://`/`https://` URLs.
  `request(method, url, headers, body)`, `get`/`post(url, contentType, body,
  headers)`/`put patch delete head options` -> `Response{status, statusText,
  headers, body}` (headers lowercased; `header(resp, name)`). `send(method, url,
  headers, body, Options{timeoutMs, maxBytes, maxRedirects, maxRetries,
  backoffMs, tlsOptions, allowInsecureCrossOriginRedirect,
  allowInsecureRedirect})`
  follows redirects, retries 429/5xx (`Retry-After`), keeps cookies;
  `sendBytes(..., body as bytes, Options) -> BytesResponse`, `getBytes(url,
  headers)`. `timeoutMs maxBytes` 0=30 s/64 MiB; `tlsOptions` a `net.TLSOptions`
  (`caCert` replaces system roots). Transport failure: `net.NetError` (`sent
  replied`); reply cut short `"closed"`, malformed `"http"`. Keep-alive:
  `connect(url, options) -> Session`, `exchange(s, method, path, headers, body)
  -> Exchange{response, session}` (thread `$s = $x.session;`), `close`.
  `basic(user, pass)`; Digest `sendDigest(method, url, headers, body, options,
  user, password)`, `digestAuthorization`. Streaming: `openStream(method, url,
  headers, body, options) -> Stream{status, statusText, headers, ...}` (body
  unread), `readStream(s) -> StreamRead{data, done, stream}` (a chunk or up to
  64 KiB; thread `$s = $r.stream;`), `closeStream(s)`; `sendFile(method,
  url, headers, path, options)`/`sendParts(..., parts as list of
  multipart.BodyPart{data, path}, options) -> Response` send files from disk
  (`Content-Length`; a file changing size is `"http"`). These follow no
  redirects: `maxRedirects`/`maxRetries` must be 0.
- **`ical`** - iCalendar (RFC 5545): `Calendar` of `Event Todo`. `calendar()`
  (own PRODID: `Calendar{prodid: ...}`),
  `event(uid, start, end, summary)`, `describe locate withAllDay`/
  `withZone(ev, tzid)`/`recur(ev, ical.rule(...))`/`addRdate addExdate
  withOrganizer`/`addAttendee(ev, attendee(...))`/`addAlarm(ev,
  alarm(...))`/`add addTodo`; `occurrences(ev, max)`; `encode(cal)`/
  `parse(text)`.
- **`idna`** - `toAscii(domain)`/`toUnicode` (Punycode, `münchen.de` <->
  `xn--mnchen-3ya.de`)/`isAscii`.
- **`imap`** `[full]` - IMAP4rev1, messages by stable UID. `connect(opts) ->
  Session`; `folders(s, pattern)`, `status(s, folder)`, `selectFolder`,
  `search(s, criteria)` -> UIDs, `fetch(s, uid)` (raw)/`fetchMessage`
  (`mime.Part`)/`fetchPartial`; `addFlags removeFlags flags copy move append
  appendFlagged createFolder`/expunge; `logout`, `fetchAll(opts, folder)`. `criteria() ->
  Criteria`: server-side `subject from to text`, `since before`, flags, size;
  client-side `subjectRegex hasAttachments`. IDLE: `idle(s)` ->
  `receiveNotification pollNotification` (`EXISTS EXPUNGE RECENT`) -> `done`.
- **`ipnet`** - IPv4/IPv6: `parseAddress(s) -> Address` (v4-mapped folds to v4),
  `toString` (RFC 5952), `version equal unmap next prev compare`; `parse(cidr)
  -> Network`, `contains`, `netmask broadcast`, `networkString`, `hostCount`,
  `firstUsable lastUsable`, `hosts`/`split(net, prefix)` (>65536: `"limit"`),
  `aggregate`, `overlaps subnetOf`; `scope(addr) -> Scope` (`Global Private
  Loopback LinkLocal Multicast Unspecified Reserved`), `isGlobal isPrivate`/....
- **`jsonl`** - JSON Lines: `encode(records)`/`decode(text) -> list of
  json.Value` (errors name the line), `readFile writeFile appendFile`;
  `openReader(path)` or `reader(file)`, then `hasMore readRecord closeReader`; `writer writeValue
  closeWriter`.
- **`jsonrpc`** `[full]` - JSON-RPC 2.0. `client(endpoint)`/
  `withHeader(c, name, value)`, `call(c, method, params) -> json.Value`,
  `notify`. `handle(requestBody) -> replyBody` dispatches to top-level `func
  NAME(params as json.Value)` (batches <=1000, notifications, reserved error
  codes); transport-agnostic.
- **`jwt`** - JWT (RFC 7519). `sign(alg, claims, key)`/`signWithKid`,
  `verify(alg, token, key)`, `decode header` (unverified: never authorize on
  them). Claims a `json.Value` object, `key` always `bytes`. `HS256/384/512`
  (key >= 32/48/64 bytes: `crypto.randBytes(32)`), `RS*`, `ES*` (key on the
  alg's curve), `EdDSA`; `RS* ES*` `[full]`. `verify` pins the algorithm, checks
  `exp nbf`, constant-time; rejections kind `"value"`. `verifyWith(alg, token,
  key, Policy{iss, aud, requireExp, leeway})`/`verifyLeeway`; by `kid`:
  `verifyWithKeys(alg, token, keysByKid)`/`verifyJwks(alg, token, jwksJson)`/
  `jwksKeys` (convert once), Policy forms `verifyWithKeysWith verifyJwksWith`.
  OIDC/CI tokens need a `Policy`: else `iss aud` are unchecked and a missing
  `exp` passes.
- **`kvstore`** - one key/value API over backends, per-key TTL: `Store` enum
  from `inProcessStore()`/`fileStore(path)`, or `memcache.kvStore(mc)`/
  `redis.kvStore(rc)` `[full]` (via `remoteStore(Backend)`);
  `set(store, key, value, ttlSec)`/`get delete touch incrWindow`. `ttlSec`
  0 = no expiry; negative throws `"kvstore"`. Backs `session` and `ratelimit`.
- **`label`** - label printing. `new(w, h)` in mm, then `text(label, x, y,
  TextOptions{height, points, rotation, bold}, content)`/`barcode(label, type,
  x, y, BarcodeOptions{height, moduleWidth, ratio, checkDigit, errorLevel,
  hideText}, data)`/`box`/`image(label, x, y, name)`/`quantity`.
  `render(label, device)` with `zpl(dpi)` (Zebra) or `cab()`/
  `cabWith(CabSetup)`; `send(host, port, rendered)` `[full]` (port 9100).
- **`ldap`** `[full]` - LDAP v3 client and server. `connect(address, security)
  -> Conn`/`connectWith(address, security, net.TLSOptions)`, `bind(c, dn,
  password)` (empty password refused)/`bindSasl(c, algo, user, password) ->
  Result{code, matchedDn, message}`, `search(c, baseDn, scope, filter, attrs)`
  (`SCOPE_BASE SCOPE_ONE SCOPE_SUB`)/`searchPaged` -> `list of Entry` (`values
  firstValue`); filters `parseFilter("(&(a=b)(c=*))")` or `equals present
  substrings allOf anyOf negate`/..., values via `escapeFilterValue`; `add
  modify` (`change`, `MOD_ADD MOD_DELETE MOD_REPLACE`)/`delete modifyDn
  passwordModify`; `unbind close`. Server: `directory(entries)`/
  `openDirectory(path)`, `entry group password`, `addEntry modifyEntry
  getEntry`, `serve(dir, address)`.
- **`log`** - leveled structured logging: `new(format, level) -> Logger`
  (stdout)/`toStderr`/`toFile(format, level, path)`/`toSyslog(level,
  address, app)` `[full]`; levels `debug` < `info` < `warn` < `error`, formats
  `text logfmt json`. `debug(logger, message, fields)`/`info warn error`/
  `at(logger, level, ...)`; `with(logger, fields)`; `fatal` exits 1.
- **`markdown`** - CommonMark 0.31.2 + GFM tables, task lists, `~~strike~~`,
  footnotes, `~sub~ ^sup^`/`==mark==`, definition lists, GitHub alerts
  (`admonition` nodes), `{#id .class}` attributes. `parse(md) -> doctree.Node`;
  `parseWith(md, ParseOptions{math, frontMatter})` reads `$x$` / `$$...$$` maths
  and a leading YAML block into `meta` (both off by default);
  `frontMatterMeta(yaml) -> doctree.Meta` (kind `"markdown"` for a bad shape)
  (walk and render with `doctree.*`; no `markdown.render renderPdf`). Shortcuts:
  `toHtml(md)` (raw HTML escaped; `toHtmlWith(md, opts)` with `allowRawHtml` for
  trusted input), `toXhtml`, `toAnsi`, `toPdf`/`toPdfWith(md,
  doctree.PdfOptions)`. Authoring: `header style link bullets numbered codeBlock
  table`, `tablePretty`. `write(tree, WriteOptions{width bullet emphasis strong
  headingStyle onLoss extension})` -> Markdown that `parse` reads back as the
  tree (`WRITE_CAPS`; a loss is `"doctree"` naming its pointer unless `onLoss`
  `"drop"`; output is re-read and checked; maths / metadata need
  `ParseOptions.math` / `frontMatter`). `rst.write` and `myst.write` the same
  (`rst.WriteOptions` takes `headingChars`, no emphasis characters).
- **`mcp`** `[full]` - Model Context Protocol (stateless JSON-RPC). Server:
  `server(name, version)`, `addTool(s, name, desc, inputSchema, handler)`/
  `addResource addPrompt` (handlers top-level `func NAME(arg as json.Value)`),
  `schema()` + `property(...)`; `handle(server, body) -> reply`,
  `serveStdio(server)`. Client: `connect(endpoint)` + `withHeader(c, name, value)`, `initialize
  listTools`/`callTool(c, name, args)`/`listResources readResource
  listPrompts getPrompt`. No SSE/sessions.
- **`memcache`** `[full]` - memcached text protocol. `connect(opts) -> Session`;
  `set(s, key, value, exptime)`/`add get` (`""` if absent)/`delete incr decr`
  (`-1` if absent)/`touch quit`; `setBytes getBytes`; `getMulti(s, keys)`; `gets
  -> Item{value, cas, found}` + `cas(..., casId)` -> `"stored" "exists"
  "not_found"`; `kvStore(s) -> kvstore.Store`.
- **`mime`** - MIME messages. Build `text(contentType, body)`/`attachment`/
  `attachmentBytes(filename, contentType, data)`/`multipart(subtype, boundary,
  parts)`/`withHeader`, `encode(part)`; `parse(text)`, `headerValue body`
  (charset-decoded)/`parts contentType address`, `walk attachments textBodies`/
  `findParts(part, mediaType)`, `data filename disposition isAttachment`. RFC
  2231/2047 (`encodeWord decodeWord`) round-trip.
- **`mqtt`** `[full]` - MQTT 3.1.1 (`mqtts` = TLS). `connect(opts) -> Client`,
  `subscribe`/`publish(c, topic, message)`/`publishBytes` (QoS 0),
  `publishQos1 subscribeQos1`, retained; `Options` also `will` (Last-Will),
  `resumeSession`, `maxPending maxPendingBytes` (0 = 1000 / 64 MiB, only
  lower); blocking
  `receive(c) -> Message{topic, payload}`, `poll(c, timeoutMs)` (0 or 1), `ping
  disconnect reconnect`. Messages arriving in an ack wait queue on the
  `Client` (shared, returned first; past `maxPending` / `maxPendingBytes`:
  `"limit"`).
- **`multipart`** - `multipart/form-data`: `field(name, value)`/`file(name,
  filename, contentType, data)` -> `Part`; `build(parts)`/`buildBoundary(parts,
  boundary)` -> `Built{contentType, body}`; `parse(contentType, body) -> list of
  Part` (>1000 parts, 16 KiB part header or 1 KiB name: `"limit"`),
  `text(part)`/`isFile(part)`. Bodies are `bytes`. `fileFrom(name, filename,
  mime, path)` + `buildParts(parts) -> Streamed{contentType, parts as list of
  BodyPart}` leave files on disk for `http.sendParts`.
- **`myst`** - MyST Markdown on `markdown`: directives in ```` ```{name} ```` or `:::{name}`
  fences (options as `:key:` lines or a `---` block), roles (`{sub}`, `{abbr}`,
  `{kbd}`, `{math}`, `{pep}`, `{rfc}`), `(label)=` targets with `{ref}`/
  `{numref}`/`{eq}`/`{doc}`, `%` comments, `+++`, `frontMatter(src)`,
  `$x$`/`$$...$$ (label)`; Sphinx directives (`raw` escaped unless
  `allowRawHtml`, `csv-table` >20,000 cells `"limit"`, `eval-rst`). `parse`/
  `parseWith(src, Options{strict, allowRawHtml, noDollarMath, noColonFence})`,
  `toHtml toHtmlWith toXhtml toAnsi`, `check(src) -> list of Diagnostic`. Write
  MyST as raw `'...'` (cooked strings interpolate `{...}`). Maths gives
  `math` / `math_inline` nodes, `{ref}` a `ref`, `{contents}` a `toc` (a
  `topic` with `:local:`); front matter fills `meta`.
- **`ntp`** `[full]` - SNTP client: `query(host)` (port 123, 5
  s)/`queryWith(host, Options{port, timeoutMs})` (host without port) -> `Result{serverTime, offset,
  delay}`.Never sets the clock. No reply: `"timeout"`.
- **`oauth`** `[full]` - OAuth2 -> `Token`: `clientCredentials[Jwt]`,
  `clientAssertion`, `refresh`, `deviceStart` -> `deviceWait devicePoll`, PKCE
  `authorize[Params]` -> `awaitCode codeFromRedirect` -> `exchangeCode[Raw]`,
  `jwtBearer(cfg, jwtAssertion(...))`, `discover[Metadata][Tls](issuer, ...)`;
  `Config.tlsOptions` (`net.TLSOptions`, private CA); `isExpired`, `save`/`load`
  (0600). Presets: `@deckyard/oauthext`. Feeds `sasl`.
- **`orm`** `[full]` - data mapper over `sql` (structs have no methods). Schema:
  `schema(table, pk, dialect)` + `column(s, name, kind)` (`Dialect.Mysql
  Postgres`; `ColumnKind.Int String Float Bool Bytes`), with `notNull unique
  autoIncrement withDefault`. CRUD on a `Session` (`session(conn)`/
  `transaction(tx)`): `insert find update delete all`; records are `map of
  string to string`, a NULL column absent (`maps.has`), an unknown key throws. Queries: `from($schema)` -> `select count aggregate` ->
  `where orWhere whereIn whereNotIn whereNull whereBetween` -> `join leftJoin
  rightJoin` -> `groupBy` + `having` -> `orderBy limit offset page` ->
  `toSql($q) -> Rendered{sql, params}`; identifiers and operators allowlisted.
  DDL `createTable dropTable addColumn createIndex addForeignKey`; relations
  `belongsTo oneToOne oneToMany manyToMany` + `joinRelation`, eager `with` +
  `load -> Result` (`rows related relatedOne`); `upsert insertMany
  insertReturning updateWhere deleteWhere save`, `first exists findBy pluck`.
- **`password`** - `schema()` (16 chars, four classes) with `withLength(s, lo,
  hi)`/`withClasses withMinimums withSymbolSet withoutAmbiguous`;
  `generate(schema)` (crypto-grade, length <= 4096), `validate(schema, pw) ->
  Report{valid, reasons}`, `complexity(pw) -> Strength{length, classes,
  poolSize, entropy, label}`.
- **`pdf`** - PDF generation; points, origin bottom-left. `document()`, `page(w,
  h)`, `text(pg, x, y, font, size, str)` (standard-14 fonts)/`line`/`rect(pg,
  x, y, w, h, filled)`/`color(pg, r, g, b)`, `addPage`, `render(doc) ->
  bytes`; `info(doc, key, value)` + `pdfDate(t)`, `bookmark(doc, page, y, title,
  level)`; batch `bookmarks(doc, list of OutlineEntry)`/`addImages addFonts
  addPages`. Non-Latin: `loadFont addFont textUnicode` (TrueType); `textGlyphs
  DrawOp.Glyphs`. Images: `loadImage addImage drawImage` (PNG, JPEG, GIF),
  `imageFrom(name, images.Image)`. Layout: `measureText measureTextUnicode`,
  `wrapText`, `textBlock(pg, x, y, width, font, size, leading, str, align)`/
  `textBlockUnicode` (left/right/center/justify). Links: `goTo(pg, x, y, w,
  h, dest)` + `destinations(doc, list of NamedDest)`. Tagged:
  `structure(doc, list of StructElem, list of StructKid)` (tags in
  `STRUCT_TAGS`), `beginTag beginArtifact endTag`, `setLang`,
  `conformance(doc, ua, "2b")`.
- **`plot`** - SVG charts. `chart(series, opts)` over `series(name, xs, ys)`
  (`mark` line/points/both/area, `dash`, `yErr`, `shape`); `line scatter`/
  `bar(labels, values, opts)`/`histogram(data, bins, opts)`/`bars`
  (grouped/stacked). `defaults() -> Options` (`xLabel yLabel`, `legendPos`,
  `xLog yLog`, `xDate dateFormat`, ...); `hline vline`; `floats(ints)`;
  `save($svg, path)`.
- **`pop`** `[full]` - POP3: `connect(opts) -> Session`, `stat count sizes`/
  `retrieve(s, n)`/`deleteMessage`/`top(s, n, lines)`/`reset noop quit`,
  `uidl uidlOne` (stable ids), `fetchAll(opts)`. Auth per `Options.auth`:
  USER/PASS, APOP, XOAUTH2, CRAM-MD5, SCRAM-*, `"auto"`.
- **`ratelimit`** - `fixedWindow(store, limit, window)`/
  `slidingWindow` -> `Limiter` over a `kvstore.Store`; `check(l, key) ->
  Result{allowed, remaining, retryAfter, resetSeconds}` (records)/`peek` (does
  not).
- **`redis`** `[full]` - RESP2. `connect(opts) -> Session`; `get set del exists
  incr decr ping`, `setBytes getBytes`, `hset hget hgetAll hdel`, `lpush rpush
  lrange llen lpop`, `sadd srem smembers sismember scard`; `command(s, args) ->
  Reply{kind, str, num, items}`; `subscribe psubscribe unsubscribe punsubscribe`
  (return once confirmed; messages meanwhile stay queued)/`publish
  receiveMessage`; `pipeline`, `multi exec discard`; `scan` (not `keys`);
  `kvStore(s) -> kvstore.Store`. `-ERR` throws.
- **`resque`** `[full]` - Resque jobs on Redis: `enqueue(s, queue, class,
  args)`, `reserve(s, queues) -> Job{queue, class, args}` (empty `class` when
  drained)/`reserveBlocking(s, queues, timeoutSec)`, `queueLength queues size
  fail`.
- **`rest`** `[full]` - REST over `http` + `json`: `client(baseUrl)` + `bearer
  basic withHeader withTimeout withRedirects withRetries withBackoff withCA
  withSkipVerify`; `get(c, path, query)`/`post(c, path, contentType, body)`/
  `put patch delete` -> `Response`; `getJson postJson putJson patchJson`;
  `paginate(c, path, query, maxPages)` (Link `rel="next"`, same
  origin)/`paginateCursor`. Paths are not escaped: `uri.encode` each segment.
- **`ringbuffer`** - bounded string FIFO, overwrites the oldest:
  `new(capacity)`, `push pop` (O(1)), `first last size capacity isEmpty isFull
  toList` (oldest first). Read `first` before `pop`.
- **`rst`** - reStructuredText into a `doctree.Node`: the full body syntax
  (grid/simple tables with spans, footnotes, citations, substitutions, docinfo)
  and standard directives (`code-block`, `figure`, `raw`, `list-table`,
  `csv-table`, `contents`, ...). `parse`/`parseWith(src, Options{...})`,
  `toHtml toHtmlWith toXhtml toAnsi`, `title(doc)`, `docinfo(doc)`; lenient:
  `check(src) -> list of Diagnostic{severity, line, message}`, `Options{strict:
  true}` throws the first. Substitution past the node budget: `"limit"`. No file
  I/O (`include` refused). Blocks carry `line`/`col` (a footnote's line is no
  longer in `level`); `meta` from the title, subtitle and docinfo. `:math:` /
  `.. math::` give `math_inline` / `math`, `.. contents::` a `toc` (a `topic`
  with `:local:`).
- **`s3`** `[full]` - S3-compatible, SigV4, path-style. `connect(endpoint,
  region, accessKey, secretKey)`; `get put delete head copy listObjects` (+
  `objectKeys(xml)`, `isTruncated nextContinuationToken listObjectsFrom`,
  `listObjectsWith(c, bucket, ListOptions{prefix, delimiter,
  continuationToken})` + `commonPrefixes(xml)`) -> `http.Response`; `getBytes`
  (64 MiB cap) / `getBytesWith(..., GetOptions{maxBytes})` `putBytes`,
  `putWith`/`putBytesWith(..., PutOptions{contentType, metadata})`; `createMultipartUpload uploadPart
  completeMultipartUpload abortMultipartUpload`; `errorOf(resp)` -> `S3Error`
  (`code`, `requestId`); `presign(client, method, bucket, key, expiresSeconds)`.
- **`s3presign`** - `s3`'s `Client connect S3Error presign`, same names, no
  network (presign-only code swaps the import).
- **`sasl`** - mail auth: `plain(user, pass)`/`loginUser loginPass`/
  `bearer(user, token)` (XOAUTH2), `cram(user, pass, challenge)`,
  SCRAM-SHA-1/-256 `scramStart(algo, user)` -> `scramClientFirst` ->
  `scramClientFinal` -> `scramFinalToken` -> `scramVerify` (iterations
  4096..1000000, `m=` refused, no SASLprep); `negotiate(advertised)` picks the
  strongest.
- **`screen`** - terminal UIs. Output (both binaries): cell `Buffer`
  (`newScreen(rows, cols)`), `text textColor box fill hline vline set`, batch
  `setMany(buf, list of Plot{x, y, cell})`/`textMany(buf, list of Span{x, y,
  text, color})`; ANSI `clear`/`moveTo(x, y)`/`hideCursor enterAlt`/...;
  `render(buf)`/`diff(old, new)`. Input `[full]` (`term`): `decodeKey(seq) ->
  Key{name, char}`, `nextKey begin end size`; non-blocking `startInput() ->
  Input` + `hasKey pollKey waitKey`. 0-based, clipped; single-width text;
  control chars drawn as spaces.
- **`semver`** - SemVer 2.0.0: `parse isValid toString`, `compare lt eq
  gt`/.../`diff`, `isStable isPrerelease`, `incMajor incMinor incPatch`, `sort
  rsort`, `coerce clean`; ranges `satisfies(version, range)` (`^`, `~`,
  comparators, `||`, hyphen, x-ranges), `maxSatisfying minSatisfying`,
  `minVersion`, `validRange`, `intersects subset gtr ltr outside simplifyRange`.
- **`session`** - server-side sessions over a `kvstore.Store`
  (`json.Value` under `sess:ID`, sliding TTL): `create(store, ttlSec) -> id`,
  `load` (empty object if absent), `save(store, id, data, ttlSec) -> bool`
  (false once destroyed/rotated/expired; never adopts a client-sent id),
  `touch`, `destroy`, `exists`, `rotate(store, id, ttlSec)` (on login/logout).
  `ttlSec` >= 1.
- **`smtp`** `[full]` - `send(opts, from, recipients, message)` (STARTTLS/TLS
  via `Options.security`, auth via `Options.auth`:
  PLAIN/LOGIN/XOAUTH2/CRAM-MD5/SCRAM-*); `message` from `mime`. Several
  messages: `open(opts) -> Session`, `sendOn(s, from, recipients, message)`,
  `close`.
- **`snmp`** `[full]` - SNMP v1/v2c client and agent. `client(host,
  community)`/`clientWith(host, community, Options{port, version1, timeoutMs,
  attempts, maxWalkRows})`;
  `get(c, oids)`/`getNext`/`set(c, varbinds)`/`walk(c, rootOid)` -> `list
  of Varbind{oid, type, value, number}` (`integer octetString oid counter32
  gauge32 timeTicks counter64`/...). Agent: `agent(community, version,
  bindings)`, `serve(a, address)`/`serveOn(a, socket, stop)`; `intVar
  stringVar oidVar varbind`; `VERSION1 VERSION2C`. No v3/traps. No answer:
  `"timeout"`.
- **`soap`** `[full]` - SOAP 1.1/1.2 over HTTP. `connect(endpoint)` -> `Client`
  (`withVersion(c, "1.2")`/`withBasicAuth withToken withDigestAuth
  withHeader`/`withSoapHeader(c, block)`/`withCA withMaxBytes`); `call(c,
  action, body as xml.Value) -> xml.Value` (first Body child; a fault
  throws)/`send -> Reply{status, envelope, isFault, fault}`; `operation(ns,
  name, params, qualified)`, `values(node)`. Server: `handle(body, action,
  handler)`/`handleUnderstood(..., understood)` -> `Response{status, contentType,
  body}`, `handler(req as Request{version, action, headers, body})` returns the
  result element, `senderFault(reason)`, `requestAction(contentType,
  soapAction)`; codec `envelope parse`/`parseFault -> Fault`/
  `faultEnvelope`. WSDL 1.1: `parseWsdl(text)`/`parseWsdlWith(text, WsdlOptions{imports, maxDocuments})`
  -> `Wsdl{ports, bindings}`, `wsdlCall(w, op)`/`wsdlCallAt(w, port, op)`/
  `wsdlCallTo(w, address, op)` -> `WsdlCall{address, version, operation}`,
  `wsdlConnect(target)`, `wsdlRequest(target, params)`.
- **`sqlmigrate`** `[full]` - `Migration{version, description, up, down}` (DDL
  strings); `migrate(conn, migrations)` (lexical version order, one transaction
  each, tracked in `schema_migrations`), `rollbackMigrations(conn, migrations,
  steps)`, `migrationStatus`.
- **`sse`** `[full]` - server-sent events over `http.openStream`: `open(method,
  url, headers, body, http.Options) -> Stream` (non-200 or not
  `text/event-stream`: `SseError{kind: "sse", message, status, headers,
  body}`, `body` at most 64 KiB), `next(s) -> Read{event, done, stream}`, `close`; `Stream.lastId` (for `Last-Event-ID`), `Stream.retryMs`;
  `Event{event, data, id, retryMs}` (`event` defaults to `"message"`);
  `parse(text) -> list of Event`, `format(event) -> string`. WHATWG parser;
  line or event over 16 MiB: `"limit"`.
- **`tengine`** - Go `text/template` subset over a `json.Value`: `newSet()`,
  `add(set, name, src)`, `render(set, entry, data)`. `.a.b`/`$`/`$var`;
  `if`/`else if`/`else` (`eq ne lt and or not`), `range with` (+ `else`),
  `{{ $x := ... }}`, `template block`, comments, `{{- -}}`; pipes `upper lower
  title trim html urlize default truncate join len printf`. Not auto-escaped:
  pipe HTML through `html`. Malformed templates throw `"tengine"`; per-render
  caps (`"limit"`): output, nesting, built characters, steps.
- **`totp`** - RFC 6238: `generate(secret, opts)`/`verify(secret, code, opts)`
  (+/-1 step)/`generateAt verifyAt verifyWindow`; `uri(issuer, account, secret,
  opts)` (`otpauth://`); `generateSecret()`/`generateSecretN(n)` (n >= 10);
  `hotp(secret, counter)`. Zero `Options` = 6 digits, 30 s, SHA-1 (`digits
  periodSec algorithm`). Secrets >= 10 bytes.
- **`transport`** - `Security { None, Tls, Starttls }`, the `security` field of
  every socket client's `Options` (`smtp.Options{security:
  transport.Security.Starttls, ...}`); `encrypted(s)`. `redis amqp mqtt` reject
  `Starttls`.
- **`uri`** - RFC 3986: `parse(raw) -> Uri{scheme, user, host, port, path,
  query, fragment}` (splits, does not validate)/`build(u)`; `encode decode`
  (`%20`), `encodeForm decodeForm` (`+`); `buildQuery(map)`/`parseQuery(q)`
  (>10000 pairs: `"limit"`); `resolve(base, ref)`. Bad `%` escapes throw.
- **`validate`** - rules over a `map of string to string`: `required integer
  number boolean`/`min(n)`/`max(n)`/`minLen maxLen`/`pattern(re)`
  (anchor it)/`email url`/`datetime(format)`/`oneOf noneOf`/
  `password(schema)`/`custom(fn, msg)`/`withMessage(r, m)`, in a `map of
  string to list of Rule`. `check(data, rules) -> list of Failure{field, rule,
  param, message}`, `ok`, `messages byField`, `localize(errs, templates)`,
  `checkValue(field, value, rules)`; `ensure ensureValue` throw `"validation"`.
  Absent/blank fields pass all but `required`.
- **`vcard`** - vCard 4.0: `card(formattedName)`, `withName(c, family, given)`/
  `withFullName withNickname`/`withOrg(c, org, title)`/`addEmail
  addEmailTyped addPhoneTyped`/`addAddress(c, address(...))`/`withBday
  withPhoto addCategory withUrl withNote`; `encode(c)`/`encodeAll(cards)`/
  `parse(text) -> list of Card`.
- **`web`** `[full]` - HTTP framework over `httpd`. Routes take handler `func`
  values: `get($app, "/users/:id", showUser)`/`post put patch delete route`
  (`:param`, trailing `*rest`; HEAD served by GET; `//` in a path is 400);
  `before` middleware,
  `notFound`, `onError onServerError` (not for 4xx). A throw is a logged 500; a
  `WebError{kind, message, status}` its 4xx (400 malformed body, `"limit"` 413
  past a body cap); 500 once the request's `allocBudget($app, bytes)`
  (per-request `task.setAllocBudget`) is spent. Handlers `func name(ctx as
  web.Context)` run concurrently: never let two write one top-level `def`.
  Context: `param query rawQuery method path header body bodyJson form formValue
  multipartForm remoteAddr remoteHost`; replies `text html sendJson redirect
  respond setHeader serveFile serveDir sendGzip`; `isOpen(ctx)`. `cookie
  setCookie` + `CookieOptions`; `sessionId renewSession`; `cors` +
  `CorsOptions`; `etag`; `basicAuth -> BasicCredentials`/`bearerToken`;
  `csrfToken csrfCheck`(non-empty secret); `mount($app, prefix, sub)`/
  `joinRoute`. `run($app, addr)`/`serveOn`; `jennifer serve app.j [--watch]`.
- **`webapi`** `[full]` - JSON-API layer over `web`. `new() -> Api`/`mount(a,
  version, path)`/`alias`/`deprecate(a, v, sunset)`/`deprecatedSince(a, v,
  date)` (`Sunset Deprecation` headers)/`authenticator(a, fn)`/`limiter(a,
  fn)`/`limitKey(a, fn)`/`get post`/... with a `Spec{auth (Auth.None /
  Auth.Bearer), scopes, rules (validate), rateLimit, produces (Produces.Json /
  Html / Negotiate)}` (`public()` = zero)/`install(a, app, guard)`. Guard shim:
  `func apiGuard(ctx) { return webapi.guard($api, $ctx); }`; `install` makes it
  every route's handler (auth, rate limit 429 + `Retry-After`, 401/400/403/422,
  handler; a handler throw is a 500 envelope rethrown to `web.onError`). Read
  checked input only via `validated(a, ctx)`; pure core `evaluate(spec,
  identity, data)`. Also `fail notFound denied unauthorized`, `queryData
  jsonData identity`, `wants`/`negotiate(ctx, offered)`, `page sendPage`,
  `discovery`.
- **`webdav`** `[full]` - WebDAV client. `connect(url)` (paths relative to it) +
  `withBasicAuth withToken withHeader withCA`; `readDir walk stat exists` ->
  `Resource{href, path, name, isDir, size, modified, etag, contentType,
  quotaUsed, quotaAvailable, props}`; `get(c, path) -> bytes` (64 MiB)/
  `getWith(c, path, GetOptions{maxBytes})`, `put(c, path, data) -> etag`, `putWith(..., PutOptions{contentType,
  ifMatch, onlyIfNew})`, `mkdir mkdirAll delete`/`move(c, src, dst,
  overwrite)`/`copy`; Clark-name properties (`clark(ns, local)`) via
  `propfind(c, path, depth, props)`/`proppatch`; `parseMultistatus
  multistatus`.
- **`webhook`** - HMAC: `sign(payload, secret)` (`sha256=` hex, the
  GitHub header)/`verify(payload, signature, secret)`; `stripeSign
  stripeVerify`, `slackSign slackVerify`, `timestampedSign timestampedVerify`
  (reject stale). Sign the raw body; empty secret throws. Deliver with
  `http.post(url, ct, body, signedHeaders(body, secret))`.
- **`websocket`** `[full]` - RFC 6455 client: `connect(url)`/`connectWith(url,
  Options{timeoutMs, headers, protocols, tlsOptions})` -> `Conn` (`tlsOptions` a
  `net.TLSOptions`) (`Conn.protocol`); `send(c, text)`/
  `sendBytes`, `receive(c) -> Message{kind, text, data}`
  (text/binary/close/pong; pings answered, fragments joined), `ping close`.
- **`zmq`** `[full]` - ZeroMQ (ZMTP 3.1) without libzmq;one socket per peer
  connection. `connect(kind, "host:port")`/`connectWith(kind, address,
  Options{mechanism, username, password, identity, timeoutMs, maxMessageBytes})`
  (`defaultOptions()`), or `listen listenWith` -> `Listener` + `accept(l)` per
  peer. Kinds `PAIR`, `PUB SUB`, `REQ REP`, `DEALER ROUTER`, `PUSH PULL`.
  `send(sock, frames)`/`sendText`, `receive -> Message{frames, envelope}`,
  `poll(sock, timeoutMs)`, `text(msg)`, `reply(sock, request, frames)`; `$s =
  zmq.subscribe($s, prefix)` (SUB gets nothing until subscribed). NULL or PLAIN
  (needs a password); no CURVE, ipc, inproc or reconnect. Oversize: `"limit"`.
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
