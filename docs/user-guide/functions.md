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

### An optional options struct

The last parameter may be optional when its type is a struct: `name? as T`.
A call passes it or leaves it out; left out, the parameter is `T` made without
fields, so its [field defaults](types-and-values.md), else zero values. This
is how a function takes tuning options under one name:

```jennifer
def struct FetchOptions {
    retries as int init 3,
    timeoutMs as int init 5000
};

func fetch(url as string, opts? as FetchOptions) as string {
    # ... $opts.retries, $opts.timeoutMs ...
}

fetch("https://example.org/");                              # the defaults
fetch("https://example.org/", FetchOptions{retries: 0});    # timeoutMs 5000
```

| | |
|---|---|
| Which parameter | the last one only, and only one per function |
| Its type | a struct: a user, module or library struct. Not a scalar, list, map, enum or opaque library type: an object such as `json.Value` or a handle such as `fs.File` (load error) |
| Left out | `T` made without fields; the function cannot tell it from an explicit `T{}`, so every options struct must mean "the default" when made without fields |
| Arity | `n - 1` or `n` arguments; the last, when given, must be a `T` |
| Signature | `func(string, FetchOptions?)`: a function bound to it must declare the slot (a call through it may leave the argument out). A function with the slot also fits `func(string)`. The slot's type follows the rule above, wherever the type is written (`func(int?)` is a load error) |
| Docblock | `@param opts? {FetchOptions} ...`; a tag that disagrees with the declaration is a docblock warning |

### Variadic functions

The last parameter may collect the remaining arguments of a call into a list:
`...name as list of T`.

```jennifer
func sum(...xs as list of int) as int {
    def total as int init 0;
    for (def x in $xs) { $total = $total + $x; }
    return $total;
}

sum();                 # 0
sum(1, 2, 3);          # 6
def scores as list of int init [70, 95];
sum(...$scores);       # 165: the list is passed as $xs
```

| | |
|---|---|
| Which parameter | the last one only; a function has either a variadic or an optional parameter, not both |
| In the body | an ordinary `list of T`, empty when the call passes nothing for it |
| Arguments | each must be a `T`; the error names the argument: `argument 2 to "sum" must be int, got string` |
| Spread `...list` | the last argument, in the variadic parameter's place: `f(1, ...$xs)` for `f(a as int, ...xs as list of int)`. It does not mix with single values (`sum(1, ...$xs)` is an error) |
| Library functions | take no spread, also those that take any number of arguments (`path.join`, `io.printf`) |
| Generic | `func maxOf[T ordered](first as T, ...rest as list of T) as T`; collected arguments bind `T` like any other |
| Signature | `func(...list of int) as int`: a function bound to it must be variadic in the same place. A variadic function also fits every fixed signature it can take the arguments of: `sum` fits `func(int, int) as int` |
| By name | `meta.call("sum", 1, 2)` collects like a direct call |
| Docblock | `@param ...xs {list of int} ...`; a tag that disagrees with the declaration is a docblock warning |

Make a function variadic when its callers write the values out
(`maxOf($a, $b)`); data that is in a list already is a `list of T` parameter
(`total($prices)`). Offer one of the two, not both.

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

### Generic functions

A function may leave a type open and take it from each call. **Type parameters**
stand in brackets after its name, and are types in the signature and the body:

```jennifer
func quicksort[T ordered](xs as list of T) as list of T {
    if (len($xs) < 2) { return $xs; }
    def pivot as T init $xs[0];
    def low as list of T;
    def high as list of T;
    for (def k in 1..len($xs)) {
        if ($xs[$k] < $pivot) { $low[] = $xs[$k]; } else { $high[] = $xs[$k]; }
    }
    def out as list of T init quicksort($low);
    $out[] = $pivot;
    for (def x in quicksort($high)) { $out[] = $x; }
    return $out;
}

def words as list of string init quicksort(["pear", "apple", "fig"]);
def nums as list of int init quicksort([3, 1, 2]);
```

`T` is one concrete type for the whole call. It is not an "any" type:
`list of T` holds one type, and `def x as T` accepts only that type.

| | |
|---|---|
| Bound by | the first argument whose parameter type mentions `T`, from the value: a variable's declared type, a literal's elements, a function's declared parameters and result |
| Other arguments | must have exactly that type; an int does not become a float: `argument 2 to "maxOf" must be int (T is int from argument 1), got float` |
| Nothing binds it | an empty literal `[]`, a task or channel not yet stored in a typed variable, a callback without a declared result: name the types, `quicksort[int]([])`, one per type parameter |
| Named where the arguments bind it | refused at load, so a call has one spelling |
| Result | may mention `T`; checked at every `return` |
| Several | `func mapped[T, U](xs as list of T, f as func(T) as U) as list of U` |
| Names | not the name of a struct, enum or other type parameter; the function's own name needs a lower-case letter |
| Func literals | cannot declare type parameters; one inside a generic function may use the function's |
| Structs, enums | cannot be generic |

