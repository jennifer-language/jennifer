# File map

Where each piece of the codebase lives, grouped by area. The pipeline (lexer ->
preproc -> parser -> resolver -> interpreter, which calls the libraries) is
described in [index.md](index.md#pipeline); this page is the file-level index.

## CLI (`cmd/jennifer/`)

| File | Description |
| ---- | ----------- |
| `main.go` | CLI + source-context error formatting; argv forwarding to the user program. |
| `repl.go` | Interactive REPL loop (TTY + bufio fallback). |
| `repl_input.go` | The REPL's pending submission: whether it is complete, judged line by line, and its size cap. |
| `lineedit.go` | Raw-mode line editor (cursor keys, word ops). |
| `history.go` | In-memory REPL history ring buffer. |
| `dump.go` | `tokens` and `ast` subcommands. |
| `astjson.go` | Hand-rolled AST -> JSON emitter. |
| `fmt.go` | Token-level source formatter; comment + blank-line preservation. |
| `lint.go` | `lint` subcommand: pipeline + config + suppression + JSON / human / GitHub rendering. |
| `fix.go` | `fix` subcommand: per-file analysis (overlay splice, an included file's inherited names), floor gating and raise, diff or `-w` then `fmt`, Markdown block and docblock example review. |
| `lsp.go` | `lsp` subcommand: JSON-RPC framing over stdio, the request loop, open documents, UTF-16 / UTF-8 position conversion. |
| `lsp_analysis.go` | A document's analysis per change (`lintText`, the fallback parse when an include is missing), diagnostics, other files' text for navigation. |
| `lsp_features.go` | Formatting, document symbols, semantic tokens, code actions (`jennifer fix`). |
| `lsp_nav.go` | The name under the cursor; hover, definition, references, rename, signature help. |
| `lsp_typeuse.go` | Which names of a file are types, variants or values, for a name that is more than one. |
| `lsp_complete.go` | Completion: variables in scope, library / module / enum members, struct fields, names and keywords. |
| `lsp_tinygo.go` | `lsp` in the TinyGo builds: a pointer to the default binary. |
| `doc.go` | `doc --json` subcommand: the library side of the symbol index (builtins with `libsig` signatures and summaries, constants, structs, the L301 / L302 and `jennifer fix` tables). |
| `profile.go` | `profile` subcommand: table / pprof / trace output. |
| `debug.go` | `debug` subcommand: the terminal debugger's commands, `/dev/tty` or `--commands FILE` input, the stop display. |
| `dap.go` | `debug --dap`: the Debug Adapter Protocol server (framing, requests, variable references, breakpoint conditions and logpoints, exception filters); `dap_stdio_unix.go` / `dap_stdio_other.go` wire it to stdio, `dap_tinygo.go` stubs it in `jennifer-tiny-dev`. |
| `profile_signal_unix.go` / `profile_signal_other.go` | Signals under `profile` (Unix): SIGINT / SIGTERM stop the program at its next loop checkpoint and write the report (as it stands after a grace period if no checkpoint comes); SIGUSR1 prints the diagnostics dump and, with `--out`, writes a snapshot to `FILE.<n>`. No-op elsewhere. |
| `test.go` | `test` subcommand: `test*` discovery, `setUp` / `tearDown`, `--isolated` subprocess mode, text / TAP / JUnit reports. |
| `coverage.go` | `test --coverage`: the executable-statement walk (coverage denominator) and the text / JSON coverage report. |
| `serve.go` | `serve` subcommand: run a program, `--watch` re-runs it in a child process on any change to the entry file. |
| `serve_linux.go` / `serve_nolinux.go` | `serve --watch`: the child gets SIGTERM when the watcher dies (Linux `Pdeathsig`); no-op elsewhere. |
| `stdout.go` | The tool subcommands' stdout writer: keeps the first write error so a full disk or closed pipe exits non-zero. |
| `fmt_links_unix.go` / `fmt_links_other.go` | `hardLinks`: a file's link count, so `fmt -w` refuses a hard-linked file; `copyOwner`: the owner and group the rewritten file keeps. |
| `fmt_xattr_linux.go` / `fmt_xattr_other.go` | `copyXattrs`: the ACL, `user.` attributes and SELinux label the rewritten file keeps (Linux); no-op elsewhere. |
| `repl_signal_unix.go` / `repl_signal_other.go` | REPL SIGINT / SIGTERM / SIGHUP: Ctrl-C stops a running submission at its next checkpoint; under `debug`, Ctrl-C pauses the program; no-op elsewhere. |
| `highlight.go` | ANSI token colouring of the REPL input line (categories mirror the `editors/` definitions). |
| `diag_unix.go` / `diag_other.go` | `kill -USR1` interpreter diagnostics dump (Unix); no-op elsewhere. |
| `termrestore_unix.go` / `termrestore_other.go` | Restore a raw-mode terminal, and end a running `test --isolated` subprocess, on a terminating signal (Unix); no-op elsewhere. |
| `memlimit_std.go` / `memlimit_tinygo.go` | At startup, the Go soft memory limit: 90% of the machine or cgroup limit (`internal/memlimit`), unless `GOMEMLIMIT` is set; nothing on TinyGo. |
| `devtools_tinygo.go`, `serve_tinygo.go`, `spawn_std.go`, `spawn_tinygo.go` | TinyGo build: run-only stubs for `tokens` / `ast` / `fmt` / `lint` / `fix` / `doc` / `profile` / `debug` / `test` (`tinygo && !tinygo_devtools`; the `tinygo_devtools` tag compiles the real ones into `jennifer-tiny-dev`), the `serve` stub (`tinygo`, no network stack), `canSpawnSelf` (`test --isolated` needs `os/exec`) and `signalIgnored` (TinyGo cannot tell). |

### CLI tests

| File | Description |
| ---- | ----------- |
| `examples_test.go` | Golden-file integration test over top-level `examples/*.j` (skips files without an `expected/`). |
| `module_overlay_test.go` | Runs every `modules/*_test.j` overlay under `jennifer test`. |
| `repl_test.go` | REPL input unit tests: when a submission is complete, long and oversized input. |
| `lineedit_test.go` | Line-editor state-machine tests. |
| `dump_test.go` | AST-JSON validity and token-name tests. |
| `fmt_test.go` | Formatter idempotence + behaviour + comment-preservation tests. |
| `copyfree_test.go` | Bytes allocated per call for the value-semantics patterns the benchmark's v3 / v4 rows timed (an owned update, a borrowed read, a module call, ...): a copy of their large value fails it (M32.24). |
| `cross_file_error_test.go` | Cross-file error reporting tests. |
| `highlight_test.go` | REPL input-line colouring tests (text preserved byte for byte, categories, lex-error fallback). |
| `smtp_send_test.go` / `pop_recv_test.go` / `imap_recv_test.go` / `mail_xoauth2_test.go` | Mail-module integration tests: `smtp` / `pop` / `imap` / XOAUTH2 against in-process fake servers. |
| `redis_test.go` / `resque_test.go` | `redis` / `resque` integration tests against an in-process RESP server. |
| `memcache_test.go` / `session_test.go` / `ratelimit_test.go` | `memcache` and its reference modules against an in-process memcached fake. |
| `http_test.go` / `rest_test.go` / `oauth_test.go` | `http` client + `rest` / `oauth` against an in-process `net/http` server. |
| `fix_test.go`, `testdata/fix/` | `jennifer fix`: the corpus (the academy talks' real callers and one call of every rule, each with its `.want` rewrite; `-update-fix` rewrites them), listed sites, floors, strings, aliases, includes and overlays, snippet review. |
| `doc_test.go` | `jennifer doc --json` covers every installed builtin, constant and struct; the symbol index (`scripts/gen-symbols.j`) covers every builtin and every exported module symbol (found with the Go parser); `scripts/gen-api-site.j` refuses another format. |
| other `*_test.go` | Further per-module integration tests (`web_test.go`, `mqtt_test.go`, `ldap_test.go`, ...) and CLI / interpreter-boundary tests (`lint_test.go`, `coverage_test.go`, `vendor_test.go`, `concurrent_dispatch_test.go`, `reentry_depth_test.go`, `funcvalue_home_test.go`, ...). |

## Lexer, preprocessor, module resolution (`internal/`)

| File | Description |
| ---- | ----------- |
| `lexer/token.go` | Token type definitions (incl. trivia tokens). |
| `lexer/lexer.go` | Scanner with optional file tagging; nested block comments; token end positions; `TokenizeRecover`. |
| `lexer/lexer_test.go` | Lexer tests. |
| `preproc/preproc.go` | File-import preprocessor; trivia stripping. |
| `preproc/preproc_test.go` | Preprocessor tests. |
| `module/resolve.go` | Module path classification + resolution. |
| `module/sysmoddir.go` | System module dir: CLI / env / build (`<PREFIX>/share/jennifer/modules`) precedence + validation. |
| `module/resolve_test.go` / `module/sysmoddir_test.go` | Resolver + sysmoddir tests. |
| `reqcheck/reqcheck.go` | Requirement-header (`# pragma-jennifer-*:`) validation, shared by every first read of a source file. |
| `capabilities/capabilities.go`, `capabilities/capabilities_std.go`, `capabilities/capabilities_tiny.go` | The build's host-capability set (`exec` / `net` / `sql` standard, empty tiny), behind the capability header check and `meta.CAPABILITIES`. |

## Parser (`internal/parser/`)

| File | Description |
| ---- | ----------- |
| `ast.go` | AST node types + `Sprint` (incl. namespaced struct types). |
| `parser.go` | Recursive-descent parser; namespaced struct literals; `ParseAll` / `ParseAllTokens`. |
| `recover.go` | Node ranges (setting a node's end where it is complete) and error recovery (resync after an error, back to a declaration line a broken one ran into, the error cap). |
| `inspect.go` | `Inspect`: a pre-order walk over every node, a program's declarations in source order (the language server). |
| `resolver.go` | Parse-time scope / slot resolution; undefined-variable + shadowing errors; enum `match` patterns + exhaustiveness; borrowable-parameter / local and move-on-last-use marking. |
| `fold.go` | Parse-time constant folding of literal-only subtrees. |
| `ownership.go` | Ownership analysis run from `Resolve`: which functions return solely owned values (`ReturnsOwned`) and which `$v = f($v, ...)` and `return f($v, ...)` calls move their argument (`MoveArg`). |
| `generic.go` | Generic functions (M33.1): type parameters and type arguments, and `Instance`, which copies a function with its type parameters replaced and keeps the copy per binding. |
| `genericcheck.go` | `CheckGenerics`: the load check of generic bodies and calls, shared by the interpreter and lint L126. |
| `nameset.go` | `NameTable` / `NameSet`: bitsets of variable names, the per-function sets of the call-graph analyses (`topmove.go`, `interpreter/globalsafe.go`). |
| `parser_test.go` / `fold_test.go` / `ownership_test.go` / `borrow_test.go` | Parser, constant-folding (incl. "runtime error stays runtime"), ownership, and borrow-analysis tests. |
| `ranges_test.go` / `recover_test.go` | Node-range table over every node kind and range invariants; recovery cases, a corpus of workspace sources broken by truncation and token deletion (`testdata/corpus`), `FuzzParseAll`. |

## Type descriptors (`internal/types/`)

| File | Description |
| ---- | ----------- |
| `types.go` | `Type`, `TypeKind`, `FuncSig`, `Field` and the constructors (`PrimitiveType`, `ListType`, `MapType`, ...): the static types, below the parser and the runtime (M32.3). The parser keeps the names as aliases. |
| `arity.go` | How many arguments a function or signature takes, the type of each, and whether a function fits a signature. |
| `generic.go` | Type parameters: constraints, `Binding`, inference from a type and substitution (M33.1). |

## Runtime (`internal/runtime/`)

The value layer below the evaluator (M30.24). The libraries import it, not the
interpreter.

| File | Description |
| ---- | ----------- |
| `value.go` | `Value` tagged union, constructors, equality, deep copy, display, `TaskState`, `ChannelState` (incl. struct + namespaced-struct + `KindObject` tags; an object's payload is an `ObjectBox`: a wrapped `Value` tree or a library-native `NativeObject`). |
| `value_layout.go` | The 48-byte `Value` layout (M29.11): the payload accessors and setters, the interned `Identity`, `mapDesc`. |
| `mapindex.go` | `MapIndex`, a map's key index (M32.1): a Go map per key kind (strings, ints, the rest), so a lookup or insert allocates nothing; `MapKeyEncode` in `value.go` gives the key. |
| `errors.go` | `RuntimeError`, `ErrorSignal`, `ExitSignal`, `RaiseError`, `KindedError`, `ClassifyError`, the canonical `Error` struct. |
| `ctx.go` | `Builtin`, `BuiltinCtx` and the two interfaces the evaluator implements: `Host` (the callbacks) and `Registry` (what a library's `Install` registers on). |
| `budget.go` | `AllocBudget`, the per-task allocation counter and its `"limit"` error. |
| `nesting.go` | `NestHeight`: a value's nesting height, for the value nesting cap; `NativeNester`, an opaque payload holding program values (`heap.Heap`) that reports its own. |
| `waitset.go` | Register-then-poll wait set behind `task.waitAny` / `waitAnyTimeout` / `channel.select` (no `reflect.Select`). |
| `strtail.go` | `AppendStr`: a string append that writes into the spare room of the left operand's buffer when it can claim it. |
| `runecursor.go` | The rune cursor (M29.13): a table of 16 sets keyed by a string's data pointer and length, so rune-position slices and `indexOf` resume their walk. |
| `cursorpin_std.go` / `cursorpin_tiny.go` | How long the cursor table may keep a long string alive: until the next garbage collection (`!tinygo`), or in one shared set (`tinygo`). |
| `doc.go` | Package overview. |

## Interpreter (`internal/interpreter/`)

| File | Description |
| ---- | ----------- |
| `environment.go` | Scoped symbol table (name map + slot slice). |
| `interpreter.go` | Tree-walking evaluator; namespaced-struct + object registration and resolution. |
| `module.go` | Module loading: the run-scoped module registry, sub-interpreters, export checks, module struct identity. |
| `host.go` | The evaluator's `runtime.Host` (the callbacks a builtin makes through `BuiltinCtx`: `Invoke`, `CallByName`, `CallHost`, plugin loading, the allocation budget) and `runtime.Registry`. |
| `plugin.go` | The `plugin` library's loader errors: a run-time `loadModule` failure reported as kind `"plugin"` (the lookups are in `host.go`). |
| `globalsafe.go` | `GlobalSafe` escape analysis that widens read-only-parameter borrow to functions proven to mutate no global. |
| `spawncapture.go` | Spawn-capture analysis: the globals each `spawn` body reads, so the snapshot copies only those. |
| `argsnap.go` | Argument snapshots: marks call arguments that alias a global a later argument may mutate, so they are copied (never borrowed). |
| `intfast.go` | In-place int / bool fast path for operands, conditions and assignments; falls back to the general evaluator on anything it does not handle exactly. |
| `structlit_check.go` | `checkStructLits`: load-time field-set check of every struct / enum-variant literal (a field with a default may be left out). |
| `closure.go` | Func literals (M32.4): `evalFuncLit` (the captured copies), the `closure` value, `bindCaptured` (binds them into a call frame). |
| `optional.go` | An optional last parameter (M32.13): `checkOptionalParams` (a struct type, at load), `omittedArg` / `withOmitted` (the struct made without fields for a left-out argument). |
| `variadic.go` | A variadic last parameter (M33.2): `bindRest` / `collectArgs` build the list of a call's remaining arguments, `collectValues` the one of a call that arrives as an argument slice (a callback, `meta.call`). |
| `generics.go` | Calls of generic functions (M33.1): evaluates the arguments, binds the type parameters and picks the instance to run, or the one an earlier call with arguments of the same recorded types took. |
| `nullfunc.go` | An optional callback (M32.35): `nullToFunc` turns a null bound to a func type into the null func; `funcExprName` names a callee for the null-call error. |
| `fielddefault.go` | Struct field defaults (M32.12): `checkFieldDefaults` (constant forms, at load), `fieldDefault` (evaluated once in the declaring module, memoised on the field), `libraryDefault` (a Go library's `types.Field.Default`). |
| `nesting.go` | Value-nesting cap (M28.37): list / map / struct / enum literals and index / field / append writes check that the value they build stays within `limits.MaxNestingDepth` levels (`runtime.NestHeight`, cached in `Value.Nest`) and raise a catchable `"limit"` error. |
| `stackguard_std.go` / `stackguard_tiny.go` | `stackTooDeep`: on `jennifer-tiny`, a call chain past 3 MB of the fixed 4 MB stack raises the call-depth `"limit"` error (M28.72); no-op on the default binary, which relies on `MaxCallDepth`. |
| `profiling.go` | The optional `Profiler` interface and `eagerCopy` hook. |
| `debug.go` | The `jennifer debug` engine: `Debugger` (breakpoints, catch, steps, task turns), the per-chain statement stack behind `execStmt`'s debugger check, `Stop` (frames, locals, side-effect-free `print`). |
| `hostgate.go` | Re-entry into the entry program (the host) from a module (`meta.callMain`, a host func value): which globals the call sees, and the read-only host gate for tasks spawned inside a module. |
| `diag_runtime_std.go` / `diag_runtime_tiny.go` | Runtime snapshot (goroutines, memory) for the `kill -USR1` diagnostics dump. |
| `allocbudget.go` | The opt-in per-task allocation budget (M29.3), evaluator side: the budget on the goroutine's `CallChain`, the full size of an eager copy and the bounded estimate of a builtin result (the counter is `runtime.AllocBudget`). |
| `interpreter_test.go` | End-to-end interpreter tests. |
| `ownership_test.go` | Value semantics on every path of the owned-result and moved-argument copy elisions, across a module boundary too. |
| `interactive_test.go` | REPL `EvalInteractive` tests. |
| `namespace_test.go` | Namespaced builtins + constants tests. |
| `namespaced_struct_test.go` | Namespaced struct tests (synthetic `widgets` lib). |
| `structs_test.go` | User-defined struct tests. |
| `trycatch_test.go` | `try` / `catch` / `throw` tests. |
| `spawn_test.go` | `spawn` / `task of T` runtime + registry tests. |
| `control_flow_test.go` | `break` / `continue` / `repeat` / `exit` tests. |
| `collections_test.go` | Lists, maps, iteration tests. |
| `compound_test.go` | Nested list-of-list / map-of-list / chained-index tests. |
| `bytes_test.go` | Bytes type + non-decimal literals + bit-op tests. |
| `callbyname_test.go` | `CallByName` / `CallByNameWith` dispatch + `RaiseError` classification tests. |
| `value_alias_test.go` | Value-semantics alias-stress tests (eager deep copies; no two live bindings share a compound backing). |
| `collection_typing_test.go` | Generic collection validated entry-by-entry against the declared element type at def-init + assign. |
| other `*_test.go` | Further tests by area: enums, `defer`, function values, modules (`module_*_test.go`), borrow / move / copy elision, call depth and value nesting (`call_depth_test.go`, `nesting_test.go`), concurrency and race checks, profiler hooks. |

## Standard libraries (`internal/lib/`)

| File | Description |
| ---- | ----------- |
| `io/iolib.go`, `io/format.go`, `io/input.go` | `io`: entrypoint; `printf` / `eprintf` / `sprintf` + verb-modifier mini-language; `readLine` / `readLines` / `readBytes` / `readChars` / `eof`. |
| `convert/convert.go` | `convert`: `toInt` / `toFloat` / `toString` / `toBool` / `typeOf` / `objectType` + codepoint bridges (`toCodepoint` / `fromCodepoint`). |
| `math/mathlib.go`, `math/elementary.go`, `math/special.go`, `math/loader.go` | `math`: `abs` / `min` / `max` / `sqrt` / `pow` / `floor` / `ceil` / `round` / `rand*`; `PI` / `E`; elementary and special functions; Loader's `Stirlerr` / `Bd0` terms for the large-parameter densities in `stats`. |
| `stats/statslib.go`, `stats/distributions.go`, `stats/inference.go` | `stats`: descriptive statistics over `list of int` / `list of float`, distributions, inference. |
| `linalg/linalglib.go` | `linalg`: vectors (`list of float`) and matrices (`list of list of float`). |
| `ml/mllib.go` (+ `classify.go`, `cluster.go`, `decomp.go`, `introspect.go`, `metrics.go`, `preprocess.go`, `regression.go`, `tree.go`) | `ml`: machine-learning primitives. |
| `binary/binarylib.go`, `binary/numbers.go` | `binary`: bulk `bytes` operations (`make` / `concat` / `indexOf` / `split` / `join` / ...) and `bitAnd` / `bitOr` / `bitXor` / `bitNot` / `reverseBits`; fixed-width integer and IEEE 754 float readers at an offset in either byte order (`readInt` / `readUint` / `readFloat`, strided `readInts` / `readFloats`). |
| `path/pathlib.go` | `path`: OS-aware path manipulation over `path/filepath` (no disk I/O). |
| `strings/stringslib.go` | `strings`: case and folding, predicates, search, trimming, `replace` / `replicate`, `split` / `chars` / `join`. |
| `lists/listslib.go` | `lists`: `push` / `first` / `last` / `reverse` / `sort` / `sortWith` / `contains` / `indexOf` / `mismatch` / `concat` / `replicate` / `shuffle` / `range`, plus the higher-order `map` / `filter` / `reduce` / `find` / `any` / `all` / `sortBy`. |
| `heap/heaplib.go` | `heap`: a persistent leftist heap as an opaque, immutable `heap.Heap` value (`new` / `newWith` / `push` / `peek` / `pop` / `size`), keys from a key function, ties by push sequence. |
| `maps/mapslib.go` | `maps`: `keys` / `values` / `has` / `delete` / `merge` / `without`. |
| `os/oslib.go`, `os/exec.go`, `os/signal_unix.go`, `os/signal_other.go`, `os/isterminal_std.go`, `os/isterminal_tinygo.go` | `os`: `PLATFORM` / `ARCH` / `EOL` / `DIRSEP` / `PATHSEP` / `ARGS` + `argsBytes` / `getEnv` / `getEnvBytes` / `isTerminal`; external-program execution (`run` / `runBytes` / `spawn` / `wait` / `waitBytes` / `poll` / `kill` / `release`; a child's stdin and stdout as a `net.Conn` through `netlib.ChildConn`); `catchSignal` / `gotSignal` (Unix); `isTerminal` per build. |
| `meta/metalib.go` | `meta`: `VERSION` / `BUILD` / `SYSMODDIR` / `CAPABILITIES` (interpreter self-identity) + `hasCapability` / `call` / `defined` / `callMain` / `definedMain`. |
| `time/timelib.go`, `time/zone.go`, `time/named.go`, `time/format.go` | `time`: `Time` / `Duration`, Unix + calendar + arithmetic; fixed-offset `Zone`, `UTC` / `local` / `inZone`; IANA names (`named.go`: `inZone` by name, `parseIn` with the RFC 5545 gap / overlap rule, `hasZone`, the embedded `time/tzdata`); strftime `format` / `parse` + ISO round-trip. |
| `hash/hashlib.go` | `hash`: MD5 / SHA-1 / SHA-2 / SHA-3 / BLAKE2 one-shot `compute`, `hmac`, constant-time `equal`, + streaming via a codec table. |
| `crc/crclib.go` | `crc`: CRC-32 / CRC-64 (big-endian) one-shot + streaming. |
| `decimal/decimallib.go`, `decimal/arith.go` | `decimal`: exact base-10 arithmetic over an opaque `decimal.Decimal` (a `math/big` coefficient and a scale) - parse / display, exact add / sub / mul / pow, exact-or-scaled division, seven rounding modes, a 1,000,000-digit result cap (100,000 on tiny, `decimal/maxdigits_*.go`). |
| `compress/compresslib.go` | `compress`: `pack` / `unpack` (gzip / zlib / deflate) + streaming (`compress.Stream`); optional level. |
| `compress/lzw.go`, `compress/ccitt.go`, `compress/runs.go` | The formats of PDF and TIFF: LZW both ways; CCITT Group 4 and byte runs (PackBits, RunLengthDecode) for `unpack` only. |
| `images/imageslib.go`, `images/convert.go`, `images/resample.go` | `images`: an opaque `images.Image` over a Go `*image.NRGBA` - PNG / JPEG / GIF codecs (header-checked pixel cap), crop / resize (separable premultiplied resampler, nearest / bilinear / Catmull-Rom) / fit / rotate / flip, grayscale / threshold / Floyd-Steinberg dither, alpha compositing. |
| `asn1/asn1lib.go`, `asn1/asn1codec.go` | `asn1`: BER decode / DER encode over an opaque `asn1.Value`, typed constructors + accessors. |
| `cbor/cborlib.go`, `cbor/codec.go` | `cbor`: CBOR (RFC 8949) decode into a `doctree` tree (integer map keys, tags 0 / 1 as datetimes) and core deterministic encode. |
| `msgpack/msgpacklib.go`, `msgpack/codec.go` | `msgpack`: MessagePack decode into a `doctree` tree (integer map keys, the timestamp extension) and smallest-format encode. |
| `protobuf/protobuflib.go`, `protobuf/wire.go` | `protobuf`: Protocol Buffers wire format by field number (`protobuf.Field` list), typed readers / makers, varint and length-delimited framing; encoding through `internal/protowire`. |
| `archive/archivelib.go` | `archive`: tar / zip / tar.gz `pack` / `unpack` over `bytes` (`archive.Entry`); no `fs` dependency. |
| `encoding/encodinglib.go`, `encoding/form.go`, `encoding/codecs.go`, `encoding/utfcodecs.go`, `encoding/codecs_gen.go`, `encoding/gen_codecs.go` | `encoding`: introspection + `toText` / `fromText` + `encode` / `decode`; `form.go` the bounded request parsers `parseForm` / `parseCookies` / `parseMultipart`; strict UTF-8 / UTF-16 / UTF-32 codecs (both byte orders, BOM handling per RFC 2781) in `utfcodecs.go`; hand-written `ascii` / `ebcdic` + generated ISO-8859-N / Windows-125N tables (`codecs_gen.go` is generated, do not edit; `gen_codecs.go` is the `go:build ignore` codegen). |
| `doctree/node.go`, `doctree/edit.go`, `doctree/build.go`, `doctree/lib.go`, `doctree/format.go`, `doctree/diag.go` | The compact document tree shared by `json` / `toml` / `yaml` / `cbor` / `msgpack` (integer map keys for the last two; `diag.go` is their diagnostic-notation display): a 40-byte `Node` per value (map members in document order, a sorted key index above 8 members), about 8x smaller than the same document as `Value`s; JSON Pointer addressing and the copy-the-spine write verbs (`edit.go`); a `Builder` that grows containers in place for TOML's reopened tables, then seals them (`build.go`); and `Lib`, which registers the opaque `NAME.Value` type (a `NativeObject` payload) and the shared accessor + write builtins, with per-library options for `isNull` and date-times (`lib.go`); `FormatFloat`, the float spelling the `toml` / `yaml` encoders share (`format.go`). |
| `json/jsonlib.go`, `json/jsondecode.go`, `json/jsonnode.go`, `json/jsonmerge.go` | `json`: RFC 8259 `encode` / `encodePretty` + `Value` emitter; recursive-descent decoder into a `doctree` tree (unescaped strings sliced from the input), positioned errors; RFC 7386 `mergePatch`. |
| `task/tasklib.go` | `task`: `wait` / `poll` / `discard` / `waitAll` / `waitAny`, `cancel` / `cancelled`, `waitTimeout` / `waitAnyTimeout` / `waitAllTimeout` over `task of T` handles. |
| `channel/channellib.go` | `channel`: `make` / `send` / `recv` / `recvTimeout` / `close` / `select` / `selectTimeout` / `len` / `capacity` over `channel of T`. |
| `plugin/pluginlib.go` | `plugin`: load a `.j` module from a path computed at run time (`plugin.Module{name, path}`), reach its exports by name. |
| `kv/kvlib.go` | `kv`: in-process key/value store with per-key TTL; a run-scoped registry on the host interpreter. |
| `fs/fslib.go`, `fs/handles.go`, `fs/temp.go`, `fs/watch.go`, `fs/mkfifo*.go`, `fs/readsecret*.go` | `fs`: one-shot read / write / append + metadata + dir ops; `mkfifo` (unix split); buffered `fs.File` handles; `makeTempFile` / `makeTempDir`; the polling `fs.Watcher`; `readSecretBytes` / `readSecretString` (size-capped, refuse a file others could read or replace unless on a read-only mount; refused outright on non-Unix). |
| `net/netlib.go`, `net/netlib_std.go`, `net/netlib_tinygo.go` (+ `netlib_broadcast_*.go`, `netlib_binddevice_*.go`, `netlib_errno_*.go`) | `net`: shared install / dispatch; `!tinygo` full TCP / TLS / UDP / DNS; `tinygo` friendly-error stubs; per-OS `setBroadcast` / `bindToDevice`; socket errno (Winsock codes on Windows) -> `NetError.reason`. |
| `regex/regexlib.go` | `regex`: `matches` / `find` / `findAll` / `replace` / `split` / `escape` + `regex.Match` + 128-entry LRU pattern cache. |
| `testing/testinglib.go`, `testing/assertions.go` | `testing`: `run` / `runArgs` / `results` / `reset` / `report` (text / TAP / JUnit) + exit interception; the seven `assert*` builtins. |
| `uuid/uuidlib.go` | `uuid`: `v4` / `v7` + `parse` / `isValid` / `version` + `NIL` (RFC 9562). |
| `crypto/cryptolib.go` | `crypto`: registration, crypto-grade random (`randBytes` / `randInt`), the HKDF / PBKDF2 cores behind `deriveKey`. |
| `crypto/cryptolib_kdf.go` | `crypto.deriveKey(algo, secret, salt, length, crypto.KdfParams)`: one entry for every key derivation (`hkdf-*`, `pbkdf2-*`, Argon2id, scrypt), no defaults; each algorithm's required / optional `KdfParams` fields are checked, unused ones must stay zero. |
| `crypto/cryptolib_ops.go` | `crypto` operations, the algorithm first: `encrypt` / `decrypt` (AES-GCM), `blockEncrypt` / `blockDecrypt` (AES block modes), `sign` / `verify`, `keypair` / `publicKey`, `agree`, `encapsulate` / `decapsulate`, `wrap` / `unwrap`; AES, Ed25519 and X25519 here, the rest dispatched to the build-split files below. |
| `crypto/cryptolib_asym_std.go`, `crypto/cryptolib_asym_tiny.go` | `crypto` RSA / ECDSA signatures and RSA-OAEP over PEM keys, PEM key parsing, public-key PEM: `!tinygo` real over `crypto/rsa` + `crypto/ecdsa` + `crypto/x509`; `tinygo` stubs naming the algorithm (build-tag split like `net`). |
| `crypto/cryptolib_acme_std.go`, `crypto/cryptolib_acme_tiny.go` | `crypto` RSA / EC key generation, CSR and canonical JWK (`jwkPublic` / `jwkToPem` / `csr`, for the `acme` module): same `!tinygo` real / `tinygo` stub split. |
| `crypto/cryptolib_pem_std.go` | `crypto` PEM forms of the raw Ed25519, X25519 and ML-DSA keys: `privateKeyPem` / `publicKeyPem` and back (stubs in `cryptolib_acme_tiny.go`). |
| `crypto/cryptolib_pqc_std.go`, `crypto/cryptolib_pqc_tiny.go` | `crypto` post-quantum algorithms: ML-KEM (`"mlkem768"`, `"mlkem1024"`), HPKE over the hybrid KEMs (`"mlkem768x25519"`, `"mlkem1024p384"`, `"mlkem768p256"` keys; `wrap` / `unwrap` `"hpke-*"`, one fixed suite each), ML-DSA (`"mldsa44"` / `65` / `87`): same `!tinygo` real / `tinygo` stub split. |
| `crypto/cryptolib_xcrypto.go` | `crypto` parts on `golang.org/x/crypto` (both builds): ChaCha20-Poly1305 / XChaCha20-Poly1305 AEADs, the libsodium sealed box (`wrap` / `unwrap` `"nacl-sealedbox"`), `hashPassword` / `verifyPassword` (Argon2id, bcrypt, scrypt), the raw Argon2id / scrypt KDFs. |
| `crypto/cryptolib_kdfcap_std.go`, `crypto/cryptolib_kdfcap_tiny.go` | `crypto` Argon2id / scrypt memory caps per build (1 GiB / 128 MiB). |
| `crypto/mtwei.go` | `crypto` EC-SRP over Curve25519 (`mtweiKeygen` / `mtweiId` / `mtweiClientKey`) for the `@deckyard/mactelnet` deck, over `math/big`. |
| `intl/intllib.go` | `intl`: locale catalogs - `load(lang, catalog)`, `setLocale` / `locale`, `tr(key[, params])` with `%name%` interpolation; `formatNumber` (`number.go`). |
| `term/termlib.go`, `term/termlib_std.go`, `term/termlib_tinygo.go` | `term`: raw mode (`makeRaw` / `restore` -> `term.State`), `size`, raw byte reads; `!tinygo` real termios (+ `RestoreAll` for the CLI signal path), `tinygo` stubs. |
| `httpd/httpdlib.go`, `httpd/httpdlib_std.go`, `httpd/conn_std.go`, `httpd/httpdlib_tinygo.go`, `httpd/httpdlib_memlimit.go` | `httpd`: HTTP/1.1 server engine over `net/http` (TLS, graceful shutdown) - pull loop `listen` / `accept` / `respond` + request accessors; the connection cap and the check of each request head (`conn_std.go`); the buffer budget sized from `internal/memlimit` (`httpdlib_memlimit.go`); `tinygo` stubs. |
| `xml/xmllib.go`, `xml/xmldecode.go`, `xml/xmlaccess.go`, `xml/xmlnode.go` | `xml`: `decode` / `encode` / `encodePretty` over an opaque `xml.Value` element tree (ordered attributes, children, mixed text); `xmlnode.go` is the compact native tree (a `NativeObject` payload, names and plain text sliced from the input). |
| `yaml/yamllib.go`, `yaml/yamldecode.go`, `yaml/yamlencode.go`, `yaml/yamlguard.go` | `yaml`: YAML 1.2 `decode` / `decodeAll` / `encode` / `encodePretty` over an opaque `yaml.Value` (on `gopkg.in/yaml.v3`, converted into a `doctree` tree with bytes and timestamp nodes); the read / walk / write surface is `doctree`'s; `yamlguard.go` bounds collection nesting before `yaml.v3` parses (a scan that follows its scanner token by token, so the bound holds for hostile input). |
| `toml/tomllib.go`, `toml/tomldecode.go` | `toml`: TOML 1.0 `encode` / `encodePretty` / `decode` into a `doctree` tree (tables grown with a `doctree.Builder`, date-times as datetime nodes tagged with their form); the read / walk / write surface, plus `asDatetime`, is `doctree`'s. |
| `devio/devio.go` | Shared plumbing for the handle-based libraries (`serial` / `spi` / `i2c` / `gpio`, also `sql`): integer-handle structs + typed positional-argument extraction. Not a Jennifer library itself (no namespace, no Install). |
| `serial/seriallib.go`, `serial/seriallib_linux.go`, `serial/seriallib_other.go` | `serial`: termios serial-port I/O - `open(path, Options?)` -> `serial.Port`, `read` / `write` / `flush` / `setReadDeadline` / `setWriteDeadline` / `close`. Linux-only; stubs elsewhere. |
| `spi/spilib.go`, `spi/spilib_linux.go`, `spi/spilib_other.go` | `spi`: SPI devices - `open(path, spi.Options?)` -> `spi.Device`, full-duplex `transfer`, `close`. Linux-only; stubs elsewhere. |
| `i2c/i2clib.go`, `i2c/i2clib_linux.go`, `i2c/i2clib_other.go` | `i2c`: the I2C bus - `open(path, addr)` -> `i2c.Bus`, `read` / `write` / `writeRead` / `readReg` / `writeReg`, `close`. Linux-only; stubs elsewhere. |
| `gpio/gpiolib.go`, `gpio/gpiolib_linux.go`, `gpio/gpiolib_other.go` | `gpio`: `/dev/gpiochipN` GPIO v2 lines - `open` / `close` a `gpio.Chip`, `setup` / `read` / `write` / `release` of a pin on it + `IN` / `OUT`. Linux-only; stubs elsewhere. |
| `sql/sqllib.go`, `sql/sqllib_std.go`, `sql/sqllib_pool.go` (the pool's limits, `sql.stats`), `sql/sqllib_tls.go` (the options' CA and client certificate), `sql/sqllib_tiny.go` | `sql`: MySQL / MariaDB + PostgreSQL client over `database/sql` (placeholder-only binding, pull cursor + typed accessors, transactions, prepared statements); `!tinygo` imports the drivers, `tinygo` stubs so the driver trees never compile there. |
| `*/…_test.go` | Each library has a co-located `_test.go` with its unit tests (canonical vectors, round-trips, boundary errors). |

## Tooling internals

| File | Description |
| ---- | ----------- |
| `internal/stdlib/stdlib.go` | `InstallAll`: the single registration point for every system library; `run` / `repl` / `profile` / `test` all call it (the seam for build-time selection). |
| `internal/stdinbuf/stdinbuf.go`, `internal/stdinbuf/pump_std.go`, `internal/stdinbuf/pump_tinygo.go` | The one buffered reader over stdin shared by `io` and `term`, so their reads mix in input order and a timed-out `term` read loses no byte; `!tinygo` fills from an on-demand pump goroutine, `tinygo` fills inline (no read timeout). |
| `internal/ownedtest/ownedtest.go` | Test helper: checks that a builtin registered with `RegisterNamespacedOwned` returns a result sharing no backing with its arguments, another call's result, or itself. |
| `internal/testca/testca.go` | Test helper: a private CA, an intermediate, and server and client certificates. |
| `internal/testslow/testslow.go` | Test helper for timing tests (M31.29): `Scale` (upper bounds by `JENNIFER_TEST_SLOWDOWN`), `Attempts` (statistical checks), `AwaitParked` / `InstallProbe` (wait until a goroutine is blocked in a named function). |
| `internal/lint/lint.go` | `lint` checks: `Diagnostic` + grouped-ID registry (L0nn source / L1nn correctness / L2nn style / L3nn lifecycle) + `KnownIDs` / selectable / `Catalog`. |
| `internal/lint/run.go` | Check driver + threshold `Config` + source-error diagnostic builder. |
| `internal/lint/checks.go` | The individual check implementations. |
| `internal/lint/scope.go` | Scope-aware traversal for binding-visibility checks (L101 unused-local, L104 throw-non-error, and the typed walk L110 / L111 / L117 / L301 / L302 use). |
| `internal/lint/genericuse.go` | L126 generic-use: `parser.CheckGenerics` over the linted file. |
| `internal/lint/nullcall.go` | L125 null-call: which func fields and variables may be null, and the per-function flow of `!= null` guards. |
| `internal/lint/types.go` | The static typer behind L110 / L111: the type an expression certainly has, struct identity normalised to the linted file's terms, and the runtime-faithful mismatch test. |
| `internal/lint/ide.go` | The language server's view of the scope walk and typer: `BuildIndex` (every binding and reference), `ScopeAt`, `TypeAt`, `Fields`. |
| `internal/lint/typecheck.go` | L110 argument-type and L111 binding-type checks over the typer. |
| `internal/lint/members.go` | L114 unknown-member: a `ns.name` checked against its library's signature table and registered constants / types, or its module's exported surface, with a "did you mean" hint. L115 unknown-library: each `use NAME;` checked against the installed library names. |
| `internal/lint/returns.go` | L118 missing-return-type and L119 return-tag. |
| `internal/lint/sourcetext.go` | L127 bidi-control and L304 misplaced-requirement-header, over the source text and the comment tokens. |
| `internal/lint/noeffect.go` | L120 no-effect: a statement that is only a name or a literal. |
| `internal/lint/deprecated_exports.go`, `deprecated_fields.go`, `deprecated_shapes.go` | L301 and L302 inputs: `@deprecated` tags of imported modules' exported functions; the fields of bundled modules' structs and the call shapes of `internal/fix`'s rule table, deprecated (L301) or removed (L302). |
| `internal/lint/fixsites.go` | `FixSites`: the calls, literal fields and field accesses a `jennifer fix` rule matches, resolved as lint resolves them. |
| `internal/fix/rules.go` | The `jennifer fix` rule table: each deprecated call, call shape or field with its kind, replacement, `since` and `removed` releases (and L301's message for a call shape). |
| `internal/fix/plan.go` | Source positions to byte offsets, the per-rule edit planners, the reasons a site cannot be placed, `Apply`. |
| `internal/fix/plan_attach.go` | The `webapi.install` -> `attach` planner (M32.17): rewrites a call only where the two provably behave alike (the Api variable not assigned after it, a guard that only calls `webapi.guard`), lists any other. |
| `internal/fix/rewrite.go` | The rewrite loop: plan every site, apply the non-overlapping innermost edits, re-analyze until nothing more can be placed. |
| `internal/fix/floor.go` | A file's floor: the version pragma, a deck manifest's `engines.jennifer` (TOML / YAML / JSON); rule gating and the pragma raise. |
| `internal/fix/snippets.go`, `diff.go` | Markdown `jennifer` blocks and docblock `@example`s for review; the unified line diff (Myers). |
| `internal/lint/removed_*.go` | L302 removed call shapes, one file per family (`crypto`, `decoders`, `net`, `rest_handles`, `rest_values`, `sql`, `waits`). |
| `internal/libsig/` | Static signature table of every library builtin (arity, argument types, return type) with its one-line summary (`Summary`), one file per library, with the deprecated and removed builtins; read by `lint` (L109 / L110 / L111 / L114 / L301 / L302) and `doc --json`. `internal/stdlib/libsig_test.go` keeps it in lock-step with `InstallAll`. |
| `internal/lint/walk.go` | Flat AST walker for node-shape checks (L102 / L103 / L105 / L106 / L107 / L108 / L109 / L112 / L113 / L114 / L116 / L201 / L204), over the statements, the function bodies and the field defaults. |
| `internal/lint/typepos.go` | `eachDeclType`: every type written in a program, nested ones included, for L112 / L114 / L121. |
| `internal/lint/config.go` | `--checks` / `.jennifer-lint` selection parsing (selectable IDs only). |
| `internal/lint/suppress.go` | `# lint-disable` directive parsing + application (a line directive also covers a multi-line string / block comment ending on its line, or a docblock right below a lone directive; a line comment may end in one); a malformed / unknown-ID directive becomes an L004 finding. |
| `internal/termtext/termtext.go` | Control characters and bidirectional controls of a source line shown as `\uXXXX` (error, lint and debugger context, profile table). |
| `internal/profile/profile.go` | `profile` collector: per-position hit counts + wall-clock (+ optional alloc counting). |
| `internal/profile/table.go` | `Table`: the human-readable report (statement or function rows, max call depth, allocs) with `--top` / `--focus` and a run header. |
| `internal/profile/view.go` | The report views: position -> enclosing-function index, per-function row aggregation, path display, `--focus` filter, source-line excerpts. |
| `internal/profile/render.go` | Chrome-trace renderer + shared size / duration formatting. |
| `internal/profile/pprof.go` | Gzipped-pprof output, encoded with `internal/protowire` (zero-dependency). |
| `internal/protowire/protowire.go` | The Protocol Buffers wire encoder (varints, tags, fields), dependency-free; used by the `protobuf` library and the pprof writer. |

## Shared limits

| File | Description |
| ---- | ----------- |
| `internal/limits/nesting_std.go` | `MaxNestingDepth = 1000` + `MaxCallDepth = 10000` (`!tinygo`): the recursive-descent nesting cap (language parser + json / toml / xml / yaml / asn1 decoders), also the cap on how deep a value the interpreter builds may nest, and the `evalCall` function-call-depth cap on the default binary; also `MaxCopyChainBytes`, `MaxDecodedNodes`, `MaxRangeElements`, `MaxChannelCapacity`, `MaxMatrixElements`, `MaxTokens`, `MaxSourceBytes` and `MaxAllocBytes` / `MaxStringBytes`. |
| `internal/limits/nesting_tiny.go` | `MaxNestingDepth = 64` + `MaxCallDepth = 400` (`tinygo`): the same caps lowered to stay below `jennifer-tiny`'s fixed 4 MB stack; the other caps are lowered too. See [tinygo.md](tinygo.md). |
| `internal/limits/caperror.go` | `CapError` / `Capf`: a reached cap as a Go error of kind `"limit"`, kept through `%w` wrapping. |
| `internal/dataerr/dataerr.go` | The error a library returns for bad input data it did not write (malformed JSON, a corrupt gzip stream, a failed authentication); the interpreter raises it with the library's kind, through any `%w` wrapping. |
| `internal/limits/size.go` | `MaxSplitParts` (a quarter of `MaxRangeElements`: split / chars / readLines parts), overflow-checked `AddInt` / `MulInt` / `AddInt64` / `MulInt64`, saturating `LimitPlusOne`, and capped readers `ReadAll` / `ReadN` / `ReadDelim` that grow with the data (`TooLargeError`, `ErrTooLarge`). |
| `internal/dnsconf/dnsconf.go`, `dnsconf_std.go`, `dnsconf_tiny.go`, `files.go`, `wire.go` | Resolver configuration (M29.5): picks resolv.conf / hosts (`JENNIFER_RESOLV_CONF` / `JENNIFER_HOSTS`, `<PREFIX>/etc`, `/etc`), the hint a failed lookup carries without one; `!tinygo` routes `net.DefaultResolver` through an in-process stub (hosts answers, forwarding to the chosen nameservers), `HostsLookup` for the name as written at the `net` and `sql` entry points, and `Query` for `net.lookup`'s `dnsServers`. |
| `internal/tlsconf/tlsconf.go` | The TLS options `httpd.Options` and `net.TLSOptions` share (`minVersion`, `keyExchange`) and the TLS 1.2 cipher suites of the `httpd` server and of `net.TLSOptions.allowInsecureRsaKeyExchange`, and the client certificate of `net` and `sql`; default binary only. |
| `internal/unixsock/unixsock.go`, `bind_linux.go`, `bind_other.go` | The Unix domain socket rules `net` and `httpd` share: the `unix:` address prefixes, socket path checks, and listening (mode 0660, a stale socket cleared only once a probe is refused, the file removed on close; `@` names the Linux abstract namespace). |
| `internal/graphemes/graphemes.go`, `table.go`, `gen.go` | Extended grapheme clusters of UAX #29 for `strings.graphemes` (M30.19): the break rules over a property table `gen.go` generates (`go generate`) from the Unicode data files of the version Go's `unicode` follows; `testdata/GraphemeBreakTest.txt` is the conformance test. |
| `internal/memlimit/memlimit.go` | `Detect`: the machine memory limit, the smaller of `/proc/meminfo` MemTotal and the tightest cgroup v1 / v2 limit on the way to the root (`!tinygo`). Used for the startup memory limit and `httpd.setMaxBufferBudgetFromRAM`. |
| `internal/limits/duration.go` | `MaxDurationUnits` / `DurationFitsUnits` / `DurationFromUnits`: user counts of ms / s / ... turned into a `time.Duration` without int64 wrap. |
| `internal/limits/utf8.go` | `InvalidUTF8At` / `CheckUTF8`: the UTF-8 check on text read in as a `string` (an error naming the byte offset). |

## Version & build

| File | Description |
| ---- | ----------- |
| `internal/version/version.go` | Default `Version = "dev"`; `AtLeast` / `Below` / `Compare` / `CheckConstraint` for the `# pragma-jennifer-version` header (a dev build meets every floor). |
| `internal/version/toolchain.go` | `Toolchain()`: the line `go version` prints for the Go build, from the runtime; for `jennifer-tiny` the `tinygo version` line `scripts/build-tinygo.sh` records in the .gitignored `toolchain_gen.go` (`meta.TOOLCHAIN`, `version -v`). |
| `internal/version/paths.go` | `Prefix` (the install prefix, default `/usr`) and the paths derived from it: `SysmoddirDefault`, `DocDir`, `SysconfDir` (M29.4). |
| `internal/version/version_gen.go` | GENERATED by `scripts/gen-version.sh` (gitignored): sets `Version` and `Prefix` (`make PREFIX=`). |
| `scripts/version.sh` | Computes the version string from git state. |
| `scripts/gen-version.sh` | Writes `version_gen.go` before each build. |
| `scripts/gen-symbols.j` | Jennifer program that writes the symbol index `symbols.json` (default `docs/api/symbols.json`): `jennifer doc --json` plus every bundled module's exported symbols through `docblock.parse`. Run by `docs.yml`, `release.yml`, `test.yml`, `make symbols` and the packaging. |
| `scripts/gen-module-docs.j` | Jennifer program that renders the per-module API reference (`docs/api/`) + the `docs/SUMMARY.md` "Module API Reference" region from `symbols.json`. Run at publish time by `docs.yml` before `grimoire build --pdf` (not committed); `test.yml` runs it as a smoke-check. |
| `scripts/gen-api-site.j` | Jennifer program that builds the static API search site from the `symbols.json` of several versions. |
| `docs/api/` | GENERATED by `scripts/gen-symbols.j` (`symbols.json`) and `scripts/gen-module-docs.j` at docs-build time (gitignored, not committed). One API page per shipped module plus `index.md`; the committed `SUMMARY.md` keeps an empty `api:start`/`api:end` region the generator fills. |
| `scripts/gen-coverage-docs.sh` | Shell generator for the test-coverage report: `go test -cover` (system libraries) + `jennifer test --coverage` (modules) into a Markdown page. Run at docs-build time by `docs.yml` after building the interpreter; excluded from the PDF. |
| `docs/technical/coverage.md` | GENERATED by `scripts/gen-coverage-docs.sh` at docs-build time (gitignored, not committed). Library + module statement-coverage tables; the committed `SUMMARY.md` keeps an empty `coverage:start`/`coverage:end` region the generator fills. |
| `Makefile` | `build` (both binaries) / `build-tinygo` / `build-tinygo-dev` / `build-go` / `test` / `clean` / `gen-version` / `version` / `docker`. |

## Jennifer-coded modules (`modules/`)

Distributable `.j` modules brought in with `import`. Each `X.j` ships a
co-located `X_test.j` white-box overlay (run under `jennifer test`) and a
`examples/modules/X_demo.j` demo; a reference doc lives under
[`docs/modules/`](../modules/index.md), which (with `modules/README.md`)
is the full catalog; the table below is a representative selection.

| Module | Description |
| ------ | ----------- |
| `ansi.j` | Terminal styling as string wrappers (color / style / rgb / strip); TTY-aware. |
| `csv.j` | RFC 4180 CSV parse / format (+ any delimiter) + header-keyed records. |
| `semver.j` | Strict SemVer 2.0.0 parse / compare / sort / increment. |
| `html.j` | Build an HTML element tree and render escaped HTML5. |
| `doctree.j` | The document tree shared by `markdown` and `rst`, and its HTML / XHTML / ANSI / PDF renderers. |
| `markdown.j` (+ `markdown_blocks` / `markdown_inline` `.inc.j`) | CommonMark (+ GFM extensions) -> a `doctree` document, plus Markdown authoring helpers. |
| `myst.j` (+ `myst_directives.inc.j`) | MyST -> a `doctree` document, on `markdown` (and `rst` for `eval-rst`). |
| `rst.j` (+ `rst_inline` / `rst_refs` / `rst_tables` / `rst_directives` `.inc.j`) | reStructuredText -> a `doctree` document. |
| `mime.j` | Build + parse MIME messages (RFC 5322 / 2045, RFC 2047 encoded-words). |
| `smtp.j` / `pop.j` / `imap.j` (+ `mail_shared.inc.j`, also in `ldap.j`; `server_text.inc.j`, server text for an error message, also in `ldap.j`, `acme.j`, `s3.j`, `soap.j`, `webdav.j`) | Mail clients over `net`: send (SMTP), receive (POP3 / IMAP4rev1). |
| `sasl.j` | SASL auth encoders (`plain` / `login` / `bearer` XOAUTH2), pure base64. |
| `idna.j` | Internationalized domain names (Punycode `toAscii` / `toUnicode`). |
| `redis.j` | Redis RESP2 client over `net`. |
| `resque.j` | Resque-wire-compatible background jobs (on `redis`). |
| `memcache.j` | memcached text-protocol client over `net`. |
| `session.j` | Server-side sessions (on `memcache` + `uuid` + `json`). |
| `ratelimit.j` | Fixed-window rate limiter (on `memcache`). |
| `http.j` | HTTP/1.1 client over `net` (`https` via TLS). |
| `rest.j` | Ergonomic REST layer (on `http` + `json`). |
| `oauth.j` | OAuth2 client - get-a-token grants (on `http` + `json`; feeds `sasl`). |

## Examples

| Path | Description |
| ---- | ----------- |
| `examples/*.j` | Example programs. |
| `examples/expected/*.txt` | Expected stdout per example (no entry == not in the golden suite). |
| `bench/benchmark.j` | The frozen suites v1 to v4: the command line, the report model and the suite dispatch ([benchmark.md](benchmark.md)). |
| `bench/v1.inc.j` ... `v4.inc.j` | One frozen suite each, included by `benchmark.j`; v1's driver runs at the end of `benchmark.j`. |
| `bench/v5.j`, `bench/v5.inc.j` | Suite v5, a program of its own: the command line, and the calibrated workloads with their harness. |
| `bench/record.sh` | Records v1 to v5 under both installed interpreters in one Markdown file, with GNU `time` and the toolchain versions. |
| `bench/host.inc.j` | Host detection for the report header, included by both programs. |
| `bench/tree.j` | The module the `--suite v4` `module handle call` row imports. |
| `bench/run.sh` | Runs the benchmark under `./jennifer` and `./jennifer-tiny`, as CI does. |
| `examples/with_import/` | Subdirectory demonstrating `include` file splices. |
| `examples/showcase/` | Helpers spliced by `showcase.j`. |
| `examples/modules/*_demo.j` | Runnable demo per shipped module (smoke-run in CI; not golden-checked). |
