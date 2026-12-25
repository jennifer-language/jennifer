# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.31.0

/**
 * Leveled, structured logging. A `log.Logger` carries a minimum level
 * (`debug` < `info` < `warn` < `error`), an output format (`text` / `logfmt` /
 * `json`), and a sink; `log.info(logger, message, fields)` (and the sibling
 * levels) render one record - a timestamp, the level, the message, and the
 * caller's key/value `fields` - and write it, dropping records below the
 * logger's level.
 *
 * Sinks: `stdout` / `stderr` (both binaries, via `io`), a `file` (append, via
 * `fs`), and an RFC 5424 **syslog** sink over UDP (`net`, so the syslog sink
 * needs the default `jennifer` binary; the console / file sinks work on both).
 * Over `io` / `fs` + `json` + `strings` + `time` + `os` (+ `net` for syslog).
 * @module log
 * @note `toSyslog` needs the default binary; `fatal` exits 1.
 * @example
 * import "log.j" as log;
 * def lg as log.Logger init log.new("logfmt", "info");
 * def f as map of string to string init {"user": "ada", "id": "42"};
 * log.info($lg, "user logged in", $f);
 * # time=2026-... level=info msg="user logged in" user=ada id=42
 */
use encoding;
use io;
use fs;
use binary;
use net;
use json;
use strings;
use convert;
use maps;
use regex;
use time;
use os;

/**
 * A value-semantic logger configuration. Build one with `new` / `toStderr` /
 * `toFile` / `toSyslog`, or as a literal: `Logger{}` is a text logger at
 * "info" on standard output. Every record checks the logger: an unknown (or
 * "") level, format or sink throws kind "log".
 * @field level {string} the minimum level to emit: "debug", "info" (the default), "warn", or
 *   "error"
 * @field format {string} the record format: "text" (the default), "logfmt", or "json"; the
 *   syslog sink ignores it ("syslog", which `toSyslog` sets, is accepted only there)
 * @field sink {string} where records go: "stdout" (the default), "stderr", "file", or "syslog"
 * @field target {string} the file path (file sink) or "host:port" (syslog sink); "" for a console
 *   sink
 * @field app {string} an application / tag name (the syslog APP-NAME; "" means none)
 * @field fields {map of string to string} persistent context fields attached to every record (see
 *   `with`); {} for none
 */
export def struct Logger {
    level as string init "info",
    format as string init "text",
    sink as string init "stdout",
    target as string,
    app as string,
    fields as map of string to string
};

# --- constructors (exported) ------------------------------------------------

/**
 * A logger writing to standard output.
 * @param format {string} "text", "logfmt", or "json"
 * @param level {string} the minimum level ("debug"/"info"/"warn"/"error")
 * @return {Logger} the logger
 * @throws {Error} kind "log" on an unknown format or level
 */
export func new(format as string, level as string) as Logger {
    checkFormat("new", $format);
    checkLevel("new", $level);
    return Logger{level: $level, format: $format, sink: "stdout", target: "", app: "", fields: {}};
}

/**
 * A logger writing to standard error.
 * @param format {string} "text", "logfmt", or "json"
 * @param level {string} the minimum level
 * @return {Logger} the logger
 * @throws {Error} kind "log" on an unknown format or level
 */
export func toStderr(format as string, level as string) as Logger {
    checkFormat("toStderr", $format);
    checkLevel("toStderr", $level);
    return Logger{level: $level, format: $format, sink: "stderr", target: "", app: "", fields: {}};
}

/**
 * A logger appending to a file (created if missing).
 * @param format {string} "text", "logfmt", or "json"
 * @param level {string} the minimum level
 * @param path {string} the file path
 * @return {Logger} the logger
 * @throws {Error} kind "log" on an unknown format or level
 */
export func toFile(format as string, level as string, path as string) as Logger {
    checkFormat("toFile", $format);
    checkLevel("toFile", $level);
    return Logger{level: $level, format: $format, sink: "file", target: $path, app: "", fields: {}};
}

/**
 * A logger sending RFC 5424 records to a syslog server over UDP. Needs the
 * default `jennifer` binary (`net`).
 * @param level {string} the minimum level
 * @param address {string} the syslog server "host:port" (e.g. "localhost:514")
 * @param app {string} the APP-NAME tag ("" for none)
 * @return {Logger} the logger
 * @throws {Error} kind "log" on an unknown level
 */
