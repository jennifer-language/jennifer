# Testing

Ordered by the pipeline, then libraries, then dev tooling and the CLI.

| Package                | What it tests                                                                                                                                                                                                          |
| ---------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `internal/lexer`       | Token-by-token output for fixed inputs; trivia (comments, blank lines); error cases; `TokenizeRecover` (same stream on clean input, a line dropped per error, the cap)                                                    |
| `internal/preproc`     | `include` file splicing and path resolution; circular-include detection; trivia handling                                                                                                                               |
| `internal/parser`      | AST shape via `Sprint`; operator precedence; the resolver's scope / slot pass with shadowing + undefined-variable errors; constant folding; parse error cases; node ranges over every node kind and their invariants on a corpus; `ParseAll` recovery cases, the corpus broken by truncation and token deletion, `FuzzParseAll`; `BenchmarkParseModules` |
| `internal/interpreter` | Full programs in-memory with stdout captured; value-semantics aliasing (eager deep copies) under `-race`; `CallByName` / `CallByNameWith` dispatch and `RaiseError` classification                                      |
| `internal/lib/convert` | `toInt` / `toFloat` / `toString` / `toBool` (canonical-only, `toInt` radix form); `typeOf` / `objectType`                                                                              |
| `internal/lib/crc`     | CRC-32 / CRC-64 checksums over `bytes`; codec-table lookups and aliases                                                                                                                                                |
| `internal/lib/encoding`| `toText` / `fromText` (hex, base64); charset `encode` / `decode`; `isAscii` and length introspection                                                                                                                   |
| `internal/lib/fs`      | Whole-file read / write / append; metadata (`stat`); directory ops; buffered `File` handles, against temp dirs                                                                                                         |
| `internal/lib/hash`    | MD5 / SHA-1 / SHA-256 one-shot `compute` and streaming `update` / `finalize`                                                                                                                                           |
| `internal/lib/io`      | `Install` registers `printf` / `sprintf`; format verbs and the modifier grammar; arity and format errors                                                                                                               |
| `internal/lib/lists`   | `push` / `sort` / `sortWith` / `reverse` / `concat` / `replicate` / `range`; higher-order functions; non-mutating (value) semantics; caps                                                                              |
| `internal/lib/heap`    | Order and push-order ties, value semantics (copies, callees, `const`, tasks), equality, 2,000 keys, key kinds and mixed classes, a key function reading a heap, the element cap, misuse errors |
| `internal/lib/maps`    | `keys` / `values` / `has` / `delete` / `merge`; insertion order; missing-key errors                                                                                                                                    |
| `internal/lib/math`    | `min` / `max` / `sqrt` / `pow`; seeded `rand` / `randInt` determinism; strict errors for unrepresentable or undefined results; special functions                                                                       |
| `internal/lib/meta`    | `meta.VERSION` matches `version.Version`; `meta.BUILD` matches the compiler tag                                                                                                                                        |
| `internal/lib/net`     | TCP / UDP loopback round-trips and DNS lookups (build-tag gated; the TinyGo stub returns friendly errors)                                                                                                              |
| `internal/lib/os`      | env / args / flag helpers; external-process `run` / `spawn` / `wait` / `poll` / `kill`                                                                                                                                 |
| `internal/lib/cbor`    | RFC 8949 Appendix A goldens both ways (preferred and indefinite / wide forms); malformed input (truncation, reserved additional information, stray break, bad chunks, invalid UTF-8, unsupported tags and simple values, duplicate and invalid keys, integers outside int64) with offsets; huge declared lengths refused before allocating; depth and node caps; every half float; `FuzzDecode` round-trip and determinism |
| `internal/lib/msgpack` | The spec's format table both ways at each width boundary (int, float 32 / 64, str, bin, array, map, timestamp 32 / 64 / 96); wider formats decode; malformed input (0xc1, truncation, invalid UTF-8, other extension types, bad timestamps, duplicate and invalid keys, uint 64 above int64) with offsets; caps; `FuzzDecode` round-trip |
| `internal/lib/plugin`  | Load by computed path; call, `func` value, constant, `has`, `exports`; run-once from a static import, repeated loads and 16 spawned tasks (`-race`); load errors (missing, parse, requirement header, cycle, a load in a module constant, a throw in one) as kind `"plugin"`, generic kinds passed on; misuse as `"runtime"`; path forms (relative to the calling module, search path, `@vendor`); a thrown struct of a shared module keeps its identity; `examples/plugin/` |
| `internal/lib/protobuf`| `protoc --encode` goldens for every scalar type, packed / unpacked repeated, zigzag extremes; malformed input (truncation, overlong varint, field number 0 / 2^29, groups, length past the end) with offsets; field budget; random round-trips + `FuzzDecode` |
| `internal/lib/regex`   | RE2 `matches` / `find` / `findAll` / `replace` / `split`; positional + named captures; the pattern cache                                                                                                               |
| `internal/lib/strings` | `upper` / `lower`, `contains` / `startsWith` / `endsWith`, rune-indexed `indexOf`; case folding                                                                                                                        |
| `internal/lib/task`    | `spawn` observation - `wait` / `poll` / `discard` / `waitAll` / `waitAny` - under `-race`                                                                                                                               |
| `internal/lib/testing` | Assertion vocabulary (`assert*`) throwing `Error{kind:"assertion"}`; `run` / `runArgs` failure classification into `testing.Result`; text / TAP / JUnit report rendering                                                |
| `internal/lib/time`    | Constructors / accessors / arithmetic round-trip; ISO weekday remapping; deterministic via a `nowFunc` package-var override                                                                                            |
| `internal/lint`        | The `L0nn` / `L1nn` / `L2nn` / `L3nn` check catalog; `# lint-disable` suppression; `--checks` / `.jennifer-lint` selection and unknown-ID rejection                                                                    |
| `internal/profile`     | Collector aggregation (self / cumulative, hit counts); table, Chrome-trace, and pprof rendering (gzip + string-table checks)                                                                                           |
| `cmd/jennifer`         | Golden test that runs every `examples/*.j` and compares stdout to `examples/expected/*.txt`; REPL `inputComplete` helper; AST-JSON validity; formatter idempotence + behavior preservation; cross-file error reporting |

The table lists representative packages; every `internal/lib/*` library
carries its own `_test.go`. `internal/libsig`'s signature table is checked
against the installed builtins by `TestLibsigCoversInstalledBuiltins` in
`internal/stdlib`; its own `TestDataKindsDocumented` checks that each
library's data error kind is documented on its library page.
`internal/version` tests version comparison and `# pragma-jennifer-version`
constraints; its generated `version_gen.go` is checked through
`internal/lib/meta`.

Run everything with `go test ./...`. Run the concurrency-touching packages
(`internal/interpreter`, `internal/lib/task`) under `-race` too.
