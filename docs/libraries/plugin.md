# `plugin` - load a module at run time

Enable with `use plugin;`. Loads a `.j` module from a path the program
computes while it runs, a plugin named in a config file or found in a
directory, and reaches its exports by name. An `import` takes a string
literal and loads before the program runs; `plugin.load` takes any string
and loads when it is called. The module is an ordinary module: the same
resolution, the same requirement header check, the same run-once cache.
Both binaries include it.

```jennifer
use io;
use plugin;

def name as string init "markdown";
def m as plugin.Module init plugin.load("./plugins/" + $name + ".j");
if (plugin.has($m, "render")) {
    # Bind the function once, with a signature, and call the variable:
    def render as func(string) as string init plugin.function($m, "render");
    io.printf("%s\n", $render("# Title"));
    # or call the func value plugin.function returns at once:
    io.printf("%s\n", plugin.function($m, "render")("*text*"));
}
```

## Surface

| Call | Returns |
| --- | --- |
| `plugin.load(path)` | `plugin.Module{name, path}`: the module's file stem and resolved absolute path. Loads and initialises the module the first time; every later load of the same file returns the same module |
| `plugin.function(m, name)` | the exported function `name` as a `func` value; it runs in its module, as `alias.name` without `(` does. Bind it (`def f as func(...) as T init ...;`, then `$f(args)`) or call it at once (`plugin.function($m, name)(args)`) |
| `plugin.constant(m, name)` | the value of the exported constant `name` |
| `plugin.has(m, name)` | whether `name` is one of the module's exports |
| `plugin.exports(m)` | every exported name (functions, constants, structs, enums), sorted |

### Calling an export

There is no `plugin.call`: an export is called through the `func` value
`plugin.function` returns, in either of the two forms the language has for
calling a `func` value.

| Form | Use it when |
| --- | --- |
| `def render as func(string) as string init plugin.function($m, "render");` then `$render(x)` | the function is called more than once, or its signature should be checked: the binding checks the arguments and the result of every call (a wrong result is kind `"result"`) |
| `plugin.function($m, "render")(x)` | a single call; the result is untyped until a `def` binds it |

A call of the `func` value checks the argument count,
the parameter types and the declared return type as a direct call does.
`plugin.function` returns the same value for the same function, so two
of them compare equal.

## Resolution and loading

The path resolves as an `import` written in the calling file would
([Module imports](../user-guide/imports.md#module-imports)):

| Path | Resolves to |
| --- | --- |
| `./x.j`, `../x.j` | relative to the directory of the file that calls `plugin.load` (a module that loads plugins resolves from its own directory), not the working directory |
| `/abs/x.j` | that file |
| `dir/x.j` | the module search path (system module directory, then `-I`); `.` and `..` segments are refused |
| `@scope/deck/`, `@scope/deck/x.j` | the vendor directory |

The path must end in `.j` (a deck entry aside). A path read from outside
the program (a config file, a command-line argument) is relative to the
working directory, not to the program: make it absolute first
(`path.join(os.cwd(), p)`), or keep plugins in one directory and build `"./plugins/" +
$name + ".j"` from a checked name.

Loading runs the module as an `import` does: its requirement header is
checked (`# pragma-jennifer-version`, `# pragma-jennifer-capability`, so a
`net` plugin does not load on `jennifer-tiny`), its own imports load first,
then its constant initialisers run once. The module is cached by its
resolved path for the rest of the run, shared with an `import` of the same
file and with every task. There is no unload and no reload.

Loads are serialised: a task that loads while another load runs waits for
it. A load from a module's constant initialiser, or from a task it started,
is refused with kind `"plugin"` while that module loads (a module loads
plugins from its functions). A task that was already running is not
recognised: an initialiser that sends it a path over a channel and waits
for its answer while it calls `plugin.load` hangs the program, since each
waits for the other. Keep channel round trips out of constant initialisers.

## Types across the boundary

Nothing is bound to an alias, so the program cannot name a plugin's own
struct types (`def x as plugin.T` does not exist). Values of them still
cross: the program can hold one, read its fields and pass it back. Types
both sides name go into a contract module that the program and every
plugin `import`; a struct of it has the same type on both sides, including
one a plugin throws (`def e2 as contract.PluginError init $e;` in a
`catch`). Primitives, lists, maps and library handles need no contract.
[`examples/plugin/`](https://github.com/jennifer-language/jennifer/tree/main/examples/plugin)
is a host with a contract module and three plugins.

## Trust

A plugin is code: loading one runs its constant initialisers, and its
functions run with everything the program can do. There is no sandbox, and
the path rules are those of `import`, which reaches any `.j` file the
process can read. Load plugins only from a directory the program controls,
and check a name before building a path from it.

## Errors and messages

### Errors

| Kind | Raised for |
|---|---|
| `"plugin"` | `plugin.load` of a module that cannot load: no such file, a path the resolver refuses, its requirement header refuses this interpreter, a parse error, an import cycle, a module top level that is not declarations only, a fault or `throw` in its constant initialisers, or a `plugin.load` there. The message is the loader's, positioned in the plugin's file where the fault is there |
| `"limit"` and the other generic kinds | passed on unchanged from a load, as is `exit` |
| `"runtime"` | misuse: a wrong argument, a name the module does not export (or a constant asked for as a function and the other way round), a `plugin.Module` that `plugin.load` did not return; a wrong argument count or type in a call of a `plugin.function` value |

A value the plugin's function throws reaches the caller unchanged.

## See also

- [Module imports](../user-guide/imports.md#module-imports) - resolution,
  run-once, `export`.
- [meta.md](meta.md) - `meta.call` / `callMain`: functions by name in the
  same program.
- [cheatsheet.md](cheatsheet.md) - every builtin at a glance.