export func toSyslog(level as string, address as string, app as string) as Logger {
    checkLevel("toSyslog", $level);
    return Logger{
        level: $level,
        format: "syslog",
        sink: "syslog",
        target: $address,
        app: $app,
        fields: {}
    };
}

/**
 * A child logger carrying persistent context `fields`. Every record emitted
 * through the returned logger includes these fields, merged with any per-call
 * fields (a per-call key of the same name wins). Composes: calling `with` again
 * on the result merges the new fields on top of the carried ones. The parent
 * logger is unchanged (value semantics).
 * @param logger {Logger} the parent logger
 * @param fields {map of string to string} the persistent fields to attach
 * @return {Logger} a new logger with the merged persistent fields
 */
export func with(logger as Logger, fields as map of string to string) as Logger {
    def merged as map of string to string init maps.merge($logger.fields, $fields);
    return Logger{
        level: $logger.level,
        format: $logger.format,
        sink: $logger.sink,
        target: $logger.target,
        app: $logger.app,
        fields: $merged
    };
}

# --- argument checks (private) ----------------------------------------------

# checkLevel rejects a level outside debug / info / warn / error.
func checkLevel(fnName as string, level as string) {
    if (not ($level == "debug" or $level == "info" or $level == "warn" or $level == "error")) {
        throw Error{
            kind: "log",
            message: "log.{$fnName}: unknown level '{$level}' (want debug, info, warn or error)"
        };
    }
}

# checkFormat rejects a format outside text / logfmt / json.
func checkFormat(fnName as string, format as string) {
    if (not ($format == "text" or $format == "logfmt" or $format == "json")) {
        throw Error{
            kind: "log",
            message: "log.{$fnName}: unknown format '{$format}' (want text, logfmt or json)"
        };
    }
}

# checkLogger refuses a logger whose level, format or sink is not one of
# the values the module writes.
func checkLogger(logger as Logger) {
    checkLevel("Logger", $logger.level);
    if (not ($logger.format == "syslog" and $logger.sink == "syslog")) {
        checkFormat("Logger", $logger.format);
    }
    def sink as string init $logger.sink;
    if (not ($sink == "stdout" or $sink == "stderr" or $sink == "file" or $sink == "syslog")) {
        throw Error{
            kind: "log",
            message: "log.Logger: unknown sink '{$sink}' (want stdout, stderr, file or syslog)"
        };
    }
}

# --- level filtering (private) ----------------------------------------------

# rank orders the levels (callers check the level first). "fatal" ranks highest,
# so it clears every logger's threshold and is always emitted.
func rank(level as string) {
    if ($level == "debug") {
        return 0;
    }
    if ($level == "warn") {
        return 2;
    }
    if ($level == "error") {
        return 3;
    }
    if ($level == "fatal") {
        return 4;
    }
    return 1;
}

func shouldLog(logger as Logger, level as string) {
    return rank($level) >= rank($logger.level);
}

# --- record rendering (private) ---------------------------------------------

# hasControl reports whether a string holds a control character (C0
# U+0000-U+001F, DEL U+007F, or C1 U+0080-U+009F, which holds the one-character
# CSI U+009B), which must never reach a record raw.
func hasControl(v as string) {
    return regex.matches('[\x00-\x1f\x7f-\x{9f}]', $v);
}

# escapeControl encodes every control character: CR, LF and TAB as `\r` `\n`
# `\t`, the rest as `\u00XX`, so an untrusted string cannot inject a forged
# line or terminal escape sequences. Backslashes are left alone (the callers
# that quote escape them first).
func escapeControl(v as string) {
    if (not hasControl($v)) {
        return $v;
    }
    def out as list of string init [];
    for (def c in strings.chars($v)) {
        def cp as int init convert.toCodepoint($c);
        if ($c == "\n") {
            $out[] = "\\n";
        } elseif ($c == "\r") {
            $out[] = "\\r";
        } elseif ($c == "\t") {
            $out[] = "\\t";
        } elseif ($cp < 32 or ($cp >= 127 and $cp < 160)) {
            def hex as string init io.sprintf("%d|base=16|pad=2|fill=0", $cp);
            $out[] = "\\u00" + $hex;
        } else {
            $out[] = $c;
        }
    }
    return strings.join($out, "");
}

