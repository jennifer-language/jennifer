# Types and values

## Types

| Type            | Example literals                                    | Default          | Notes                                                                                                                  |
| --------------- | --------------------------------------------------- | ---------------- | ---------------------------------------------------------------------------------------------------------------------- |
| `int`           | `42`, `0xff`, `0o755`, `0b1010_0110`, `1_000`       | `0`              | 64-bit signed; `_` may separate digits                                                                                 |
| `float`         | `3.14`, `0.5`, `6.022e23`, `1_000.000_5`            | `0.0`            | 64-bit; scientific notation with an `e`/`E` exponent (`1e10`, `1.6e-19`); promoted from int in mixed math              |
| `string`        | `"cooked \n"`, `'raw \d+'`                           | `""`             | `"..."` processes escapes + interpolates `{expr}`; `'...'` is raw (verbatim, multi-line, no interpolation)             |
| `bool`          | `true`, `false`                                     | `false`          | Produced by comparison operators                                                                                       |
| `null`          | `null`                                              | `null`           | A type with a single value (the unit)                                                                                  |
| `bytes`         | *(no literal)*                                      | empty            | Mutable byte sequence; element = `int` in `[0, 255]`; built via `encoding.encode("utf-8", s)` or grown with `$b[] = byte;` |
| `list of T`     | `[1, 2, 3]`                                         | `[]`             | Ordered sequence; 0-indexed; mutable                                                                                   |
| `map of K to V` | `{"a": 1, "b": 2}`                                  | `{}`             | Key→value; insertion-ordered; mutable                                                                                  |
| user struct     | `Point{x: 1, y: 2}` (after `def struct Point ...;`) | every field zero | Named fixed set of typed fields; see [Structs](#structs)                                                               |
| user enum       | `Shape.Circle{r: 2.0}` (after `def enum Shape ...;`) | first variant, payload zeroed | One of a fixed set of variants (a sum type); consumed with `match`; see [Enums](#enums-sum-types)                       |
| `task of T`     | *(no literal; produced by `spawn { ... }`)*         | *(cannot be defaulted; must be initialised)* | Handle to a concurrent computation; observed via the [`task`](../libraries/task.md) library. See [Concurrency](concurrency.md)     |
| `func`          | a bare function name: `greet` (after `func greet() {...}`) | null function (calling it errors) | A first-class function value; call via `$f(args)`. See [Function values](#function-values)                          |
| `channel of T`  | *(no literal; produced by `channel.make(capacity)`)* | *(must be initialised)* | A CSP channel between goroutines; a shared conduit that copies the values sent through it. See [`channel`](../libraries/channel.md) |

The **Default** column is the value an uninitialized variable receives
(`def x as int;` produces `0`). For compound types the default is an
empty container of the declared element / key / value type, not `null`.

Lists and maps are compound types: they hold other Jennifer values.
They nest: `list of list of int`, `map of string to list of int`,
and so on. Both are **value-typed**: `$ys = $xs;` makes an independent copy,
function parameters bind by copy, and `const` is deep (you cannot
mutate the contents of a `const` list or map).

A `list` is an array-backed sequence (a Go slice), not a linked list:
O(1) random access via `$xs[i]`, no O(1) prepend.

### Numeric literals

`int` literals come in four bases (decimal `42`, hex `0xff`, octal
`0o755`, binary `0b1010_0110`), and a `_` may separate digits in any
of them (`1_000_000`, `0xDEAD_BEEF`).

`float` literals are written with a decimal point (`3.14`, `0.5`) or in
**scientific notation**: a mantissa, an `e` or `E`, and an optional
signed exponent (`6.022e23`, `1.6e-19`, `2.5E8`). The exponent makes a
literal a `float` even with no fractional part, so `1e10` is the float
`10000000000.0`, not an `int`. The mantissa accepts `_` separators
(`1_000.5e3`); the exponent does not, and is always decimal: in `0xe5`
the `e` stays a hex digit, so that is an `int`, not a float.

Numeric literals are strict: an exponent that overflows to infinity
(`1e400`) is a positioned error, not a silent `Infinity`, while one that underflows below the
smallest representable value (`1e-400`) rounds to a finite `0.0`.

Arithmetic is strict the same way. Integer arithmetic that overflows
`int64` is a positioned runtime error, not a silent wraparound
(`9223372036854775807 + 1` errors, and so does negating the most
negative int). Float arithmetic that overflows to a non-finite value is
an error too: `1e308 * 10.0` raises `float overflow`, never yielding
`+Inf` or `NaN`, so no computation can produce an `Infinity` or `NaN`.

### String literals: cooked (`"..."`) and raw (`'...'`)

**`"..."` is cooked**: escape sequences are processed.

| Escape | Meaning         |
| ------ | --------------- |
| `\n`   | newline         |
| `\r`   | carriage return |
| `\t`   | tab             |
| `\\`   | backslash       |
| `\"`   | double quote    |
| `\'`   | single quote    |
| `\0`   | null character  |
| `\uXXXX` | A Unicode code point, exactly 4 hex digits (the Basic Multilingual Plane, `U+0000`-`U+FFFF`). |
| `\UXXXXXXXX` | Unicode code point, exactly 8 hex digits (any plane), e.g. `"\U0001F600"` is `😀` |

The `\u` / `\U` forms are strict: a surrogate (`\uD800`-`\uDFFF`), a value above
`U+10FFFF`, or the wrong number of hex digits is a positioned lex error, not a
silent replacement character, the same contract as
`convert.fromCodepoint`. Use `\u` for the common case and `\U` for astral code
points (emoji, rarer scripts).

A Jennifer `string` is a byte string, so a literal may contain control
characters: `\0` (as above) and any other control byte via `\uXXXX` in the cooked
form, or written **verbatim** in a raw literal (a raw `'...'` copies every byte,
including a literal tab, newline, or NUL). These are legal and preserved in
memory; the boundary layers reject them where they would be unsafe: `fs` / `os`
refuse a NUL in a path or argument, and the network modules reject control
characters at the wire boundary.

**`'...'` is raw**: there is **no** escape processing. Every byte from the
opening `'` to the next `'` is content verbatim, backslashes and newlines
included. So `'\d+\.\d+'` is the eight-character string `\d+\.\d+`, and a
multi-line block is a single-quoted literal that spans newlines (a heredoc):

```jennifer
def sql as string init 'SELECT *
FROM users
WHERE name = ?';                 # three lines, verbatim

def pattern as string init '\d{4}-\d{2}-\d{2}';   # a regex, no double-escaping
```

Raw literals suit regexes, Windows-style paths, and embedded JSON, where the
cooked form would need `\\` everywhere. To put a **single quote inside** a string,
use the cooked form (`"it's"` or `"it\'s"`); a raw literal ends at the first `'`,
so it cannot contain one. There is no `r"..."` prefix.

### String interpolation (`{expr}` in cooked strings)

A **cooked** `"..."` string interpolates: each unescaped `{expr}` is a slot, one
Jennifer **expression** evaluated in the current scope and stringified in place, so
a value sits beside its label without `sprintf` verb / argument matching:

```jennifer
def name as string init "Ada";
def n as int init 41;
def xs as list of int init [1, 2, 3];

io.printf("hello {$name}, next is {$n + 1}\n");   # hello Ada, next is 42
io.printf("list {$xs}, first {$xs[0]}\n");        # list [1, 2, 3], first 1
```

A slot may be any single expression: a variable, a constant (`{MAX}`), a field or
index access (`{$p.x}`, `{$xs[0]}`), arithmetic (`{$a + $b}`), or a call
(`{strings.upper($s)}`). Stringification is the `convert.toString` form, so every
value kind interpolates and **no `use convert` is required**. The rules:

- A slot is **one expression**, not a statement: a `;`, `def`, `if`, `return`, or
  assignment in a slot is a parse error, and an empty `{}` is an error.
- A **literal brace** is written `\{` / `\}` (backslash, matching `\n` / `\"`); a
  bare unescaped `}` is a lex error that points you at `\}`. A bare `{` is not
  an error, which makes `["{", "}"]` a trap: it lexes as ONE string whose slot
  holds the literal `", "`, so the list has one element. Write `['{', '}']` (or
  `["\{", "\}"]`); `lint` flags a slot holding only a literal as `L116`.
- A **raw** `'...'` string never interpolates; it is the literal form. `'{$x}'`
  is the four-character string `{$x}`, and `'{"port": 8080}'` is literal JSON.
- There is no `f"..."` prefix: the cooked / raw split is the opt-in.

A slot is real code, so an undefined variable inside one (`"{$typo}"`) is caught at
parse time, like any other reference. **Keep slots simple** (variables, field /
index access, arithmetic); a side-effecting or expensive call reads better
pulled out to a variable first (the [`lint`](best-practices.md#lint-for-suspect-patterns-with-jennifer-lint) `L204` check flags a call
in a slot). To build a string with a literal brace *and* no interpolation, prefer a
raw string.

## Variables and constants

```jennifer
def name as int init 5;            # declare and initialize
def count as int;                  # declare with the zero value of int (0)
def const MAX as int init 100;     # constant: uppercase name, init required
```

Uninitialized variables get the **default value** of their declared
type (see the [Types](#types) table).

**`init` accepts any expression of the declared type**, not just
literals. Arithmetic, comparisons, function calls, and index reads all
work as long as the result kind matches:

```jennifer
def xs as list of int init [7, 8, 9];
def half as float init 5 / 2;                # 2.5 (arithmetic)
def isZero as bool init 1 == 0;              # false (comparison)
def winner as string init decide(1, 2);      # whatever decide() returns
def first as int init $xs[0];                # element read
```

The same goes for `def const NAME`: the `init` expression is evaluated
once at declaration time and the result is frozen.

**Top-level code runs in source order, so a constant exists from its `def
const` on.** Reading one in top-level code above its definition is an error when
the program loads (`constant B is used before its definition on line 9`). A
function body may name a constant defined further down (functions usually run after
the whole top level), and so may a func literal's body, but a function *called* during top-level setup, before that
`def const` has run, raises a runtime error saying so. A global variable works
the same way: such a function reading, assigning or changing it before its
`def` has run throws `variable $x is read before its definition has run` (or
`assigned` / `changed`). Define globals above the code that first uses them.

**At the def site, names are bare identifiers (no `$`).** The `$` sigil is
reserved for use-site references that read or assign a variable. So:

```jennifer
def x as int init 5;     # def site: bare name
io.printf("%d\n", $x);   # use site: $ prefix
$x = 42;                 # assignment: $ prefix

def $x as int init 5;    # ERROR: drop the $ here
```

Constants take no `$` anywhere (the sigil marks mutable variables):

```jennifer
def const MAX as int init 100;
io.printf("%d\n", MAX);   # use site: bare name
MAX = 200;               # ERROR (parse error): a constant cannot be assigned
```

**Constant names must be UPPERCASE.** The full rule is
`[A-Z][A-Z0-9]*(_[A-Z][A-Z0-9]*)*`: one or more uppercase chunks joined by
single underscores, each starting with a letter and digits allowed after it.
`MAX`, `MAX_RETRIES`, `HTTP_OK`, `A_B_C`, `SHA256`, and `HTTP2` are all legal;
`max`, `Max`, `_MAX`, `MAX_`, `MAX__INT`, and `AES_256` are not. The
uppercase-only rule is what tells the parser at use sites that a bare
identifier is a constant reference, not a variable that forgot its
`$`. Constants also **require an `init` expression**; there is no
"declare-then-set" form (`def const X as int;` is rejected).

Assignment uses `=`:

```jennifer
def x as int init 0;
$x = 42;          # ok
$x = "string";    # error: cannot assign string to int variable
```

## Function values

A **function value** (type `func`) is a first-class handle to a top-level
function. The parser tells a call from a name by one rule:
**a bare function name in expression position is the function value; a name
followed by `(` is a call.**

```jennifer
func greet(name as string) { return "hi " + $name; }

def f as func init greet;   # `greet` (no parens) is the function value
io.printf("%s\n", $f("ada"));   # call it through the variable -> "hi ada"
```

Function values are ordinary values: pass them to functions, store them in a
`list of func` or a struct field, and return them.

```jennifer
func applyTo(fn as func, x as int) { return $fn($x); }
func double(n as int) { return $n * 2; }
io.printf("%d\n", applyTo(double, 21));   # 42
```

Call one through any function-valued expression, not just a variable:
`$fns[0]($x)` (a `func` in a list), `makeAdder(1)(2)` (a returned `func`).

Library and module functions are values the same way: `math.sqrt` or
`strings.upper` without `(` is the library function, `semver.isValid` an
exported module function, so they go straight into a callback:

```jennifer
def roots as list of float init lists.map([1.0, 4.0, 9.0], math.sqrt);
def f as func init strings.upper;
io.printf("%s %v\n", $f("hi"), $f == strings.upper);   # HI true
```

A library function checks its arguments when called, as a direct call does;
a module function runs in its module, so its structs keep their identity. A
name that is neither a constant nor a function stays an error.

Key properties:

- **Immutable.** Holding a function in a value aliases nothing and can never
  become a write-through handle, so the value-semantics rule is untouched -
  copying a `func` shares the underlying function, and there is nothing to mutate.
- **Checked at the call site.** Arity and argument kinds are checked when you
  *call* the value, as for a named function call; a wrong count or kind is a
  positioned runtime error. An optional signature (`func(string, int) as bool`)
  also checks the result, and refuses a function whose declared types do not
  fit where it is bound; see [Functions](functions.md#functions-as-values).
- **The zero is a null function.** `def f as func;` with no `init` is a null
  handle: `$f == null` is true (test whether a callback was set), and calling
  it throws `"runtime"` naming it (`` `$f` is null: ... ``) before any argument is
  evaluated. `null` can also be written where a func type is bound: `def f as
  func(int) init null;`, `$f = null;`, an argument to a `func(...)` parameter
  of your own or a module's function, and a field (below). A library builtin's
  callback parameter and a list or map element do not take it, nor does any
  other type. Lint L125 reports a call through a func that may be null where
  no `!= null` test guards it.
- **No `&name`.** There is no reference sigil (it would read as a pointer the
  language does not have). A function value names a top-level `func`, a
  library or module function, or is a [func literal](functions.md#func-literals),
  which captures a copy of the enclosing locals it reads.

The payoff is the higher-order [`lists`](../libraries/lists.md) layer, which takes
a `func` per element: `lists.map` / `filter` / `reduce` / `find` / `any` / `all` /
`sortBy`, and `sortWith`, which takes a comparator.

```jennifer
use lists;
func isEven(n as int) { return $n % 2 == 0; }
def evens as list of int init lists.filter([1, 2, 3, 4, 5], isEven);   # [2, 4]
```

## Scoping

- Each `{...}` block introduces a new scope.
- A binding is visible from its `def` to the end of the enclosing block, and
  is inherited by inner blocks.
- Inner scopes can **read** outer bindings but **cannot redefine** a name
  already in scope (no shadowing). Shadowing is rejected when the
  program is parsed, before anything runs.
- A function **parameter** sharing a global's name (`func f(token as
  string)` next to a global `token`) still loads, but is deprecated: lint
  reports it (L301), `jennifer fix` renames it to `tokenArg`, and 0.32.0
  refuses it like any other shadowing. Every other binder in the body
  (`def`, a `for` variable, a `catch` or `match` binding) is refused already.
- A `for` loop opens a private scope wrapping `init`/`cond`/`step`/body, so
  the loop variable does not leak out.
- Constants follow the same scoping rules and reject any later assignment.

## Lists and maps

```jennifer
use io;

# A list is an ordered, 0-indexed, mutable sequence.
def xs as list of int init [10, 20, 30];
io.printf("%d\n", $xs[0]);          # 10
$xs[1] = 99;                     # index write
io.printf("%d\n", len($xs));        # 3

# A map is a key->value lookup. Iteration is in insertion order.
def m as map of string to int init {"a": 1, "b": 2};
io.printf("%d\n", $m["a"]);         # 1
$m["c"] = 3;                     # adds new key
$m["a"] = 99;                    # updates existing

# Iterate a list's elements, or a map's keys.
for (def x in $xs) { io.printf("%d ", $x); }      io.printf("\n");
for (def k in $m) { io.printf("%s ", $k); }       io.printf("\n");
```

Rules:

- **Out-of-bounds list reads and writes are errors**, not silent
  no-ops. So are reads of missing map keys; use
  [`maps.has($m, key)`](../libraries/maps.md) to test for presence first.
- **Lists and maps copy on assignment and on function-call binding.**
  `$ys = $xs;` makes an independent copy; mutating `$ys[0]` doesn't
  change `$xs`.
- **`const` is deep.** `def const NUMS as list of int init [1, 2, 3];`
  rejects both `$NUMS = ...` and `$NUMS[0] = ...`. Nested const
  lists/maps follow the same rule transitively.
- **Nesting works**: `list of list of int`,
  `map of string to list of int`, and so on. See
  [Nested lists and maps](#nested-lists-and-maps) below for the
  shape rules; [best practices](best-practices.md#why-4-levels-of-nesting-is-a-code-smell)
  has guidance on when nesting gets too deep.
- **Empty literals require a declared type**: `[]` and `{}` are valid
  literals but the surrounding `def x as list of T` decides what they
  hold.

### The `$xs[]` append sugar

`$xs[] = item;` appends: it writes to the position just past the end of the
list.

```jennifer
def xs as list of int init [];
$xs[] = 10;
$xs[] = 20;
$xs[] = 30;
# $xs is now [10, 20, 30]
```

It gives the same result as `$xs = lists.push($xs, item);`.

Rules:

- **Write-only.** `$xs[]` is only meaningful as a write target. Any
  read context (`io.printf($xs[])`, `def y init $xs[] + 1`) is a
  parse error.
- **Any place you can assign to.** `[]` may end a chain of fields and
  indexes, so a list inside a struct or another collection grows in place
  too: `$order.items[] = $item;`, `$grid[$y][] = 0;`,
  `$index[$word][] = $line;`.
- **Lists and bytes only.** `$m[] = ...;` on a map errors at runtime;
  maps have no "end-of" position.
- **Type-checked.** The value is checked against the list's declared
  element type, same as `$xs[i] = item;`.
- **`const` is still deep.** `$NUMS[] = ...;` on a `def const` list
  errors with the usual "cannot mutate contents of constant" message.
- **Amortized O(1) per append.** `$xs[]` grows the list in place, so
  appending N items is O(N). `$xs = lists.push($xs, item);` is updated in
  place too (see [in-place updates](performance.md#in-place-updates)), but
  `lists.push` into another variable returns a *new* list and copies the
  whole input, so `$ys = lists.push($xs, item)` in a loop is O(N^2). Keep
  `lists.push` for "a new list, the original untouched".

### Slicing with `a..b`

`$xs[a..b]` takes a **half-open** slice `[a, b)` of a list, and returns a
**fresh copy**: it includes index `a` and excludes index `b`.

```jennifer
def xs as list of int init [10, 20, 30, 40, 50];
def mid as list of int init $xs[1..4];   # [20, 30, 40]
$mid[0] = 99;                            # mutating the slice...
io.printf("%d\n", $xs[1]);               # ...leaves the source at 20
```

Either endpoint may be omitted to run to the edge:

```jennifer
def xs as list of int init [10, 20, 30, 40, 50];
def tail as list of int init $xs[2..];   # from index 2 to the end   -> [30, 40, 50]
def head as list of int init $xs[..3];   # from the start to index 3 -> [10, 20, 30]
def all as list of int init $xs[..];     # a full copy               -> [10, 20, 30, 40, 50]
```

The same `..` slices **bytes** and **strings** too (strings are
rune-indexed, so `$s[0..5]` is the first five *characters*, not bytes):

```jennifer
def s as string init "hello world";
io.printf("%s\n", $s[0..5]);             # hello
io.printf("%s\n", $s[6..]);              # world
```

Rules:

- **Half-open and int-bounded.** `a..b` is `[a, b)`; both bounds are int.
- **A copy, never a view.** A slice is value-semantic like any other
  assignment, so mutating the slice never touches the source (and vice
  versa).
- **Read-only.** `$xs[a..b] = ...;` is a parse error: a slice is a copy, so
  a write through it could not reach the original.
- **Strict bounds.** `0 <= a <= b <= len` or it's a positioned runtime
  error (an out-of-range or inverted slice never clamps silently).
- The same `..` builds a list on its own (`1..5` is `[1, 2, 3, 4]`) and
  drives a `for`-each loop; see
  [control-flow](control-flow.md#conditionals-and-loops). For a stepped or reversed range,
  use [`lists.range(start, stop, step)`](../libraries/lists.md). A list built from a range is
  capped in length (a `for`-each over it is not); past the cap it is an error
  of kind `"limit"`.

### Nested lists and maps

Compound types nest by repeating the keyword. `list of list of int` is a
list whose elements are themselves lists of ints; `map of string to list
of int` is a map whose values are lists of ints. A type may nest up to
1000 levels (64 in the TinyGo build), and so may a value; storing one that would
nest deeper throws kind `"limit"`.

#### The "different dimensions, same type" gotcha

In C or Java, `int[3][3]` is a 3×3 grid of exactly nine ints. **A Jennifer
type fixes no shape.**

The declared type only fixes *what each level holds*, not *how many
elements are at each level*. So all of these are the same `list of list of
int` type:

```jennifer
# 2×2 grid: two rows of two columns
def gridA as list of list of int init [[1, 2], [3, 4]];

# 3×3 grid: three rows of three columns
def gridB as list of list of int init [[0, 0, 0], [0, 0, 0], [0, 0, 0]];

# Jagged: rows have different lengths
def gridC as list of list of int init [[1], [2, 3], [4, 5, 6]];

# Empty: zero rows
def gridD as list of list of int init [];
```

Same declared type, four different shapes. At runtime each list
knows only its own length; reading `$gridA[2]` is an out-of-bounds error
(only indices 0 and 1 exist), reading `$gridC[2][2]` works (the third
row has three elements), but `$gridC[0][2]` is out of bounds (the
first row has only one element). **`len($gridC[i])` is the only way to
ask "how wide is this particular row?"**

If you need a strict shape, enforce it in code:

```jennifer
func makeGrid(size as int) {
    def out as list of list of int init [];
    for (def i as int init 0; $i < $size; $i = $i + 1) {
        def row as list of int init [];
        for (def j as int init 0; $j < $size; $j = $j + 1) {
            $row[] = 0;
        }
        $out[] = $row;
    }
    return $out;
}
```

When you start counting brackets, use a struct instead; see
[best practices](best-practices.md#why-4-levels-of-nesting-is-a-code-smell)
for the heuristics.

## Bytes

`bytes` is a **mutable byte sequence**. It acts like a `list of int`,
with two differences:

- Each element is constrained to `int` in `[0, 255]`. A write outside
  that range is a positioned runtime error.
- Indexing returns the byte as an `int`, not a one-byte `bytes`
  (`$b[i..i + 1]` gives that).

```jennifer
use encoding;
use io;

# Constructing: bytes has no literal form. Encode a string,
# or start empty and append.
def fromString as bytes init encoding.encode("utf-8", "Hello");
def grown as bytes;
$grown[] = 0x48;
$grown[] = 0x69;

io.printf("fromString:  %v\n", $fromString);  # bytes[48 65 6c 6c 6f]
io.printf("grown:       %v\n", $grown);        # bytes[48 69]
io.printf("len:         %d\n", len($fromString));  # 5

# Reading: $b[i] is the byte's value as int.
io.printf("first byte:  %d (= 0x%d|base=16)\n", $fromString[0], $fromString[0]);

# Writing: same int-in-range rule.
$fromString[0] = 0x68;       # lowercase h
io.printf("after edit:  %v\n", $fromString);

# Round-trip back to string.
def s as string init encoding.decode("utf-8", $fromString);
io.printf("string back: %s\n", $s);
```

### Why `bytes` is its own type (not just `list of int`)

A `list of int` holds any 64-bit signed integer; `bytes` holds only bytes.
The runtime enforces this on every write, so I/O, hashing, encoding and
crypto code can rely on it: `$b[i] = 256;` is a positioned runtime error,
not a silent truncation.

### Value semantics, just like lists and maps

```jennifer
def src as bytes init encoding.encode("utf-8", "Hi");
def dst as bytes init $src;
$dst[0] = 0x78;            # mutates only dst
# $src is still bytes[48 69]
```

Function parameters bind by copy too, so a `func mutate(b as bytes)`
that writes into `$b` doesn't leak back to its caller. A parameter the
function never writes is not copied at all: it is read in place, whatever
its size (see [Performance](performance.md)). `const` is
deep: `def const B as bytes init ...;` rejects both `$B = ...` and
`$B[i] = ...`.

### The `$b[] = byte;` append form

Bytes share the append sugar with lists:

```jennifer
def buf as bytes;
$buf[] = 0x48;
$buf[] = 0x69;
# buf is now bytes[48 69]
```

The byte you append must be an `int` in `[0, 255]`.

### Codecs and rune vs byte counts

- `encoding.encode(codec, s)` and `encoding.decode(codec, b)` are the
  bridges, for UTF-8, UTF-16, UTF-32 and the single-byte encodings.
- `decode` is **strict at boundaries**: invalid UTF-8 input
  is a runtime error, not a silent replacement character.
- `len($b)` returns the **byte count**; `len($s)` on a string returns
  the **rune count**. They will disagree for any non-ASCII input.
- `io.readBytes(n) -> bytes` reads `n` bytes from stdin;
  `io.readChars(n) -> string` reads `n` Unicode code points (1-4
  bytes each, decoded from UTF-8). See
  [libraries/io.md](../libraries/io.md) for details.

## Structs

A **struct** names a fixed set of typed fields. Use one wherever a bundle
of values would otherwise be a map keyed by string literals: the fields are
checked at construction, the field names are part of the type, and `$p.x`
is faster and clearer than `$m["x"]`.

A struct is defined once at the top level and reused everywhere:

```jennifer
def struct Point { x as int, y as int };
def struct Line { from as Point, to as Point };
```

The shape is `def struct Name { field as type, field as type, ... };`.
Struct and field names follow the identifier rule (a letter, then letters
and digits, up to 64 characters). The trailing `;` is required.

### Constructing, reading, writing

```jennifer
# Construct: every field must be named at the literal, except one with a
# declared default (see below; the built-in `Error` may leave out file / line /
# col, see control flow; a library struct may leave out any field).
def p as Point init Point{x: 3, y: 4};

# Read.
io.printf("%d %d\n", $p.x, $p.y);    # 3 4

# Write.
$p.x = 30;
```

The struct literal `Point{x: 3, y: 4}` requires **every** field that has
no default; a missing one is a positioned error, and so is an unknown one (`z: 5`
on a `Point`). Both are caught when the program **loads**, before its first
statement runs, even for a literal in a branch that never executes or in a
field default no value is ever built from; the same
holds for an enum variant's payload fields and for library and module struct
types. (`jennifer lint` reports it too, as `L113`, for types declared in the same
file.) Field order in the literal is free.

A literal of a **library** struct (`net.Datagram{data: $b, peer: $addr}`,
`archive.UnpackOptions{maxEntries: 100}`) is the exception: it may leave out
any field, and each left-out field takes its zero value, the value a
`def d as net.Datagram;` gives it. The library owns the type and may add a field
in any release; requiring every field would make each addition a breaking
change. The same holds
for a struct of a module that ships with Jennifer, in the system module
directory (`jwt.Policy{iss: $issuer}`, `http.Options{timeoutMs: 500}`): it
changes on upgrade just as a library does. An unknown field is still an error at
load. Your own structs and those of a module you import locally, through `-I`
or as a vendored deck keep the every-field rule, since you control both the type
and its literals.

`def p as Point;` (no `init`) gives every field its declared zero,
recursing through nested struct fields. So `def L as Line;` produces
`Line{from: Point{x: 0, y: 0}, to: Point{x: 0, y: 0}}`.

### Field defaults

A field may declare a default with `init`. A literal may leave that field
out, and `def x as T;` fills it with the default instead of the zero value:

```jennifer
def const LEVEL as int init 6;
def struct Options {
    level as int init LEVEL,
    sep as string init ",",
    tags as list of string init ["main"],
    quiet as bool
};

def o as Options init Options{quiet: true};   # level 6, sep ",", tags ["main"]
def z as Options;                              # the same, quiet false
def n as Options init Options{level: 0, quiet: false};   # an explicit 0 stays 0
```

| | |
|---|---|
| Allowed | a literal, `-` and a number, a `def const` (also `alias.NAME`) or a field of one, an enum variant, and a list, map or struct literal of those |
| Refused at load | a call, a variable, an operator, an interpolated string: `default of field "x" in struct "A" must be a constant` |
| Refused at load, too | a default whose literal leaves out a field leading back to it: `next as list of A init [A{n: 1}]` on `A` (give the field: `[A{n: 1, next: []}]`) |
| Type | checked against the field's type when the default is first used; `null` fits a func type only |
| `def const` | defined above the first value of the type that is built, as for any global |
| Enum variants | a payload field takes a default the same way: `Circle { r as float init 1.0 }`, `Shape.Circle{}`; `def s as Shape;` fills the first variant's defaults |
| Modules | the default is evaluated in the module that declares the type, so a `def const` it names is that module's |

An optional callback is a func field with `init null`: a literal may leave it
out, `cb: null` and `$x.cb = null` clear it, and the code that calls it tests
`$x.cb != null` first. Only a func-typed field takes `init null`; any other
type keeps `default of field "x" expects int, got null`. A named function
stays a default where it is a real behaviour (`compare as func(Row, Row) as
bool init byName`).

```jennifer
def struct Job { name as string, onDone as func(string) init null };
def j as Job init Job{name: "a"};          # no callback
if ($j.onDone != null) {
    $j.onDone($j.name);
}
```

A field without `init` keeps its zero value in `def x as T;`, but a literal
must name it. `init 0` (or `init ""`, `init false`, `init []`) gives the
same value and makes the field optional in a literal: write it when the
zero is the intended default, leave it out when every literal should state
the field.

### Nested structs and chained access

A field can be a struct, a list, a map, or any combination. Reads and
writes chain through `.field` and `[index]` in any order:

```jennifer
def L as Line init Line{from: Point{x: 0, y: 0}, to: Point{x: 10, y: 20}};

io.printf("%d\n", $L.to.x);    # 10 (field after field)

$L.from.x = 5;                  # write through the chain
```

A struct field that's a list works the same way: `$bag.items[0] = 99;`
descends through the `.items` field and writes into the list at index 0.

### Value semantics

Like lists, maps, and bytes, structs are **value-typed**:

```jennifer
def p as Point init Point{x: 1, y: 2};
def q as Point init $p;     # independent copy
$q.y = 99;
# $p is still Point{x: 1, y: 2}; $q is Point{x: 1, y: 99}.
```

Function parameter binding copies too, so `func translate(pt as Point, dx as int)`
that writes into `$pt` doesn't leak back to the caller.

### `const` is deep

`def const ORIGIN as Point init Point{x: 0, y: 0};` rejects both
`$ORIGIN = ...` (rebinding) and `$ORIGIN.x = ...` (content mutation),
including writes through nested struct fields: as with lists and maps, a
`const` value is frozen at every depth.

### Strict at boundaries

- **Unknown struct type at declaration**: `def x as Widget;` when no
  `def struct Widget` exists is a positioned runtime error
  ("unknown struct type").
- **Missing or unknown field at the literal**: positioned errors that
  point at the offending position.
- **Field type mismatch on write**: `$p.x = "hi";` on `x as int`
  errors with the declared type and the actual value's kind.
- **Field access on a non-struct value**: `$xs.foo` where `$xs` is a
  list errors with "field access `.foo` requires a struct, got list".

## Enums (sum types)

A **struct** bundles several values that all exist at once. An **enum** models
the opposite: a value that is *exactly one* of a fixed set of **variants**. Each
variant is either a payload-less tag or carries its own named fields (a
mini-struct).

```jennifer
def enum Shape {
    Circle{r as float},
    Rect{w as float, h as float},
    Empty
};
```

Construct a value by naming the variant:

```jennifer
def a as Shape init Shape.Circle{r: 2.0};
def b as Shape init Shape.Rect{w: 3.0, h: 4.0};
def e as Shape init Shape.Empty;              # payload-less: no braces
```

### Consuming an enum with `match`

You do not read an enum's payload with `.field`: only *one* variant is
present, so `$s.r` would be meaningless when `$s` is a `Rect`.
Instead, `match` dispatches on the variant and hands you the payload:

```jennifer
def enum Shape { Circle{r as float}, Rect{w as float, h as float}, Empty };

func area(s as Shape) {
    match ($s) {
        when Circle(c) { return 3.14159 * $c.r * $c.r; }   # $c holds { r }
        when Rect(rc)  { return $rc.w * $rc.h; }            # $rc holds { w, h }
        when Empty     { return 0.0; }                      # no binder
    }
    return -1.0;
}
```

`when Circle(c)` binds the payload into a fresh `$c` for that arm only.
`when Empty` matches the payload-less variant with no binder. The bound `$c` is
a **read-only** snapshot: you read its fields (`$c.r`); to transform the data,
build a new value.

A `match` over an enum must be **exhaustive**: every variant must be covered, or
the `match` must carry an `else`. A forgotten variant is an **error when the program loads**,
so adding a variant later flags every `match` that needs updating.

### Value semantics, equality, zero

Enums copy by value like structs (`def b as Shape init $a;` is an independent
copy), and compare equal when they are the same variant with equal payload
(`Shape.Circle{r: 2.0} == Shape.Circle{r: 2.0}` is `true`;
`... == Shape.Empty` is `false`). `const` is deep.

`def s as Shape;` with no initializer gives the **first declared variant**, with
its payload zeroed. So a recursive enum should declare a payload-less base case
first:

```jennifer
def enum Lst { Nil, Cons{head as int, tail as Lst} };
def empty as Lst;             # -> Lst.Nil (a finite, well-defined zero)
```

An enum whose *first* variant refers to itself by value has no finite zero and is
rejected when the program loads.

### Naming

Enum and variant names take any capitalization (`Shape`/`Circle`,
`shape`/`circle`, `RGB`/`Red`): the interpreter resolves `Shape.Circle` by
lookup, not by case.

An all-`UPPERCASE` enum name is also the spelling of a **constant**, so if a constant or variable of the same name is in
scope, it wins and `RGB.Red` reads as a field access on it. Rename either one to
clear the ambiguity.

### Encoding an enum as JSON

`json.encode` writes an enum in the conventional *externally tagged* form: a
payload-less variant becomes its name as a string, and a payloaded one a
single-key object naming the variant.

```jennifer
io.printf("%s\n", json.encode(Shape.Circle{r: 2.5}));   # {"Circle":{"r":2.5}}
io.printf("%s\n", json.encode(Shape.Empty));              # "Empty"
```

Decoding does not rebuild an enum: the wire form carries no enum type, so
`json.decode` gives you the plain string or map and your program decides what it
means.
