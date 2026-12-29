# `meta` - interpreter identity and reflection

Enable with `use meta;`. Facts about the running interpreter (build
version, which Go toolchain compiled it, build capabilities) for bug
reports, error messages, or build-specific branching, plus a small
**reflection** surface for invoking a top-level function by a runtime string
name (`meta.call` / `meta.defined` and the entry-program forms
`meta.callMain` / `meta.definedMain`).

The *host environment* (OS, CPU architecture, environment variables) is
in `os`.

```jennifer
use io;
use meta;

io.printf("Jennifer %s (%s build)\n",
    meta.VERSION, meta.BUILD);
```

## Constants

| Name           | Kind   | Value                                                              |
| -------------- | ------ | ------------------------------------------------------------------ |
| `meta.VERSION`   | string | The interpreter's build version. See format below.                 |
| `meta.BUILD`     | string | Which Go toolchain compiled the interpreter: `"go"` or `"tinygo"`. |
| `meta.TOOLCHAIN` | string | That toolchain as its own version command prints it: `"go version go1.27.4 linux/amd64"`, or `"tinygo version 0.45.0 linux/amd64 (using go version go1.27.4 and LLVM version 22.1.4)"`, so two builds of one `VERSION` can be told apart (the benchmark reports it). A TinyGo binary built without `scripts/build-tinygo.sh` says the TinyGo version was not recorded. |
| `meta.SYSMODDIR` | string | The resolved system module directory (where bare `import`s look). Resolved from `--sysmoddir` > `JENNIFER_SYSMODDIR` > the build default, `<PREFIX>/share/jennifer/modules` (`make PREFIX=`, `/usr` by default); `jennifer version -v` shows the layers. |
| `meta.CAPABILITIES` | list of string | The host capabilities this build was compiled with, sorted: `["exec", "net", "sql"]` on the standard `jennifer`, `[]` on `jennifer-tiny`. The same set the `# pragma-jennifer-capability:` header is checked against. |

## Capability query

| Signature | Returns | Description |
| --------- | ------- | ----------- |
| `meta.hasCapability(name)` | bool | Whether this build includes the named host capability. Lets a script branch instead of failing in a stub. A name not in the table below throws kind `"runtime"` (a typo, not a missing capability). |

| Capability | Covers | `jennifer` | `jennifer-tiny` |
| ---------- | ------ | ---------- | --------------- |
| `"net"` | TCP / UDP / TLS / DNS sockets and the network-backed libraries | yes | no |
| `"exec"` | `os/exec`: launching and managing external processes | yes | no |
| `"sql"` | the [`sql`](sql.md) library's database drivers (MySQL / MariaDB / PostgreSQL) | yes | no |

```jennifer
use meta;
use io;
if (meta.hasCapability("net")) {
    io.printf("networking available\n");
}
io.printf("built with: %v\n", meta.CAPABILITIES);
```