# quoteIfNeeded wraps a value in double quotes when it needs them - a space,
# quote, `=`, backslash, control character, or an empty value - and escapes the
# content so it round-trips and cannot forge a record. Backslash is escaped
# first (before the quote / control escapes we add), and every control
# character is encoded rather than left to split the record or reach a terminal.
func quoteIfNeeded(v as string) {
    def needs as bool init len($v) == 0 or strings.contains($v, " ") or
        strings.contains($v, "\"") or strings.contains($v, "=") or strings.contains($v, "\\") or
        hasControl($v);
    if (not $needs) {
        return $v;
    }
    def e as string init strings.replace($v, "\\", "\\\\");
    $e = strings.replace($e, "\"", "\\\"");
    return "\"" + escapeControl($e) + "\"";
}

# safeKey makes a field key safe to emit unquoted: a space, tab, `=`, quote or
# any other control character in a key would forge extra fields or a second
# record, so each becomes `_` (an empty key becomes `_` too).
func safeKey(k as string) {
    if ($k == "") {
        return "_";
    }
    def out as string init $k;
    for (def bad in [" ", "=", "\""]) {
        $out = strings.replace($out, $bad, "_");
    }
    if (hasControl($out)) {
        $out = regex.replace('[\x00-\x1f\x7f-\x{9f}]', $out, "_");
    }
    return $out;
}

# prefixedKey is a caller field's key with the record's own keys kept apart:
# a field named like one of them (time / level / msg) becomes `field.<name>`,
# and so does a field already starting with `field.`, so that `time` and
# `field.time` stay two keys (`field.time` and `field.field.time`) in every
# format. The mapping is one-to-one.
func prefixedKey(k as string) as string {
    if ($k == "time" or $k == "level" or $k == "msg" or strings.startsWith($k, "field.")) {
        return "field." + $k;
    }
    return $k;
}

# fieldKey is the emitted key of a caller field in the text, logfmt and syslog
# forms: prefixedKey, then made safe to write unquoted.
func fieldKey(k as string) {
    return safeKey(prefixedKey($k));
}

# checkKeys refuses a record two of whose field keys would be written as one
# (`a b` and `a_b` are both `a_b` once made safe), whatever the format, so
# no form silently keeps one value and another both.
func checkKeys(fields as map of string to string) {
    def seen as map of string to string init {};
    for (def k in $fields) {
        def key as string init fieldKey($k);
        if (maps.has($seen, $key)) {
            throw Error{
                kind: "log",
                message: "log: the fields " + json.encode($seen[$key]) + " and " + json.encode($k) +
                    " are both written as the key " + json.encode($key)
            };
        }
        $seen[$key] = $k;
    }
    return null;
}

# messageText is the message as the text and syslog forms write it: as it is,
# with controls escaped, unless it could be read as fields (an `=`) or as a
# quoted value (a `"`, or a backslash beside an escape), when it is quoted the
# way a logfmt value is. A message cannot forge a `user=root` field.
func messageText(message as string) as string {
    if (strings.contains($message, "=") or strings.contains($message, "\"") or
        strings.contains($message, "\\")) {
        return quoteIfNeeded($message);
    }
    return escapeControl($message);
}

# renderText: `<ts> <LEVEL> <message> k=v ...`.
func renderText(
    level as string,
    message as string,
    fields as map of string to string,
    ts as string) {
    def parts as list of string init [
        $ts + " " + strings.upper(escapeControl($level)) + " " + messageText($message)
    ];
    for (def k in $fields) {
        $parts[] = fieldKey($k) + "=" + quoteIfNeeded($fields[$k]);
    }
    return strings.join($parts, " ");
}

# renderLogfmt: `time=<ts> level=<level> msg="..." k=v ...`.
func renderLogfmt(
    level as string,
    message as string,
    fields as map of string to string,
    ts as string) {
    def parts as list of string init [
        "time=" + $ts + " level=" + quoteIfNeeded($level) + " msg=" + quoteIfNeeded($message)
    ];
    for (def k in $fields) {
        $parts[] = fieldKey($k) + "=" + quoteIfNeeded($fields[$k]);
    }
    return strings.join($parts, " ");
}

