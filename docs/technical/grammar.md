# Grammar and parser

The grammar the parser accepts, the AST node table, and the parser's
structure.

## The grammar, in two notations

The grammar lives in two companion files, one per notation:

- **[EBNF](grammar_ebnf.md)** - the declarative view: what shapes the
  language contains. Start here to learn or look up the syntax.
- **[PEG](grammar_peg.md)** - the operational view: ordered choice and
  predicates encoding exactly the decisions the recursive-descent parser
  makes (which alternative wins, and which orderings are load-bearing).
  Start here to understand or modify the parser.

Both describe the token stream **after** preprocessing (`include` splices
are already expanded; `use` / `import` do reach the parser), with terminals
written as lexer token classes ([Lexer > Token types](lexer.md#token-types)).
They describe the same language and must be kept in sync - when the syntax
changes, update **both**, in the same commit that changes the parser. The
parser (`internal/parser/parser.go`) is the source of truth.

**Semantic notes that aren't expressed in the grammar:**

- Two separate keywords: `def` introduces a binding (variable or constant);
  `func` introduces a function. The parser dispatches on the keyword alone,
  with no lookahead.
- The name in `defineStmt` is a bare `IDENT`. Writing `def $x as int`
  produces a parse error with a hint to drop the `$` (it's reserved for
  use-site references).
- Operator precedence (lowest to highest): range `..` (non-associative),
  `or`, `and`, unary `not`,
  comparison `< > <= >= == !=`, bitwise or `|`, bitwise xor `^`, bitwise and
  `&`, shifts `<< >>`, additive `+ -`, multiplicative `* / // %`, unary `-`
  and `~`. Binary operators are left-associative; `not` and the prefix
  operators are right-associative (`not not x`, `--x`, and `-~x` are all
  valid). The bitwise family (`| ^ & << >> ~`) operates on `int` only.
- `and` and `or` **short-circuit**: the right operand is not evaluated when
  the left already decides the result. Both operands must be `bool`.
- Unary `not` requires `bool`; unary `-` requires `int` or `float`.
- Comparison operators produce `bool`; `if`/`while`/`for` conditions **must**
  be `bool` (no implicit truthiness). The ordering operators (`< > <= >=`)
  compare two numbers or two strings (strings lexicographically by UTF-8 byte);
  a string/number mix is a type error.
- Mixed `int`/`float` arithmetic promotes `int` to `float`; the result is
  `float`. `%` requires int operands. `+` on two `string` values concatenates.
- **`/` (true division) always returns `float`** (Python 3 semantics). For
  integer-result division use `//`: `5 / 2 = 2.5`, `5 // 2 = 2`.
  `//` on float operands returns the floor as a float (`5.7 // 2.0 = 2.0`).
  Line comments are `#` (not `//`), which leaves `//` free for the operator
  and lets a Jennifer file start with a shebang
  (`#!/usr/bin/env -S jennifer run`).
- Floats always display with a `.` so the type stays visible: `5.0` prints as
  `5.0`, not `5` (`interpreter.DisplayFloat`).
- Functions may only be defined at the top level. Variable definitions, assignments,
  control flow, and expression statements may appear at the top level or inside
  a block.
- Each `block` (`{...}`) introduces a new lexical scope. A binding is visible
  from its `def` to the end of the enclosing block, and is inherited by
  inner blocks; inner scopes **cannot redeclare** a name already visible.
- `for` opens a private scope for its `init`, `cond`, `step`, and body so the
  init variable does not leak out of the loop.
- There is **no required entry point**. Top-level statements execute in source
  order. Functions are hoisted (collected before any top-level statement runs)
  so they can be called regardless of textual order.
- Function bodies inherit the global scope as their outer scope, so top-level
  variables are visible inside functions (subject to the no-shadowing rule).
- Function parameters use bare `IDENT` (no `$`), same as variable definitions.
  Writing `func f($x as int)` errors with "parameter name has no `$`".
- Call sites type-check arguments against the declared parameter types at
  runtime; both arity and per-argument kind are checked.
- A function may declare its return type (`func f() as T`). Every `return`,
  and falling off the end, is checked against it at runtime; `as null` makes
  a `return EXPR;` a parse error. Without a declared type, callers receive
  whatever the body returns (`null` for a bare `return;` or a body that falls
  off the end).
- A bare `IDENT` in expression position is parsed as a `CallExpr` if
  immediately followed by `(`, otherwise as a `ConstRefExpr`. At runtime
  the latter resolves to a constant in scope, else to a **first-class
  function value** if the name is a top-level function (the `func` type), else
  a name that resolves to a variable produces a helpful error ("use
  `$name`"); anything else is an undefined-name error.
- A postfix `(...)` on any value expression (not a bare function-name call,
  which parseCallTail consumes) is a **`CallValueExpr`** - a call through a
  function value: `$f(x)`, `$fns[0](x)`, `makeAdder(1)(2)`. The callee must
  evaluate to a non-null `func`; arity and argument kinds are checked at the
  call site exactly as for a named call.
- **Lists are array-backed sequences**, not linked lists:
  `def xs as list of int init [1, 2, 3]`. Element access is `$xs[i]`,
  0-indexed, in-bounds-checked. Out-of-bounds reads and writes are
  positioned runtime errors.
- **Maps preserve insertion order**: iteration via `for (def k in $m)`
  visits keys in the order they were first inserted; updating an
  existing key does not move it; appending a new key extends. Reads of
  missing keys are runtime errors - use `maps.has($m, key)` to test.
- **Lists and maps are value-typed**: `$ys = $xs;` copies, function
  parameters bind by copy, and `const` is deep (constness extends to
  every nested element). Aliasing is impossible; mutations through
  `$xs[i] = ...` only affect that binding.
- **Index assignment** (`$xs[i][j] = ...`) walks the l-value chain and
  writes into the root binding's own backing **in place** - safe because
  every store site takes a private copy, so no other live binding aliases
  it. The const-target check fires once against the root binding; deep
  constness falls out of the value-semantics invariant.
- **Iteration** (`for (def x in $coll)`) opens a fresh scope per
  iteration. The loop variable is bound to each element (list) or key
  (map). The collection is evaluated once at loop entry; concurrent
  mutation of the original binding during iteration doesn't affect the
  walk because the iterator works against a snapshot.
- **`{` is overloaded**: it opens a block in statement position and a
  map literal in expression position. The parser disambiguates by
  context; the formatter (which doesn't run the parser) tracks the
  classification through a small stack so both forms get the right
  indentation and spacing.

## Parser (`internal/parser`)

Recursive descent with precedence climbing for binary operators. Of the two
grammar files, the [PEG](grammar_peg.md) mirrors the code more closely, down
to which `case` order and peeks are load-bearing.

The exported entry points (`Parse`, `ParseTokens`, and the recovering
`ParseAll`, `ParseAllTokens`, see [error recovery](#error-recovery)) return
a raw `*Program` without running the scope-analysis pass; `parser.Resolve(prog)`
runs it (`Interpreter.Run` calls it). Keeping the two apart lets grammar
tests check parse trees without scope context for every fragment; see
[scope analysis](#scope-analysis).

### AST nodes

| Node                    | Kind | Fields                                                                                                     |
| ----------------------- | ---- | ---------------------------------------------------------------------------------------------------------- |
| `Program`               | root | `Imports []*ImportStmt`, `ModuleImports []*ModuleImportStmt`, `Methods []*MethodDef`, `Structs []*StructDef`, `Enums []*EnumDef`, `PendingEnumMatches []*MatchStmt`, `TopLevel []Stmt`, `NumGlobals int`                 |
| `ImportStmt`            | stmt | `Name`, `AsName` (empty unless `use NAME as ALIAS;`)                                                       |
| `ModuleImportStmt`      | stmt | `Path`, `AsName` (empty unless `import "path.j" as NAME;`; the prefix is then the file stem)               |
| `MethodDef`             | stmt | `Name`, `Params []Param`, `Body *Block`, `Exported` (`export func`), `ReturnType *Type` (nil when none is declared), plus the `GlobalSafe` / `ReentryFree` / `ReturnsOwned` analysis flags |
| `Param`                 | -    | `Name`, `Type`, `Borrow` (never written and of a borrow-safe type: bound by alias, see read-only borrow) |
| `StructDef`             | stmt | `Name`, `Fields []StructField`, `Exported` (top-level only, hoisted before execution)                |
| `StructField`           | -    | `Name`, `Type` (each field of a struct definition)                                                         |
| `EnumDef`               | stmt | `Name`, `Variants []EnumVariant`, `Exported` (top-level only, hoisted; a sum type)                   |
| `EnumVariant`           | -    | `Name`, `Fields []StructField` (payload-less when empty)                                            |
| `Block`                 | stmt | `Stmts []Stmt`, `NumSlots int` (hint used by `NewEnvironmentSized`)                                |
| `DefineStmt`            | stmt | `IsConst`, `Exported` (`export def const`), `VarName`, `VarType Type`, `InitExpr Expr` (nil = uninit), `Slot int` (-1 = unresolved), `Borrow` (an in-function `def` that may store by alias) |
| `AssignStmt`            | stmt | `VarName`, `Value Expr`, `Depth`, `Slot` (both -1 = unresolved)                                   |
| `IndexAssignStmt`       | stmt | `Target *IndexExpr`, `Value Expr` - `$xs[i][j] = ...` (chain may include `FieldAccessExpr` nodes)   |
| `FieldAssignStmt`       | stmt | `Target *FieldAccessExpr`, `Value Expr` - `$p.field = ...`                                         |
| `TryStmt`               | stmt | `Body *Block`, `CatchName`, `CatchBody *Block`, `CatchFile` / `CatchLine` / `CatchCol` (position of the catch binding), `CatchSlot` (slot for `CatchName` in the handler frame) - `try { ... } catch (NAME) { ... }` |
| `ThrowStmt`             | stmt | `Value Expr` - `throw EXPR;`                                                                       |
| `AppendStmt`            | stmt | `Target Expr` (the bare `VarExpr` or an index / field chain rooted on one), `Value Expr` - `$xs[] = item;`, `$s.items[] = item;` |
| `ReturnStmt`            | stmt | `Value Expr` (nil for bare `return;`)                                                                      |
| `BreakStmt`             | stmt | - `break;`                                                                                                 |
| `ContinueStmt`          | stmt | - `continue;`                                                                                              |
| `ExitStmt`              | stmt | `Code Expr` (nil for bare `exit;`)                                                                         |
| `RepeatStmt`            | stmt | `Body *Block`, `Cond Expr` - `repeat { ... } until (cond);`                                                |
| `DeferStmt`             | stmt | `Call Expr` (a `CallExpr` / `QualifiedCallExpr`), `OnError` (true for `errdefer`)                          |
| `IfStmt`                | stmt | `Cond`, `Then *Block`, `ElseIfs []Expr`, `ElseIfBodies []*Block`, `Else *Block`                            |
| `MatchStmt`             | stmt | `Subject Expr`, `Arms []MatchArm`, `Else *Block` (nil if absent), `EnumType *Type` (set when the arms are patterns over an imported module's enum, validated once modules load) - `match (EXPR) { when ... else ... }` |
| `MatchArm`              | node | `Values []Expr` (value arm, compared by `==`) OR `Variant`/`Bind`/`BindSlot` (enum-pattern arm, set by the resolver), `Body *Block`         |
| `WhileStmt`             | stmt | `Cond`, `Body *Block`                                                                                      |
| `ForStmt`               | stmt | `Init Stmt`, `Cond Expr`, `Step Stmt`, `Body *Block` (any may be nil), `HeaderSlots` (bindings in the header frame, to pre-size it) |
| `ForEachStmt`           | stmt | `VarName`, `Coll Expr`, `Body *Block`, `IterSlot` (slot for the iterator in each iteration frame)  |
| `ExprStmt`              | stmt | `Expr`                                                                                                     |
| `IntLit`                | expr | `Value int64`                                                                                              |
| `FloatLit`              | expr | `Value float64`                                                                                            |
| `StringLit`             | expr | `Value string`                                                                                             |
| `InterpStringExpr`      | expr | `Parts []InterpPart` (each a literal chunk `Lit` or a slot `Expr`) - `"total: {$n}"`                       |
| `BoolLit`               | expr | `Value bool`                                                                                               |
| `NullLit`               | expr | -                                                                                                          |
| `VarExpr`               | expr | `Name` (no `$`), `Depth`, `Slot` (both -1 = unresolved, use name lookup), `Move` (stored by move: the sole read in `$v = <literal embedding $v>`, or a last use), `MoveIfOwned` (a parameter in a returned literal, moved when the call bound it owned) - mutable-variable reference |
| `ConstRefExpr`          | expr | `Name`, `Depth`, `Slot` (-1 = unresolved) - bare-IDENT reference; interpreter expects it to resolve to a constant |
| `CallExpr`              | expr | `Callee`, `Args []Expr`, `Method *MethodDef` (pre-resolved pointer for hoisted user functions; nil for builtins and resolver-less paths), `MoveArg` (1 + index of an argument bound by move; 0 for none), `ArgSnap []bool` (arguments copied right after evaluation, never borrowed: they alias a global a later argument may mutate; nil for none) |
| `CallValueExpr`         | expr | `Callee Expr`, `Args []Expr` (a call through a function value: `$f(x)`; the callee evaluates to a `func` at run time), `ArgSnap []bool` (as on `CallExpr`) |
| `LenExpr`               | expr | `Operand Expr` - `len(EXPR)` language built-in                                                     |
| `SpawnExpr`             | expr | `Body []Stmt`, `NumSlots` (frame size), `Captured` (enclosing locals bound into slots at task start), `Captures *SpawnCaptures` (globals the body reads; set by the interpreter) - `spawn { ... }` |
| `PreEval`               | expr | `Value any` - runtime-only: a `defer` argument already evaluated at the defer site                 |
| `QualifiedCallExpr`     | expr | `Prefix`, `Callee`, `Args []Expr`, `Fn any` (pre-resolved `Builtin`, or the module function for a module call; nil for resolver-less paths), `OwnedResult` (the builtin's result is private, stored without a copy), `InPlaceArg` / `InPlaceGlobal` / `InPlace` (`$v = lib.f(..., $v, ...)` changes `$v` in place), `MoveArg` (as on `CallExpr`, module calls only), `ArgSnap []bool` (as on `CallExpr`) |
| `QualifiedConstRefExpr` | expr | `Prefix`, `Name`, `Const any` (pre-resolved `Value`; nil for resolver-less paths)                    |
| `BinaryExpr`            | expr | `Op BinaryOp`, `Left`, `Right`, `Folded Expr` (pre-computed fold result; nil for runtime-only exprs) |
| `UnaryExpr`             | expr | `Op UnaryOp` (`OpNeg`/`OpNot`/`OpBitNot`), `Operand`, `Folded Expr`                              |
| `ListLit`               | expr | `Elements []Expr` - `[1, 2, 3]`                                                                            |
| `MapLit`                | expr | `Keys []Expr`, `Values []Expr` (parallel) - `{"a": 1}`                                                     |
| `IndexExpr`             | expr | `Target Expr`, `Index Expr` - `$xs[i]`, chained                                                            |
| `RangeExpr`             | expr | `Lo Expr`, `Hi Expr` - half-open `lo..hi`; materialises `list of int` (or iterates lazily as a for-each source) |
| `SliceExpr`             | expr | `Target Expr`, `Lo Expr`, `Hi Expr` (either endpoint nil for an open end) - `$xs[a..b]`, `$xs[a..]`, `$xs[..b]`, `$xs[..]` |
| `StructLit`             | expr | `NS`, `Enum`, `Name`, `Bare`, `Fields []StructLitField` - `Point{...}` / `lib.Point{...}`, reused for enum construction `Shape.Circle{...}` (`NS`=enum) and cross-module `mod.Shape.Circle{...}` (`Enum` set); `Bare` marks a payload-less form |
| `StructLitField`        | -    | `Name`, `Expr` (one named field in a struct literal)                                                       |
| `FieldAccessExpr`       | expr | `Target Expr`, `Field` - `$p.field`, chainable with `IndexExpr`                                    |

Every node embeds a `pos` for error reporting and exposes it via
`Node.Pos()` (line/col) and `Node.Filename()` (file path). The file is
populated from the originating token so cross-file diagnostics work.

### Node ranges

`Node.Start()` and `Node.End()` delimit a node's source text, the half-open
range `[Start, End)`, in the units of `Pos` (1-based lines, columns in
runes). `pos` stores the range as four `int32`s, two ints' worth per node.

| Node | `Start` | `End` (just past) | `Pos` |
| ---- | ------- | ----------------- | ----- |
| statement | first token | its `;`, or the `}` of its last block | first token |
| `Block`, `MethodDef`, `MatchArm` | `{` / `func` / `when` | closing `}` | same as `Start` |
| exported declaration | `export` | its `;` or `}` | `func` / `def` |
| `BinaryExpr`, `RangeExpr` | left operand's `Start` | right operand's `End` | left operand's `Pos` |
| `IndexExpr`, `SliceExpr`, `FieldAccessExpr`, `CallValueExpr` | target's `Start` | `]`, field name, `)` | the `[`, `.` or `(` |
| parenthesized expression | `(` | `)` | unchanged (parentheses are not a node) |
| most negative int literal | `-` | last digit | first digit |
| `Program` | 1:1 | end of input | 1:1 |
| `PreEval` (runtime only) | `Pos` | `Pos` (empty) | where it was made |

The parser sets an end where a node is complete, from the end of the last
token consumed (`close` in `recover.go`): on return from `parseStatement`,
`parseBlock`, each top-level declaration and `parseExpr`, at each step of the
postfix loop and each operator step. `close` fills only an unset end, so the
innermost completion point wins. A folded literal copies the folded node's
`pos`, range included. Tokens carry their own end (`Token.EndLine` /
`EndCol`, see [Lexer > Position tracking](lexer.md#position-tracking)).

### Error recovery

`Parse` and `ParseTokens` stop at the first error. `ParseAll(source)` and
`ParseAllTokens(toks, lexErrs...)` record each error and resynchronise; `jennifer
lint` uses them. The program they return holds everything that parsed, and
their first error is the one `Parse` returns, with the same text.

| Situation | Recovery |
| --------- | -------- |
| lex error | `lexer.TokenizeRecover` drops the rest of the line the token started on and lexes on; an unterminated string or comment ends at its line end |
| error in a statement | the statement is dropped; skip to the next `;`, or to the `}` that closes the block, at brace depth 0 (seeded with the braces the statement left open; parentheses and brackets hold no statements and do not count, so `f(a b;` ends at its `;`) |
| error in a top-level declaration | the declaration is dropped; skip as above, or to the next `func`, `def`, `use`, `import`, `include` or `export` at depth 0 |
| `}` closing back to depth 0 | stop after it when a `;` (consumed) or a statement start follows: the end of an `if`, `while`, `match` |
| statement keyword first on its line | stop before it |
| error at a line's first token, the statement's brackets all closed | stop at once: the usual missing `;` keeps the next statement |
| `func`, `export`, `use` or `import` at a statement start in a block | the error `Parse` reports there; the block and every enclosing one end, the top level takes the declaration |
| end of input inside a block | one error; the blocks end with what they hold and the function is kept |
| error at the position of the one before | dropped (a cascade) |
| more than 100 errors | one `too many errors`, then the parse stops |

Every resync consumes at least one token, so recovery always ends.
`TestParseAllCorpusMutations` breaks workspace sources (`testdata/corpus`)
by truncation and by deleting a token; `FuzzParseAll` checks that `ParseAll`
never panics and agrees with `Parse`.

`Sprint(node)` produces a stable textual representation used by tests.

### Scope analysis

`internal/parser/resolver.go` is a post-parse pass that walks the AST
and fills in the slot fields (`Depth`, `Slot`, `NumSlots`,
`Program.NumGlobals`, `Block.NumSlots`, etc.). It also reports two
classes of error as positioned diagnostics before execution, instead of
at first execution:

- **Undefined variables** - `Resolve` walks its own scope stack in
  parallel with the AST and reports any `VarExpr` / `AssignStmt`
  whose name isn't in scope.
- **Shadowing** - a `def` (variable or constant), a `for` variable, a
  `catch` or `match` binding whose name is already visible in an
  enclosing scope (the rule the runtime's name-based `Define` enforces,
  caught earlier). A function parameter may have a global's name; inside
  the function the name is the parameter (innermost wins).

The resolver is idempotent: running twice on the same AST produces
the same annotations. `Interpreter.Run` calls it before processing
imports; `EvalInteractive` (REPL) does not (each REPL turn lacks the
accumulated global context that would let resolution succeed). The
runtime handles the resolver-less path by leaving all slot fields at
the `-1` sentinel and using name-based Environment methods.

**Scope-frame model.** The resolver tracks scopes as a stack. Each
frame carries a name -> slot map and a `count` allocator. A frame is
`isRoot=true` at the boundaries where the runtime chain jumps
directly to globals (the globals frame itself, and a function's
callFrame). Reference lookup walks innermost-out, respects those
root boundaries, and terminates at globals.

Two scope-shape carve-outs where the resolver deviates from "one AST
scope = one runtime frame" to stay aligned with the interpreter (a `try`
body and its `catch` handler each get their own frame, the handler with
the caught value in slot 0):

- **For-header init** lands in `forEnv` (a frame the resolver pushes
  for the header), body lands in a nested body-frame (pushed by
  `resolveBlock`).
- **Spawn body** gets its own frame (sized by `SpawnExpr.NumSlots`) for its
  own bindings. A captured enclosing local also takes a slot there, listed
  in `SpawnExpr.Captured` and bound from the snapshot when the task starts;
  a captured global stays name-based. A `return` in the body ends the task,
  not the enclosing function.

**Function-call pre-resolution.** The resolver also pre-fills
`CallExpr.Method` whenever the callee names a hoisted top-level user
function. The interpreter's `evalCall` consults the pointer first and
skips the `i.methods` hash lookup on every recursive call. Builtins
keep `Method = nil` because the namespaced / global registries need
the runtime `use`-activation check.

**Namespaced-call pre-resolution.** For
`QualifiedCallExpr.Fn` and `QualifiedConstRefExpr.Const` the pre-fill
happens on the interpreter side, not in the parser resolver, because
the namespace / import tables don't exist until `processImports` has
run. `Interpreter.resolveQualifiedRefs` is a second pass invoked from
`Interpreter.Run` after `processImports` and `loadModuleImports` that walks
the same AST and stamps the exact `Builtin` / `Value` a call would otherwise
look up - module-alias references included (`m.CONST` caches its value,
`m.fn(...)` its resolved module function).

**Constant folding.** `internal/parser/fold.go` runs from
inside `Resolve` as a post-step on `BinaryExpr` / `UnaryExpr`. When
both operands are literal (checked transitively through their own
`Folded` fields via `asLit`), the operator is applied at parse time
and the result stamped on `Folded` as a fresh literal node. Chains
collapse in a single pass - `((1+2)*3)+4` folds to `IntLit(11)`.
Operations that would error at runtime (division by zero, negative
shift count, unknown op) leave `Folded` nil so the runtime hits the
error at its actual source position.

See [interpreter.md > Environment](interpreter.md#environment) for
the runtime side.