A **constraint** after the name says what the body may do with a value of type
`T`. The body is checked against it at load, in code that never runs too, so a
function that loads works for every type it accepts:

| Constraint | Types | The body may |
|---|---|---|
| none | any | store, copy, pass and return it, compare it with `==` / `!=`, use it as a map key; take the `len` of a `list of T`, index it and iterate over it |
| `ordered` | `int`, `float`, `string` | also `<` `<=` `>` `>=` |
| `number` | `int`, `float` | also arithmetic: `+` `-` `*` `/` `//` `%` |

`/` gives a float, so `def x as T init $a / $b;` fails when `T` is `int`.

A module's generic function takes the importer's types: `m.firstOf($items)`
returns the importer's own struct. As a [function value](#functions-as-values)
a generic function binds its type parameters at each call; bound to a signature,
`def f as func(int) as int init same;`, it must fit that signature.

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

Named functions can only be defined at the top level (not inside another
function's body); a function in place is a [func literal](#func-literals).
Function bodies inherit the global scope, so top-level variables are visible
inside functions (subject to the no-shadowing rule).

### What each scope reads and changes

| Name | Top level | Named function | [Func literal](#func-literals) | [`spawn`](concurrency.md) block |
|---|---|---|---|---|
| Global (top-level `def`) | read, change | read, change | read, change; live, in the task the literal is called in | read, change its own copy, taken at launch; the parent never sees the change |
| Constant (`def const`, module constant) | read | read | read | read |
| Own parameter | - | read, change; the caller's variable is unaffected | read, change | - |
| Own local (`def`, loop variable, `catch` binding) | is a global | read, change | read, change | read, change |
| Enclosing function's local or parameter | - | not visible | **read only**: a copy taken when the literal is evaluated | read, change its own copy, taken at launch |
| `match` binder | read only | read only | read only | read only |

A local ends at the `}` of the block that declares it. Writing a captured name
or a match binder is refused at load, with a message naming which it is; a
constant is written bare, so `C = 2;` does not parse. A `spawn` inside a func
literal copies the literal's captures and keeps them read only.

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

## Func literals

A **func literal** is a function without a name, written where a value goes:
`func(params) [as T] { body }`, the declaration without its name. Its value
is a `func` like any other:

```jennifer
use lists;

func scale(xs as list of int, k as int) as list of int {
    return lists.map($xs, func(n as int) as int {
        return $n * $k;
    });
}

func adder(k as int) as func(int) as int {
    return func(n as int) as int { return $n + $k; };
}

def add5 as func(int) as int init adder(5);
io.printf("%v %d\n", scale([1, 2, 3], 3), $add5(1));   # [3, 6, 9] 6
```

| | |
|---|---|
| Parameters | types required, as in a declaration |
| Result | `as T` optional; when declared, checked at every `return` |
| Enclosing locals and parameters the body reads | **captured**: copied when the literal is evaluated; a later change outside is not seen |
| Captured names in the body | read-only; assigning or appending to one is an error at load (`def` a variable from it to change a copy) |
| Globals | read live, from the task the literal is called in, as a named function reads them |
| Names | a parameter or local of the literal may not shadow an enclosing name |
| `return` | leaves the literal |
| `defer` / `errdefer` | run when the literal's call returns |
| `break` / `continue` | do not cross the literal |
| Modules | a literal written in a module runs in that module, wherever it is called |

Each evaluation captures anew, so a literal in a loop sees that iteration's
values:

```jennifer
def fs as list of func init [];
for (def i in 0..3) {
    $fs[] = func() as int { return $i; };
}
# calling each gives 0, 1, 2
```

Every call starts from the same captured values: a literal holds no state
that persists between calls. Displayed, a literal's value is `<func literal>`.

The REPL does not resolve its input, so a literal there captures nothing (see
[REPL](../technical/cli_repl.md#func-literals)):

| In the REPL | |
|---|---|
| A literal at the top level of an input, reading its own parameters, locals and globals | works as in a file |
| A literal inside a function, block, loop, `spawn` or another literal | refused at load: write it at the top level of the input, or in a file |
| A top-level literal whose parameter or local reuses a global's name | refused at load, as in a file |