# escapeHighControls writes DEL and the C1 controls of a JSON text as \u00XX:
# JSON may carry them as they are, but a terminal showing the log would act on
# them. All of them stand inside strings, so the value stays the same.
func escapeHighControls(text as string) {
    if (not regex.matches('[\x7f-\x{9f}]', $text)) {
        return $text;
    }
    def out as string init $text;
    for (def cp in 127..160) {
        def hex as string init io.sprintf("%d|base=16|pad=2|fill=0", $cp);
        $out = strings.replace($out, convert.fromCodepoint($cp), "\\u00" + $hex);
    }
    return $out;
}

# renderJson: a JSON object `{"time":..,"level":..,"msg":..,<fields>}`.
func renderJson(
    level as string,
    message as string,
    fields as map of string to string,
    ts as string) {
    def rec as map of string to string init {};
    $rec["time"] = $ts;
    $rec["level"] = $level;
    $rec["msg"] = $message;
    for (def k in $fields) {
        # A caller field colliding with a reserved key would otherwise overwrite
        # the record's own time/level/msg (defeating level-based alerting);
        # prefix it instead so the value survives without shadowing.
        $rec[prefixedKey($k)] = $fields[$k];
    }
    return escapeHighControls(json.encode($rec));
}

# render produces one record line per the logger's format.
func render(
    logger as Logger,
    level as string,
    message as string,
    fields as map of string to string,
    t as time.Time) {
    def ts as string init time.iso($t);
    if ($logger.format == "json") {
        return renderJson($level, $message, $fields, $ts);
    }
    if ($logger.format == "logfmt") {
        return renderLogfmt($level, $message, $fields, $ts);
    }
    return renderText($level, $message, $fields, $ts);
}

# --- syslog (private) -------------------------------------------------------

# syslogSeverity maps a level to an RFC 5424 severity (crit=2 .. debug=7).
func syslogSeverity(level as string) {
    if ($level == "fatal") {
        return 2;
    }
    if ($level == "error") {
        return 3;
    }
    if ($level == "warn") {
        return 4;
    }
    if ($level == "debug") {
        return 7;
    }
    return 6;
}

# headerField makes a string an RFC 5424 header field: PRINTUSASCII only
# (U+0021-U+007E, so no space can shift the fields after it), each other
# character `_`, at most `maxLen` characters, and "-" (NILVALUE) when empty.
func headerField(v as string, maxLen as int) as string {
    def out as string init regex.replace('[^\x21-\x7e]', $v, "_");
    if (len($out) > $maxLen) {
        $out = $out[0..$maxLen];
    }
    if ($out == "") {
        return "-";
    }
    return $out;
}