A module can *require* a capability declaratively with a header pragma
(`# pragma-jennifer-capability: net`), which refuses the module at read time on a
build that lacks it; see [imports](../user-guide/imports.md#requirement-header).

### `VERSION` string format

The build pipeline derives `meta.VERSION` from
`git describe --tags --long`:

| Repository state                           | `meta.VERSION` value         |
| ------------------------------------------ | ---------------------------- |
| HEAD is exactly on a semver tag            | `"0.4.0"`                    |
| HEAD is N commits past the most recent tag | `"0.4.0-dev+2.1023204"`      |
| No tags exist yet                          | `"0.0.0-dev+<N>.<shortsha>"` |
| Built without git (or outside a repo)      | `"dev"`                      |

Any non-tagged build is a `dev` build; the `N.shortsha` suffix identifies
the commit that produced it.

### `BUILD` values

`meta.BUILD` names the Go variant that compiled the interpreter. TinyGo
differs from standard Go at runtime (GC, scheduler, stdlib subset), so a
program can branch on it or log it in a bug report.

| Value      | Meaning                                                            |
| ---------- | ------------------------------------------------------------------ |
| `"go"`     | Built with the standard Go toolchain (`gc`): the default `jennifer` binary |
| `"tinygo"` | Built with TinyGo: the constrained `jennifer-tiny` binary          |

`make build` produces both binaries: the default `jennifer` (standard
Go, `meta.BUILD == "go"`) and `jennifer-tiny` (TinyGo, `meta.BUILD ==
"tinygo"`). `make build-go` and `make build-tinygo` produce only one
each. `go run` against the source also reports `"go"`. A future
alternative compiler's identifier would pass through unnormalised.

## Reflection - calling a function by name

A `func` value and a bare call `greet(...)` are both bound at parse time,
so neither dispatches on a name computed at runtime. `meta.call` invokes a
top-level user function by a runtime string, the general form of what
`testing.run` does for tests.

| Call | Returns | |
| ---- | ------- | - |
| `meta.call(name, args...)` | the function's return value | Invoke the function `name` with the given arguments (arity + declared types checked, as at a normal call site). |
| `meta.defined(name)` | bool | Whether a function `name` exists. |
| `meta.callMain(name, args...)` | the function's return value | Like `call`, but resolves against the **entry program's** functions. |
| `meta.definedMain(name)` | bool | Like `defined`, against the entry program. |
| `meta.signatureMain(name)` | string | The type of the entry program's function `name` as a `func` type is written, `"func(json.Value) as string"`; `""` when there is none. A dispatcher checks it before `callMain`, which also reaches a generic or variadic function that happens to take the arguments. |

Names resolve in the program whose `use meta` the call goes through (in a
module, the module), also when one of these is passed as a `func` value:
`meta.defined` handed to a module by the entry program answers for the entry
program when the module calls it.

```jennifer
use io;
use meta;

func greet(name as string) { return "hi " + $name; }

io.printf("%s\n", meta.call("greet", "ada"));   # hi ada
io.printf("%t\n", meta.defined("nope"));        # false
```

Unlike `testing.run`, `meta.call` is transparent: a runtime error or thrown
`Error` propagates to the caller (catchable with `try` / `catch`), and `exit`
ends the program as it would in a direct call.

### Security: never dispatch on untrusted input

`meta.call` / `meta.callMain` invoke **any** top-level function by name, with no
built-in restriction. Passing a name from request data, a URL, a message body,
or any other untrusted source is a remote-code-execution hole: it reaches
`deleteAllUsers`, `runMigration`, or any internal helper. `meta.defined` answers
"does it exist", which is **not** an authorization check.

Match untrusted input against a **program-defined allowlist** first, and call
only a name on it:

```jennifer
use meta;
use lists;

# The only names an outside caller may reach.
def const ACTIONS as list of string init ["listItems", "showItem"];

func handleAction(name as string, arg as string) {
    if (not lists.contains(ACTIONS, $name)) {
        throw Error{kind: "app", message: "unknown action: " + $name, file: "", line: 0, col: 0};
    }
    return meta.call($name, $arg);      # safe: $name is proven to be on the allowlist
}
```

### `callMain` / `definedMain` - reaching the entry program

Modules run on isolated sub-interpreters, so a `meta.call` *inside a
module* reaches that module's own functions, not the program that imported
it. The `*Main` variants resolve against the **entry program's** top-level
functions instead, so a module can dispatch to functions the application defined:
the [`jsonrpc`](../modules/jsonrpc.md) module
resolves each request's wire method name against the entry program with
`meta.callMain` (a cross-boundary `func` value, as in `web`, uses the same host
reference to run in its home context). Called from the entry program
itself, `callMain` / `definedMain` coincide with the plain forms (the
entry program is its own host). Struct arguments are re-tagged across the
boundary automatically, so a module can pass one of its own struct values
(e.g. a `web.Context`) to an entry-program handler that declares it.

Which globals the entry-program function sees depends on who calls it (the
same holds for a cross-boundary `func` value):

| Caller | Globals |
|---|---|
| the main program (no task) | the live globals, read and written |
| a task the entry program spawned | the task's own snapshot, as in the rest of the task; writes stay in it |
| a task started inside a module (a `web` worker) | the live globals, **read-only**: a write throws `"runtime"`. Shared state belongs in a `kv` store or a channel |

## Build flow

`meta.VERSION` is set at build time by a codegen step. The Makefile runs
`scripts/gen-version.sh` before `tinygo build` / `go build`, writing a generated `internal/version/version_gen.go` whose
`init()` assigns `version.Version` to the string from
`scripts/version.sh`. The `meta` library then mirrors that into the
interpreter as the `meta.VERSION` constant.

`make build`, `make build-go` and `make build-tinygo` run the codegen step.
A bare `go test ./...` skips it and uses the default `"dev"` baked
into `version.go`.

Codegen is used instead of `go build -ldflags -X` because TinyGo before 0.43.0
silently ignores `-X`. The generated file is `.gitignore`d.

## Roadmap

Possible additions: build time, git SHA (separate from the version string),
REPL-vs-script mode, runtime GC stats, scheduler diagnostics.

See also: [os.md](os.md), [index.md](index.md).
