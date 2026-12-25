# `log` - leveled structured logging

Import with `import "log.j" as log;`. Leveled, **structured** logging: a
`log.Logger` carries a minimum level, an output format, and a sink;
`log.info(logger, message, fields)` (and the sibling levels) render one record -
a timestamp, the level, the message, and the caller's key/value `fields` - and
write it, dropping records below the logger's level.

```jennifer
import "log.j" as log;

def lg as log.Logger init log.new("logfmt", "info");
def f as map of string to string init {"user": "ada", "id": "42"};
log.info($lg, "user logged in", $f);
# time=2026-... level=info msg="user logged in" user=ada id=42
```

Runnable: [`examples/modules/log_demo.j`](https://github.com/jennifer-language/jennifer/blob/main/examples/modules/log_demo.j).

## Loggers

A `log.Logger` is value-semantic; build one with a constructor that fixes the
sink:

| Constructor | Sink |
| ----------- | ---- |
| `log.new(format, level)` | standard output |
| `log.toStderr(format, level)` | standard error |
| `log.toFile(format, level, path)` | append to a file (created if missing) |
| `log.toSyslog(level, address, app)` | an RFC 5424 syslog server over UDP |

`level` is the minimum level to emit - one of `"debug"` < `"info"` <
`"warn"` < `"error"` - so a logger at `"info"` drops `debug` records.
`format` is `"text"`, `"logfmt"`, or `"json"` (the syslog sink uses RFC 5424
framing and takes no format). Any other level or format is an
`Error{kind: "log"}` from the constructor.

A literal works too; `log.Logger{}` equals `log.new("text", "info")`:

| Field | Default | Values |
| ----- | ------- | ------ |
| `level` | `"info"` | `"debug"`, `"info"`, `"warn"`, `"error"` |
| `format` | `"text"` | `"text"`, `"logfmt"`, `"json"`; `"syslog"` (set by `toSyslog`) only with sink `"syslog"` |
| `sink` | `"stdout"` | `"stdout"`, `"stderr"`, `"file"`, `"syslog"` |
| `target` | `""` | the file path (file sink) or `"host:port"` (syslog sink) |
| `app` | `""` | the syslog APP-NAME; `""` is none (the line carries `-`) |
| `fields` | `{}` | persistent context fields (see `with`) |

Every record checks the logger, also one below its level: a level, format
or sink outside the column above, `""` included, is an `Error{kind: "log"}`. `app` takes any
string; `toSyslog(level, address, "")` logs without an APP-NAME.

## Levels

Each level has a function taking the logger, a message, and a
`map of string to string` of fields (`{}` for none):

| Function | |
| ------ | - |
| `log.debug(logger, message, fields)` | verbose / development detail |
| `log.info(logger, message, fields)` | normal operation |
| `log.warn(logger, message, fields)` | something unexpected but handled |
| `log.error(logger, message, fields)` | a failure |
| `log.fatal(logger, message, fields)` | an unrecoverable failure - **logs then exits** |
| `log.at(logger, level, message, fields)` | emit at a level chosen at runtime (`Error{kind: "log"}` on an unknown level, including `"fatal"`) |

A record below the logger's level is dropped before rendering, so `log.debug`
calls in hot paths cost only the level comparison. `log.fatal` ranks above
`"error"` and is always emitted; it then terminates the program with exit code
`1`.

## Context loggers

`log.with(logger, fields)` returns a **new** logger that carries `fields` as
persistent context: every record emitted through it includes those fields,
merged with any per-call fields (a per-call key of the same name wins). The
parent logger is unchanged, and calling `with` again merges the new fields on
top of the carried ones:

```jennifer
import "log.j" as log;

def base as log.Logger init log.new("logfmt", "info");
def req as log.Logger init log.with($base, {"svc": "api", "reqId": "abc"});
log.info($req, "handling", {"port": "8080"});
# time=... level=info msg=handling svc=api reqId=abc port=8080
```

| Function | |
| -------- | - |
| `log.with(logger, fields)` | derive a child logger carrying persistent `fields` |

## Formats

The same record - timestamp, level, message, fields - in each format:

| Format | Example |
| ------ | ------- |
| `text` | `2026-01-02T03:04:05.123Z INFO user logged in user=ada id=42` |
| `logfmt` | `time=2026-01-02T03:04:05.123Z level=info msg="user logged in" user=ada id=42` |
| `json` | `{"time":"2026-01-02T03:04:05.123Z","level":"info","msg":"user logged in","user":"ada","id":"42"}` |

Timestamps are RFC 3339 in UTC with fractional seconds (`time.iso`, up to
nanoseconds, trailing zeros dropped). A field value containing a space, a quote, an
`=`, a backslash or a control character is double-quoted and escaped in the
`text` / `logfmt` forms: CR, LF and TAB become `\r` `\n` `\t`, every other
control character (C0 U+0000-U+001F, U+007F, and C1 U+0080-U+009F, which
holds the one-character CSI U+009B) becomes `\u00XX`. The `text`-form (and
syslog) message is escaped the same way, without quotes, unless it holds an
`=`, a quote or a backslash: then it is quoted like a value, so `hi user=root`
is written `"hi user=root"` and cannot forge a field. A value can neither break
a pair, forge a second record, nor send terminal escape sequences. In these two
forms a field key loses any space, `=`, quote or control character (each
becomes `_`); `json` keeps the key and escapes it as a JSON string. The `json`
form writes U+007F-U+009F as `\u00XX` too, so it is as safe to show in a
terminal.

A field named `time` / `level` / `msg`, or one whose name already starts with
`field.`, is written with a `field.` prefix in every format (`time` as
`field.time`, `field.time` as `field.field.time`), so it cannot shadow or
duplicate the record's own keys or another field. A record two of whose field
keys would be written as one key (`a b` and `a_b`, both `a_b` in `logfmt`) is
refused in every format with kind `"log"`, rather than one form keeping both
values and another one. The `json` form is a proper object with the field keys
alongside `time` / `level` / `msg`.

## Sinks and portability

- **`stdout` / `stderr`** (via `io.printf` / `io.eprintf`) and **`file`** (via
  `fs.appendString`) work on **both** binaries.
- **`syslog`** sends each record as an RFC 5424 datagram over **UDP** (`net`):
  `<PRI>1 TIMESTAMP HOST APP - - - MSG`, where the priority is facility `user`
  (1) times 8 plus the level's severity (`fatal`=2, `error`=3, `warn`=4,
  `info`=6, `debug`=7), the host is `$HOSTNAME` (or `-`), APP is the logger's
  `app` (or `-`), and the fields ride in the message as logfmt pairs. HOST and
  APP are header fields, so each character outside printable ASCII (a space
  included) becomes `_`, and they are cut to 255 and 48 characters; the
  timestamp is rounded to the microsecond (TIME-SECFRAC has at most 6 digits). A
  record over 65,507 bytes, the most a UDP datagram carries, is cut to that size
  and ends in ` [cut]`; a server may cut or drop a shorter one (RFC 5424 asks
  for 2,048 bytes). The
  syslog sink uses `net`, so it needs the default `jennifer` binary; on
  `jennifer-tiny` console and file logging work and the syslog sink throws the
  no-network error.