# syslogTime is the RFC 5424 TIMESTAMP: TIME-SECFRAC has at most 6 digits, so
# the time is rounded to the microsecond.
func syslogTime(t as time.Time) as string {
    def ns as int init time.unixNanos($t);
    return time.iso(time.fromUnixNanos((($ns + 500) // 1000) * 1000));
}

# syslogLine renders an RFC 5424 line: `<PRI>1 <ts> <host> <app> - - - <msg>`
# (facility 1 = user). Fields ride in the message as logfmt pairs.
func syslogLine(
    logger as Logger,
    level as string,
    message as string,
    fields as map of string to string,
    t as time.Time) {
    def pri as int init 8 + syslogSeverity($level);
    # Every untrusted string entering the datagram has CR / LF escaped so none can
    # inject a second, forged RFC 5424 record (receivers split a UDP payload on
    # LF). Field values already go through quoteIfNeeded; the message, the field
    # keys, and the host / app header fields took the raw path before.
    def host as string init headerField(os.getEnv("HOSTNAME"), 255);
    def app as string init headerField($logger.app, 48);
    def parts as list of string init [messageText($message)];
    for (def k in $fields) {
        $parts[] = fieldKey($k) + "=" + quoteIfNeeded($fields[$k]);
    }
    def msg as string init strings.join($parts, " ");
    def ts as string init syslogTime($t);
    return "<{$pri}>1 {$ts} {$host} {$app} - - - {$msg}";
}

# MAX_DATAGRAM is the most bytes one UDP datagram carries over IPv4 (65,535 less
# the IP and UDP headers); CUT marks a record cut to fit.
def const MAX_DATAGRAM as int init 65507;
def const CUT as string init " [cut]";

# datagram is a syslog line as UTF-8, cut at a character to fit one datagram: a
# longer one could not be sent at all, and the record would be lost.
func datagram(line as string) as bytes {
    def raw as bytes init encoding.encode("utf-8", $line);
    if (len($raw) <= MAX_DATAGRAM) {
        return $raw;
    }
    def end as int init MAX_DATAGRAM - len(CUT);
    while (($raw[$end] & 0xC0) == 0x80) { # inside a character
        $end = $end - 1;
    }
    return binary.concat($raw[..$end], encoding.encode("utf-8", CUT));
}

# sendSyslog opens a fresh UDP socket per record. A persistent socket would need
# mutable module state or a mutable handle on the value-semantic Logger, neither
# of which the module model allows, so this is a documented cost: high-volume
# syslog logging pays one socket setup/teardown syscall pair per line. For hot
# paths, prefer the file or console sink (or batch upstream).
func sendSyslog(logger as Logger, line as string) {
    def sock as net.UDPSocket init net.listenUDP(":0");
    defer net.close($sock); # closed even when the send throws
    net.sendTo($sock, $logger.target, datagram($line));
    return null;
}

# --- emit (private) ---------------------------------------------------------

func emit(logger as Logger, level as string, message as string, fields as map of string to string) {
    def t as time.Time init time.utc();
    if ($logger.sink == "syslog") {
        return sendSyslog($logger, syslogLine($logger, $level, $message, $fields, $t));
    }
    def line as string init render($logger, $level, $message, $fields, $t);
    if ($logger.sink == "stderr") {
        io.eprintf("%s\n", $line);
    } elseif ($logger.sink == "file") {
        fs.appendString($logger.target, $line + "\n");
    } else {
        io.printf("%s\n", $line);
    }
    return null;
}

# --- logging (exported) -----------------------------------------------------

/**
 * Emit a record at an explicit level (skipped if below the logger's level).
 * @param logger {Logger} the logger
 * @param level {string} "debug", "info", "warn", or "error"
 * @param message {string} the log message
 * @param fields {map of string to string} structured key/value fields ({} for none)
 * @throws {Error} kind "log" on an unknown level or an invalid logger (see `Logger`); a
 *   positioned `fs` / `net` error on a sink failure
 */
export func at(
    logger as Logger,
    level as string,
    message as string,
    fields as map of string to string) as null {
    checkLevel("at", $level);
    atLevel($logger, $level, $message, $fields);
}

# atLevel emits at an already checked level (also "fatal", which `at` refuses).
func atLevel(
    logger as Logger,
    level as string,
    message as string,
    fields as map of string to string) {
    checkLogger($logger);
    if (shouldLog($logger, $level)) {
        # Per-call fields win over the persistent ones on a key collision.
        def merged as map of string to string init maps.merge($logger.fields, $fields);
        checkKeys($merged);
        emit($logger, $level, $message, $merged);
    }
    return null;
}

/**
 * Emit a debug record.
 * @param logger {Logger} the logger
 * @param message {string} the log message
 * @param fields {map of string to string} structured fields ({} for none)
 */
export func debug(logger as Logger, message as string, fields as map of string to string) as null {
    at($logger, "debug", $message, $fields);
}

/**
 * Emit an info record.
 * @param logger {Logger} the logger
 * @param message {string} the log message
 * @param fields {map of string to string} structured fields ({} for none)
 */
export func info(logger as Logger, message as string, fields as map of string to string) as null {
    at($logger, "info", $message, $fields);
}

/**
 * Emit a warn record.
 * @param logger {Logger} the logger
 * @param message {string} the log message
 * @param fields {map of string to string} structured fields ({} for none)
 */
export func warn(logger as Logger, message as string, fields as map of string to string) as null {
    at($logger, "warn", $message, $fields);
}

/**
 * Emit an error record.
 * @param logger {Logger} the logger
 * @param message {string} the log message
 * @param fields {map of string to string} structured fields ({} for none)
 */
export func error(logger as Logger, message as string, fields as map of string to string) as null {
    at($logger, "error", $message, $fields);
}

/**
 * Emit a fatal record and then terminate the program with exit code 1. The
 * "fatal" level ranks above every other, so the record is always emitted
 * regardless of the logger's minimum level.
 * @param logger {Logger} the logger
 * @param message {string} the log message
 * @param fields {map of string to string} structured fields ({} for none)
 */
export func fatal(logger as Logger, message as string, fields as map of string to string) as null {
    atLevel($logger, "fatal", $message, $fields);
    exit 1;
}
