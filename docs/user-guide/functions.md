# Functions

```jennifer
use io;

func greet(name as string) {
    io.printf("hello, %s\n", $name);
}

greet("Jennifer");   # call it from top level
```

Two keywords, two jobs:

- `def [const] NAME ...` introduces a **binding** (variable or constant).
- `func NAME(p as TYPE, q as TYPE) { ... }` introduces a **function**.

## Parameters and return values

**Parameters** use bare identifiers (same rule as `def`) and each has a
declared type. Inside the body, parameters are referenced as `$p` like any
other variable. A call with the wrong number of arguments, or an argument of
the wrong kind, is a positioned error.

**Return values** use `return EXPR;` to return a value or `return;` to return
`null`. A body that runs to the end without `return` also yields `null`.

### Declared return types

A function may declare the type it returns, written like any other type:

```jennifer
func parse(s as string) as list of string {
    return strings.split($s, ",");
}

func log(msg as string) as null {   # returns nothing
    io.printf("%s\n", $msg);
}
```

| Declared | Checked |
|---|---|
| `as T` | every `return` with the check a `def x as T` does, and falling off the end (`null`) too. The error, kind `"result"`, names the function, the declared and the actual type, at the `return`. |
| `as null` | a `return EXPR;` is a parse error; `return;` and falling off the end are fine. |
| nothing | nothing in the function; the use site (`def x as int init f();`) checks the value. |

The return type is optional. `jennifer lint` uses it: L111 compares a call's
declared result with the variable it is stored in, L118 reports an exported
module function without one, and L119 a `@return {type}` tag that disagrees
with it. L120 reports a statement that is only a name (`math.sqrt;`): a
function name without `(` is a value, not a call.

## Hoisting and scope

Functions are **hoisted**: all `func NAME() { ... }` declarations are collected
before any top-level statement runs, so a function can be called from anywhere
in the file, and any function can call any other, or itself:

```jennifer
use io;

func fact(n as int) {
    if ($n == 0) { return 1; }
    return $n * fact($n - 1);
}

io.printf("%d\n", fact(5));    # 120
```

Functions can only be defined at the top level (not inside another function's
body). Function bodies inherit the global scope, so top-level variables are
visible inside functions (subject to the no-shadowing rule).

## Names

**A function cannot take the name of an imported namespace.** After `use io;`,
`func io() { ... }` is rejected:

```text
runtime error at app.j:2:1: function "io" shadows imported namespace "io"
```

A library's members live behind its prefix, so `func printf()` next to
`use io;` is allowed: `printf()` and `io.printf()` are different names. A
function also may not share a name with a top-level variable or constant, and
`len` is a reserved word.

## Functions as values

A function name is also a **function value**: written bare (no `(`), it evaluates
to a `func` you can store, pass, and call later: `def f as func init greet;`
then `$f(args)`. Library and module functions too: `lists.map($xs,
math.sqrt)`, `def v as func init semver.isValid;`. The higher-order `lists`
helpers (`lists.map` / `filter` / `reduce` / ...) take one. See
[Function values](types-and-values.md#function-values) for the rules.

### Signatures

A `func` type may carry a **signature**: `func(string, int) as bool`. A
value bound to a parameter, variable or field of that type is checked each
time it is called through it: the arguments against the parameter types, and
the result against the declared one. A result of another type throws kind
`"result"`, so a module tells a callback that returned the wrong thing from a
fault inside it:

```jennifer
func keep(xs as list of string, guard as func(string) as bool) {
    def out as list of string init [];
    for (def x in $xs) {
        if ($guard($x)) { $out[] = $x; }
    }
    return $out;
}
```

`func(string)` without `as` checks the arguments only. A plain `func` accepts
any function.

A user function whose declared types cannot fit the signature is refused where
it is bound, not at its first call: `def t as func(string) as bool init f;`
throws when `f` takes an `int`, takes two parameters, or declares `as string`.
A builtin, and a function without a declared result, are checked at each call
instead. The signature belongs to the binding: storing the value in a plain
`func` variable or parameter drops the check.
