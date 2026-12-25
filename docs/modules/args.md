# `args` - command-line argument parser

Import with `import "args.j" as args;`. A declarative CLI parser covering the
common surface of Python's `argparse`: typed flags (long + short), defaults,
`required`, `choices`, `count` / `append` actions, positionals with `nargs`,
subcommands, and `--version`. It is the structured layer over `os.ARGS`.
Pure Jennifer over `strings` + `convert` + `lists` + `maps`, so it runs on
**both binaries**.

```jennifer
use io;
use os;
import "args.j" as args;

def p as args.Parser init args.parser("greet", "Say hello");
$p = args.flag($p, "name", "n", "world", "who to greet");
$p = args.countFlag($p, "verbose", "v", "verbosity (repeatable)");
$p = args.positionalList($p, "extra", "extra names");

def r as args.Result init args.parse($p, os.ARGS);
if ($r.done) { io.printf("%s\n", $r.helpText); exit 0; }   # --help / --version
io.printf("hello %s (v=%d)\n", args.asString($r, "name"), args.count($r, "verbose"));
```

Runnable: [`examples/modules/args_demo.j`](https://github.com/jennifer-language/jennifer/blob/main/examples/modules/args_demo.j)

## The parse model

A `Parser` is a **value-semantic** spec built with copy-returning builders (the
same pattern as `rest.Client`): each builder returns an updated `Parser`, so you
chain assignments (`$p = args.flag($p, ...)`). It keeps its arguments in
`args`, a `list of Arg`, and its subcommands in `commands`, a `list of
Command`; the builders fill both. An `Arg` records its value type in `typ`
(`"string"`, `"int"`, `"float"`, `"bool"`), its `action` (`"store"`, `"count"`
or `"append"`), and a default as `fallback` when `hasDefault` is set. `args.parse($p, argv)` walks the argument vector and returns a `Result`.

- `argv` is the full `os.ARGS`; its first element is the program name and is
  **skipped** (like `sys.argv[1:]` / `os.Args[1:]`).
- **Errors are catchable**, not a process `exit(2)`: an unknown flag, a missing
  required arg, a bad-type value, or a `choices` violation throws
  `Error{kind: "args"}`, so parsing composes with `try` / `catch`.
- **`-h` / `--help` (and `--version`) do not throw**: they set `$r.done = true`
  and put the text in `$r.helpText`. Print it and stop:
  `if ($r.done) { io.printf("%s\n", $r.helpText); exit 0; }`.

## Building a parser

| Builder                                   | Adds                                                              |
| ----------------------------------------- | ---------------------------------------------------------------- |
| `args.parser(prog, help)`                 | a new empty parser                                               |
| `args.flag(p, long, short, deflt, help)`  | a string flag (`--long` / `-short`) with a default               |
| `args.intFlag(p, long, short, deflt, help)`   | an int flag                                                  |
| `args.floatFlag(p, long, short, deflt, help)` | a float flag                                                |
| `args.boolFlag(p, long, short, help)`     | a boolean flag (presence -> true; `store_true`)                  |
| `args.countFlag(p, long, short, help)`    | a repeatable flag counting occurrences (`-vvv` -> 3)             |
| `args.listFlag(p, long, short, help)`     | a repeatable flag collecting values into a list (`append`)       |
| `args.positional(p, name, help)`          | one required positional                                          |
| `args.positionalOpt(p, name, deflt, help)`| an optional positional (`nargs "?"`)                             |
| `args.positionalList(p, name, help)`      | a variadic positional, 0+ (`nargs "*"`)                          |
| `args.positionalList1(p, name, help)`     | a variadic positional, 1+ (`nargs "+"`)                          |
| `args.positionalN(p, name, n, help)`      | a positional taking exactly `n` values (`nargs N`)               |
| `args.required(p)`                        | mark the **most-recently-added** argument required               |
| `args.choices(p, allowed)`                | constrain the most-recently-added argument to a set              |
| `args.command(p, name, help, sub)`        | add a subcommand with its own `Parser`                           |
| `args.version(p, ver)`                    | enable `--version`, printing `ver`                               |

Every builder refuses (`Error{kind: "args"}`) a definition that would shadow
another or be shadowed: a name already used by a flag or positional, a short
letter already taken, a short name longer than one character, and `--help` /
`-h`, which are built in. A definition that could never match is refused too: a
digit short flag (`-1` reads as a negative number), `positionalN` with `n`
below 1, a flag named `version` together with `args.version` (in either order),
a subcommand declared twice or named like an option, positionals beside
subcommands in one parser (the first positional token is the subcommand word), a
positional after a variadic one, and a required positional after an optional one.

`required` and `choices` are post-modifiers on the last-added argument, applied
right after the builder. A required list or count flag must be given at least
once; `required` on `positionalOpt` or `positionalList`, optional by definition,
throws (use `positional` or `positionalList1`):

```jennifer
import "args.j" as args;

def p as args.Parser init args.parser("build", "build the project");
$p = args.choices(args.required(args.flag($p, "mode", "m", "", "build mode")), ["debug", "release"]);
```

## Reading the result

| Accessor                    | Returns          | For                                             |
| --------------------------- | ---------------- | ----------------------------------------------- |
| `args.asString(r, name)`    | `string`         | a string flag / positional (default if unset)   |
| `args.asInt(r, name)`       | `int`            | an int flag                                     |
| `args.asFloat(r, name)`     | `float`          | a float flag                                    |
| `args.asBool(r, name)`      | `bool`           | a boolean flag                                  |
| `args.asList(r, name)`      | `list of string` | an `append` flag or variadic positional         |
| `args.count(r, name)`       | `int`            | a `count` flag                                  |
| `args.has(r, name)`         | `bool`           | whether the arg was **supplied** (vs defaulted) |
| `args.usage(p)`             | `string`         | the generated help text (what `--help` prints)  |

The `Result` also exposes fields directly: `$r.command` (the chosen subcommand,
`""` if none; with nested subcommands the outermost), `$r.commands` (every
subcommand word chosen, outermost first: `["user", "add"]` for `prog user add`),
`$r.done`, and `$r.helpText` (the raw `values`, `lists`, `counts` and `present`
maps are there too; prefer the accessors). Each level's own arguments land in
the one `Result`.

## Help output

`args.usage(p)` (and `--help`) lists the positionals, the options and the
subcommands in sections, with the help text in one column across all of them:
two spaces past the widest option string, at most 20 characters wide. An option
string wider than that gets its help on the next line, indented to the column.
Choices, `(required)` and a non-empty default follow the help text.

```text
Usage: tidy [options] files [files ...]

rename files tidily

Positional arguments:
  files                 the files to rename

Options:
  --version             show version and exit
  -h, --help            show this help and exit
  -c, --case CASE       naming style (one of: kebab, snake, camel, pascal) (default: kebab)
  -o, --output-directory OUTPUT-DIRECTORY
                        where to write the renamed files
```

## Dispatching subcommands

`args.dispatch(r, handlers)` routes the selected subcommand to its handler. The
`handlers` map takes each subcommand name to a `func` value `func(r as Result)`;
the handler for `$r.command` is called with the whole `Result` (it reads its own
args with the accessors above) and its return value is passed back, so a handler
can return an exit code. A `Result` whose `done` is set (a handled `--help` /
`--version`) dispatches nothing and returns `null`; check `$r.done` and print
`$r.helpText` first. A selection of no subcommand, or one with no
matching handler, is a catchable `Error{kind: "args"}`. With nested
subcommands a handler may be keyed by the path, `$r.commands` joined by spaces
(`"user add"`): the longest path with a handler wins, down to `$r.command`.

```jennifer
use io;
use os;
import "args.j" as args;

func cmdAdd(rArg as args.Result) { io.printf("adding %s\n", args.asString($rArg, "item")); return 0; }
func cmdList(rArg as args.Result) { io.printf("listing\n"); return 0; }

def p as args.Parser init args.parser("todo", "a tiny todo list");
$p = args.command($p, "add", "add an item", args.positional(args.parser("add", "add"), "item", "the item"));
$p = args.command($p, "list", "list the items", args.parser("list", "list"));
def r as args.Result init args.parse($p, os.ARGS);
if ($r.done) { io.printf("%s\n", $r.helpText); exit 0; }
exit args.dispatch($r, {"add": cmdAdd, "list": cmdList});
```

The handlers are ordinary `func` values rather than names: a func value called
by `dispatch` (inside the `args` module) runs in the entry program's own context,
so it resolves its own imports.

A handler that needs a setting the program computes before dispatch - a parsed
option, a config file, an opened store - can be a func literal that captures it,
instead of a function reading a top-level variable:

```jennifer
use io;
use os;
import "args.j" as args;

def p as args.Parser init args.parser("todo", "a tiny todo list");
$p = args.flag($p, "file", "f", "todo.txt", "the list file");
def add as args.Parser init args.positional(args.parser("add", "add"), "item", "the item");
$p = args.command($p, "add", "add an item", $add);
$p = args.command($p, "list", "list the items", args.parser("list", "list"));
def r as args.Result init args.parse($p, os.ARGS);
if ($r.done) {
    io.printf("%s\n", $r.helpText);
    exit 0;
}

# The handlers capture the list file, read once before dispatch.
def file as string init args.asString($r, "file");
def handlers as map of string to func init {
    "add": func(cmd as args.Result) as int {
        io.printf("adding %s to %s\n", args.asString($cmd, "item"), $file);
        return 0;
    },
    "list": func(cmd as args.Result) as int {
        io.printf("listing %s\n", $file);
        return 0;
    }
};
exit args.dispatch($r, $handlers);
```

A literal written at the top level sits in the scope of its globals, so its
parameter cannot reuse a global's name: with `def r as args.Result` above,
`func(r as args.Result)` is a parse error ("name "r" is already defined in an
enclosing scope"); name it `cmd`. A named function's parameter may share a
global's name.

## Argument syntax accepted

- `--flag value`, `--flag=value`, and (for a `store_true` / `count` flag) a bare
  `--flag`. A separate value that looks like an option (`--name --quiet`,
  `-n -q`, `--name --`) is an error rather than silently becoming the value
  (usually it is a forgotten value); pass such a value on purpose as
  `--name=--quiet` (or glued, `-n--quiet`). A negative number (`--count -5`) and a lone `-` are
  values. A bool flag also takes `--flag=true` / `--flag=false`; any other
  inline value, or one on a count flag, is an error.
- Short flags `-x value`, `-xvalue` (glued), and `-abc` **bundling** (each
  character a flag; the first value-taking flag consumes the rest of the cluster
  or the next token).
- `--` ends flag parsing: everything after is positional.
- A `-` followed by a digit (`-5`) is a **positional** (a negative number), not a
  flag.

## Subcommands

A subcommand is its own `Parser`. Global flags come **before** the subcommand
word; everything after it is parsed by the subcommand's parser. The parent's
flags still get their defaults, and its required flags are still enforced. The
chosen name is read from `$r.command`, and the subcommand's values live in the
same `Result`. A name both parsers declare shares one entry; when it is not
given, the subcommand's default holds:

```jennifer
use os;
import "args.j" as args;

def add as args.Parser init args.positional(args.parser("add", "add a remote"), "url", "the URL");
def git as args.Parser init args.parser("git", "a tiny vcs");
$git = args.boolFlag($git, "quiet", "q", "suppress output");
$git = args.command($git, "add", "add a remote", $add);

def r as args.Result init args.parse($git, os.ARGS);      # e.g. git -q add http://x
# $r.command == "add"; args.asString($r, "url") == "http://x"; args.asBool($r, "quiet") == true
```

## Scope (and what's out)

Not supported: argument groups, mutually exclusive sets, parent parsers,
prefix-abbreviation matching (`--verb` for `--verbose`), and `@argfile`.

## See also

- [os.md](../libraries/os.md) - `os.ARGS` (the input) and `os.argsBytes`.
- [modules/index.md](index.md) - the module catalog and import rules.

## Academy talks

| Talk | What it shows |
| ---- | ------------- |
| [Your first command-line tool](https://academy.jennifer-lang.dev/talks/mplx/cli-tool/) | options, --help and error messages for a file renaming tool |

## API reference

Every exported function, struct and constant of `args`, with its signature, generated
from the module's doc comments: [the `args` API reference](../api/args.md).