## Scope

- **String fields.** `fields` is a `map of string to string` - convert numbers /
  bools to strings at the call site (`convert.toString`), which keeps value
  quoting predictable.
- **UDP syslog.** No TCP / TLS syslog transport, and no local `/dev/log` socket.
- **No global default logger.** Loggers are values you pass explicitly; there is
  no package-level state.

## See also

- [io.md](../libraries/io.md) - `printf` / `eprintf`, the stdout / stderr sinks.
- [fs.md](../libraries/fs.md) - `appendString`, the file sink.
- [net.md](../libraries/net.md) - the UDP transport the syslog sink uses.
- [modules/index.md](index.md) - the module catalog and import rules.

## Academy talks

| Talk | What it shows |
| ---- | ------------- |
| [A production web API in Jennifer](https://academy.jennifer-lang.dev/talks/mplx/web-api/) | structured logfmt logs with a request id |
| [Dynamic workloads: autoscaling Resque workers with Jennifer](https://academy.jennifer-lang.dev/talks/mplx/autoscale/) | one logfmt record per scaling decision |
| [Your first command-line tool](https://academy.jennifer-lang.dev/talks/mplx/cli-tool/) | logging with levels in a command-line tool |

## API reference

Every exported function, struct and constant of `log`, with its signature, generated
from the module's doc comments: [the `log` API reference](../api/log.md).
