# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.31.0

/**
 * Read `.env` configuration files - the `KEY=VALUE` lines that keep secrets and
 * settings out of source - with layered profiles and `${VAR}` interpolation.
 *
 * Single-file primitives: `parse` turns text into a `map of string to string`,
 * `read` parses a file, and `load` parses a file and sets each variable in the
 * process environment (via `os.setEnv`, unconditional override). Layered loaders:
 * `readCascade` / `resolve` / `loadCascade` / `autoload` merge
 * `.env` -> `.env.local` -> `.env.<profile>` -> `.env.<profile>.local` from one
 * explicit directory, later overriding earlier, with a **real OS env var always
 * winning** over a file value (a committed file cannot clobber a deployment
 * secret). The profile comes from `JENNIFER_ENV` (empty = base files only).
 *
 * Values handle `#` comments (whole-line and inline on unquoted values), blank
 * lines, a leading `export`, single-quoted (fully literal) and double-quoted
 * (expand `\n` / `\t` / `\r` / `\"` / `\\`, may span multiple physical lines)
 * values, and
 * `${VAR}` interpolation in unquoted and double-quoted values (backward-reference
 * only: earlier keys -> real OS env -> empty; single quotes never interpolate;
 * no `$(...)` / backtick command substitution). Over `fs` + `strings` + `os` +
 * `path` + `regex` + `maps` + `encoding`; pure `.j`, both binaries.
 *
 * A `.env` file usually holds secrets, so every reading function reads each
 * file with the checks of `fs.readSecretBytes` (a regular file, owned by the
 * caller or root, no group or other permission bits; on a read-only mount
 * only the write bits count) and refuses one that fails them with kind
 * `"dotenv"` before any variable is set. `Options{allowInsecureFiles: true}`
 * reads such a file anyway. `resolveFiles` reads the files `NAME_FILE`
 * variables name (the Docker secrets convention) under the same rules.
 * @module dotenv
 * @note Each file must pass `fs.readSecretBytes`' checks (0600, yours) unless
 *   `allowInsecureFiles`; real env vars win.
 * @example
 * use io;
 * use os;
 * import "dotenv.j" as dotenv;
 * def cfg as map of string to string init dotenv.parse("PORT=8080\n" + 'URL="http://h:${PORT}"');
 * io.printf("%s\n", $cfg["URL"]);            # http://h:8080
 * dotenv.autoload(os.cwd());                  # layered load, real env wins
 */
use fs;
use strings;
use os;
use path;
use regex;
use maps;
use encoding;

/**
 * How the reading functions treat a file others could read or replace.
 * @field allowInsecureFiles {bool} read a file that fails the checks of
 *   `fs.readSecretBytes` (group or other permission bits, another owner)
 *   instead of refusing it
 */
export def struct Options {
    allowInsecureFiles as bool init false
};

# --- value parsing (private) ------------------------------------------------

# fail throws the module's positioned error for a malformed line. A message
# never quotes the line's text: a malformed line is often a secret value.
func fail(lineNo as int, msg as string) {
    throw Error{
        kind: "dotenv",
        message: "dotenv: line {$lineNo}: " + $msg,
        file: "",
        line: $lineNo,
        col: 0
    };
}

# failAt is fail with the 1-based column of the offending character.
func failAt(lineNo as int, col as int, msg as string) {
    throw Error{
        kind: "dotenv",
        message: "dotenv: line {$lineNo}, column {$col}: " + $msg,
        file: "",
        line: $lineNo,
        col: $col
    };
}

# unescape maps the character after a backslash (inside a double-quoted value) to
# its literal: `\n` `\t` `\r` `\"` `\\`. Any other escape is malformed input.
func unescape(c as string, lineNo as int) {
    if ($c == "n") {
        return "\n";
    }
    if ($c == "t") {
        return "\t";
    }
    if ($c == "r") {
        return "\r";
    }
    if ($c == "\"" or $c == "\\") {
        return $c;
    }
    return fail(
        $lineNo,
        "unknown escape in a double-quoted value (known: `\\n` `\\t` `\\r` " +
            "`\\\"` `\\\\`)");
}

# closingDoubleFrom returns the index of the first unescaped `"` in s at or after
# `start`, or -1. A `\"` is an escaped quote, not a close. Escapes never cross a
# physical line (a backslash ending a line is an unknown escape), so each line
# of a multi-line value is scanned on its own, once.
func closingDoubleFrom(s as string, start as int) {
    if (not strings.contains($s, "\\")) {
        return strings.indexOf($s, "\"", $start);
    }
    def cs as list of string init strings.chars($s);
    def i as int init $start;
    def n as int init len($cs);
    while ($i < $n) {
        def ch as string init $cs[$i];
        if ($ch == "\\" and $i + 1 < $n) {
            $i = $i + 2;
            continue;
        }
        if ($ch == "\"") {
            return $i;
        }
        $i = $i + 1;
    }
    return -1;
}

# closingDoubleIndex is closingDoubleFrom for a value that opens with `"` at
# index 0: the closing quote's index, or -1 when the value spans more lines.
func closingDoubleIndex(s as string) {
    return closingDoubleFrom($s, 1);
}

# unquoteDouble reads a double-quoted value from index 1, expanding escapes, and
# stops at the first unescaped closing quote. Embedded real newlines (a multi-line
# value) are ordinary characters and pass through. `lineNo` positions an error.
func unquoteDouble(v as string, lineNo as int) {
    if (not strings.contains($v, "\\")) {
        def close as int init strings.indexOf($v, "\"", 1);
        if ($close < 0) {
            fail($lineNo, "unterminated double-quoted value");
        }
        return $v[1..$close];
    }
    def out as list of string init [];
    def cs as list of string init strings.chars($v);
    def i as int init 1;
    def n as int init len($cs);
    while ($i < $n) {
        def ch as string init $cs[$i];
        if ($ch == "\"") {
            return strings.join($out, "");
        }
        if ($ch == "\\") {
            if ($i + 1 >= $n) {
                fail($lineNo, "a double-quoted value ends in a backslash");
            }
            $out[] = unescape($cs[$i + 1], $lineNo);
            $i = $i + 2;
        } else {
            $out[] = $ch;
            $i = $i + 1;
        }
    }
    return fail($lineNo, "unterminated double-quoted value");
}

# unquoteSingle reads a single-quoted value literally (no escapes, no
# interpolation) up to the next quote; an unterminated one is an error.
func unquoteSingle(v as string, lineNo as int, lineText as string) {
    def rest as string init $v[1..];
    def close as int init strings.indexOf($rest, "'");
    if ($close < 0) {
        fail($lineNo, "unterminated single-quoted value");
    }
    checkAfterQuote($rest[$close + 1..], $lineNo, $lineText);
    return $rest[..$close];
}

# checkAfterQuote accepts what follows a closing quote on its line: nothing, or
# whitespace and a `#` comment. Anything else is malformed, not silently dropped.
# `rest` ends where `lineText` (the physical line) does, but for trailing white
# space, which places the column; the text itself stays out of the message.
func checkAfterQuote(rest as string, lineNo as int, lineText as string) {
    def t as string init strings.trim($rest);
    def spaced as bool init len($rest) > len(strings.trimLeft($rest));
    if (len($t) == 0 or (strings.startsWith($t, "#") and $spaced)) {
        return null;
    }
    def col as int init len(strings.trimRight($lineText)) - len($t) + 1;
    return failAt($lineNo, $col, "unexpected text after the closing quote");
}

# stripInlineComment drops an unquoted value's trailing ` #...` comment.
func stripInlineComment(v as string) {
    def idx as int init strings.indexOf($v, " #");
    if ($idx < 0) {
        return $v;
    }
    return strings.trim($v[..$idx]);
}

# resolveVar looks a `${VAR}` reference up: an earlier-parsed key wins, then the
# real OS environment, then the empty string (os.getEnv returns "" when unset).
func resolveVar(name as string, acc as map of string to string) {
    if (maps.has($acc, $name)) {
        return $acc[$name];
    }
    return os.getEnv($name);
}

# MAX_EXPANSION caps the characters `${VAR}` references insert into the values
# of one parse (one file): 16 MiB. Each reference can copy a value that itself
# holds earlier references, so a few lines of `B=${A}${A}` double the text each
# time; past the cap the parse throws kind "limit" instead.
def const MAX_EXPANSION as int init 16777216;

# Expansion is an interpolated value and how many characters its references
# inserted, which the caller charges against MAX_EXPANSION.
def struct Expansion {
    text as string,
    inserted as int
};

# interpolate expands `${VAR}` references in a value, with the whole
# MAX_EXPANSION budget (see expand).
func interpolate(value as string, acc as map of string to string) {
    return expand($value, $acc, MAX_EXPANSION, 0).text;
}

# expand expands `${VAR}` references in a value. VAR must be a valid env name
# (a malformed `${...}` is kept literal). Backward-reference only - it resolves
# against `acc` (the keys parsed so far, this file plus earlier cascade files) and
# the real OS env, so a reference to a not-yet-defined key yields "" and cycles are
# impossible. A lone `$` (or `$(` / backtick) is a plain character: there is no
# command substitution, by design. The references may insert at most `budget`
# characters, else kind "limit". The text is cut at each `${` with one native
# search per piece, so a value is scanned once (an unclosed `${` ends the
# references: no `}` follows it, so none follows a later one either).
func expand(value as string, acc as map of string to string, budget as int, lineNo as int) {
    if (not strings.contains($value, "$\{")) {
        return Expansion{text: $value, inserted: 0};
    }
    def out as list of string init [];
    def inserted as int init 0;
    def pieces as list of string init strings.split($value, "$\{");
    $out[] = $pieces[0];
    def k as int init 1;
    while ($k < len($pieces)) {
        def piece as string init $pieces[$k];
        def close as int init strings.indexOf($piece, '}');
        if ($close < 0) {
            # no `}` after this `${`: the rest of the value is literal
            $out[] = "$\{" + strings.join($pieces[$k..], "$\{");
            break;
        }
        def name as string init $piece[..$close];
        if (validEnvName($name)) {
            def val as string init resolveVar($name, $acc);
            $inserted = $inserted + len($val);
            if ($inserted > $budget) {
                throw Error{
                    kind: "limit",
                    message: "dotenv: line {$lineNo}: `$\{VAR\}` expansion exceeds " +
                        "{MAX_EXPANSION} characters"
                };
            }
            $out[] = $val;
        } else {
            # Not a valid reference - keep the whole `${...}` literal.
            $out[] = "$\{" + $piece[..$close + 1];
        }
        $out[] = $piece[$close + 1..];
        $k = $k + 1;
    }
    return Expansion{text: strings.join($out, ""), inserted: $inserted};
}

# parseValueInterp turns the (already-trimmed) text after `=` into the value:
# double-quoted (escapes + interpolation), single-quoted (fully literal), or a
# bare token (inline comment stripped, then interpolation).
func parseValueInterp(
    v as string,
    acc as map of string to string,
    lineNo as int,
    budget as int,
    lineText as string) {
    if (len($v) == 0) {
        return Expansion{text: "", inserted: 0};
    }
    def first as string init $v[..1];
    if ($first == "\"") {
        def close as int init closingDoubleIndex($v);
        if ($close < 0) {
            fail($lineNo, "unterminated double-quoted value");
        }
        checkAfterQuote($v[$close + 1..], $lineNo, $lineText);
        return expand(unquoteDouble($v, $lineNo), $acc, $budget, $lineNo);
    }
    if ($first == "'") {
        return Expansion{text: unquoteSingle($v, $lineNo, $lineText), inserted: 0};
    }
    return expand(stripInlineComment($v), $acc, $budget, $lineNo);
}

# parseValue is the back-compatible single-value parser: trim, then parse with no
# interpolation base (a `${VAR}` still consults the real OS env).
func parseValue(raw as string) {
    def empty as map of string to string init {};
    def v as string init strings.trim($raw);
    return parseValueInterp($v, $empty, 0, MAX_EXPANSION, $v).text;
}

# validEnvName reports whether name is a POSIX-shaped environment variable name:
# a letter or `_`, then letters, digits, or `_`. A malformed key reaching
# os.setEnv could set the process environment in surprising ways.
func validEnvName(name as string) {
    return regex.matches('^[A-Za-z_][A-Za-z0-9_]*$', $name);
}

# validKey reports whether a parsed key has the shape parse accepts: a letter or
# `_`, then letters, digits, `_` or `.` (a dotted name such as `app.port` is a
# key, `FOO BAR` or `A-B` is not). load / loadCascade still need validEnvName.
func validKey(name as string) {
    return regex.matches('^[A-Za-z_][A-Za-z0-9_.]*$', $name);
}

# validProfile reports whether a profile label is safe to splice into a
# `.env.<profile>` filename. The strict shape (letters, digits, `_`, `-`, 1-64
# chars) blocks path traversal - a `JENNIFER_ENV` from an untrusted upstream
# cannot become `../../etc/x` or `prod/../y`. path.base is not a sanitizer, so
# this is validated up front.
func validProfile(name as string) {
    return regex.matches('^[A-Za-z0-9_-]{1,64}$', $name);
}

# --- single-file API (exported) ---------------------------------------------

/**
 * Parse `.env` text into a map. Blank lines and `#` comment lines are skipped, a
 * leading `export` is stripped, and each `KEY=VALUE` becomes an entry (later
 * duplicates win). Double-quoted values may span multiple physical lines;
 * `${VAR}` references are interpolated (earlier keys -> real OS env -> "").
 * @param text {string} the `.env` file contents
 * @return {map of string to string} the parsed variables
 * @throws {Error} kind "dotenv" (positioned at the line) on a malformed line: no
 *   `=`, an empty key or one that is not `[A-Za-z_][A-Za-z0-9_.]*`, an
 *   unterminated quote, text after a closing quote, or an unknown escape in a
 *   double-quoted value; kind "limit" when `${VAR}` references insert more than
 *   16777216 characters
 */
export func parse(text as string) as map of string to string {
    def empty as map of string to string init {};
    return parseWithBase($text, $empty);
}

# closingLine returns the index of the line that closes the multi-line
# double-quoted value opened on line `i`, or throws when none does.
func closingLine(lines as list of string, i as int, key as string) {
    def j as int init $i + 1;
    while ($j < len($lines)) {
        if (closingDoubleFrom($lines[$j], 0) >= 0) {
            return $j;
        }
        $j = $j + 1;
    }
    return fail($i + 1, "unterminated double-quoted value for key `" + $key + "`");
}

# parseWithBase is parse with a starting map (earlier cascade files), so a
# `${VAR}` in a later file resolves against the keys already loaded. The returned
# map is `base` overlaid by this text's keys (later wins). Interpolation is
# backward-reference: each value sees only the keys parsed before it.
func parseWithBase(text as string, base as map of string to string) {
    def out as map of string to string init $base;
    def lines as list of string init strings.split($text, "\n");
    def budget as int init MAX_EXPANSION;
    def i as int init 0;
    def n as int init len($lines);
    # A CRLF line ending is a line ending: drop the one `\r` before each `\n`
    # (and at the end of the text). A `\r` anywhere else is part of the line.
    while ($i < $n) {
        $lines[$i] = strings.trimSuffix($lines[$i], "\r");
        $i = $i + 1;
    }
    $i = 0;
    while ($i < $n) {
        def line as string init strings.trim($lines[$i]);
        if (len($line) == 0 or strings.startsWith($line, "#")) {
            $i = $i + 1;
            continue;
        }
        if (strings.startsWith($line, "export ")) {
            $line = strings.trim($line[7..]);
        }
        def lineNo as int init $i + 1;
        def eq as int init strings.indexOf($line, "=");
        if ($eq < 0) {
            fail($lineNo, "expected KEY=VALUE, found no `=`");
        }
        def key as string init strings.trim($line[..$eq]);
        if (len($key) == 0) {
            fail($lineNo, "empty key before `=`");
        }
        if (not validKey($key)) {
            failAt(
                $lineNo,
                strings.indexOf($lines[$i], $key) + 1,
                "invalid key (letters, digits, `_` or `.`, not starting with a digit or `.`)");
        }
        # the value as it stands on its line: its white space counts inside a
        # quote that stays open, and before a `#`
        def onLine as string init $lines[$i][strings.indexOf($lines[$i], "=") + 1..];
        def tv as string init strings.trim($onLine);
        if (strings.startsWith($tv, "#") and regex.matches('^\s', $onLine)) {
            $tv = ""; # only a comment follows the `=`
        }
        # A double-quoted value with no closing quote on this line spans further
        # physical lines: collect them (real newlines and all) until the close.
        # Each new line is scanned once, so a long value stays linear.
        if (len($tv) > 0 and strings.startsWith($tv, "\"") and closingDoubleIndex($tv) < 0) {
            def j as int init closingLine($lines, $i, $key);
            def closeAt as int init closingDoubleFrom($lines[$j], 0);
            def parts as list of string init [strings.trimLeft($onLine)];
            for (def k in $i + 1..$j + 1) {
                $parts[] = $lines[$k];
            }
            checkAfterQuote($lines[$j][$closeAt + 1..], $j + 1, $lines[$j]);
            def ex as Expansion init expand(
                unquoteDouble(strings.join($parts, "\n"), $lineNo),
                $out,
                $budget,
                $lineNo);
            $budget = $budget - $ex.inserted;
            $out[$key] = $ex.text;
            $i = $j + 1;
            continue;
        }
        def ex as Expansion init parseValueInterp($tv, $out, $lineNo, $budget, $lines[$i]);
        $budget = $budget - $ex.inserted;
        $out[$key] = $ex.text;
        $i = $i + 1;
    }
    return $out;
}

# readEnvFile is the text of one file, read with the checks of
# fs.readSecretBytes unless the options opt out. readSecretBytes throws kind
# "fs" only for a refusal, which becomes a "dotenv" error; it names the opt-out
# only for a regular file (a permission or owner refusal), since no option reads
# a directory or a device. A file that is not UTF-8 is a "dotenv" error too. A
# missing file, "limit" and the other kinds pass on.
func readEnvFile(p as string, opts as Options) {
    if ($opts.allowInsecureFiles) {
        return envText(fs.readBytes($p), $p);
    }
    def data as bytes;
    try {
        $data = fs.readSecretBytes($p);
    } catch (e) {
        if ($e.kind == "fs") {
            def hint as string init "";
            if (fs.isFile($p)) {
                $hint = '; or read it anyway with dotenv.Options{allowInsecureFiles: true}';
            }
            throw Error{
                kind: "dotenv",
                message: "dotenv: " + $e.message + $hint,
                file: "",
                line: 0,
                col: 0
            };
        }
        throw $e;
    }
    return envText($data, $p);
}

# envText is the text of a file's bytes.
func envText(data as bytes, p as string) {
    try {
        return encoding.decode("utf-8", $data);
    } catch (e) {
        if ($e.kind != "encoding") {
            throw $e;
        }
        throw Error{
            kind: "dotenv",
            message: "dotenv: " + $p + " is not UTF-8 text",
            file: "",
            line: 0,
            col: 0
        };
    }
}

/**
 * Read and parse a `.env` file, without touching the environment.
 * @param path {string} the file path
 * @param opts? {Options} `allowInsecureFiles` reads a file others could read
 * @return {map of string to string} the parsed variables
 * @throws {Error} kind "dotenv" when the file fails the checks of `fs.readSecretBytes`
 * @throws {Error} on a filesystem error, or invalid UTF-8 (kind "dotenv")
 */
export func read(path as string, opts? as Options) as map of string to string {
    return parse(readEnvFile($path, $opts));
}

# checkEnv refuses a map os.setEnv would not take in full, before anything is
# set: a key that is no environment name, or a value holding a NUL.
func checkEnv(vars as map of string to string, who as string) {
    for (def key in $vars) {
        if (not validEnvName($key)) {
            throw Error{
                kind: "dotenv",
                message: "dotenv.{$who}: invalid environment variable name (must be " +
                    "letters/digits/`_`, not starting with a digit): " +
                    $key
            };
        }
        if (strings.contains($vars[$key], "\0")) {
            throw Error{
                kind: "dotenv",
                message: "dotenv.{$who}: the value of " + $key + " holds a NUL character"
            };
        }
    }
}

/**
 * Read a `.env` file and set each variable in the process environment (via
 * `os.setEnv`, **unconditional override**), returning the parsed map. This is the
 * low-level primitive; for a real-env-wins layered load use `loadCascade` /
 * `autoload`.
 * @param path {string} the file path
 * @param opts? {Options} `allowInsecureFiles` reads a file others could read
 * @return {map of string to string} the variables that were set
 * @throws {Error} on a filesystem error, or an invalid variable name or value (kind
 *   "dotenv"); nothing is set then
 */
export func load(path as string, opts? as Options) as map of string to string {
    def vars as map of string to string init read($path, $opts);
    checkEnv($vars, "load");
    for (def key in $vars) {
        os.setEnv($key, $vars[$key]);
    }
    return $vars;
}

# --- layered / cascade API (exported) ---------------------------------------

# cascadeFiles is the ordered layer list for a profile (later overrides earlier):
# base files always, then the two profile files when a profile is set.
func cascadeFiles(profile as string) {
    def files as list of string init [".env", ".env.local"];
    if (len($profile) > 0) {
        $files[] = ".env." + $profile;
        $files[] = ".env." + $profile + ".local";
    }
    return $files;
}

/**
 * Merge the `.env` layers from one directory into a map, **without touching the
 * environment**. Reads, later overriding earlier and skipping absent files:
 * `.env` -> `.env.local` -> `.env.<profile>` -> `.env.<profile>.local`. A `${VAR}`
 * in a later file resolves against keys from earlier files. An empty `profile`
 * loads only the base files (there is no `.env.default`).
 * @param dir {string} the single base directory (no search / no walk-up)
 * @param profile {string} the profile label, or "" for base files only
 * @return {map of string to string} the merged file variables
 * @param opts? {Options} `allowInsecureFiles` reads a file others could read
 * @throws {Error} kind "dotenv" on an invalid profile label or a layer that
 *   fails the checks of `fs.readSecretBytes`; an absent layer is skipped (not
 *   an error) but an unreadable one raises the filesystem error
 */
export func readCascade(
    dir as string,
    profile as string,
    opts? as Options) as map of string to string {
    if (len($profile) > 0 and not validProfile($profile)) {
        throw Error{
            kind: "dotenv",
            message: "dotenv: invalid profile name (must match [A-Za-z0-9_-] and be 1-64 chars): " +
                $profile
        };
    }
    def acc as map of string to string init {};
    for (def name in cascadeFiles($profile)) {
        def p as string init path.join($dir, $name);
        if (fs.exists($p)) {
            $acc = parseWithBase(readEnvFile($p, $opts), $acc);
        }
    }
    return $acc;
}

/**
 * The **effective** configuration map: `readCascade` overlaid by the real OS
 * environment, so a real env var always wins over a file value. The result holds
 * exactly the file map's keys (each taking the OS-env value when that variable is
 * set), for a program that reads a config map instead of calling `os.getEnv`.
 * Touches nothing in the environment. A variable that is set in the environment
 * wins even when it is set to the **empty string** (`FOO=`, as Docker and
 * Compose pass it); only an unset variable takes the file value.
 * @param dir {string} the base directory
 * @param profile {string} the profile label, or "" for base files only
 * @param opts? {Options} `allowInsecureFiles` reads a file others could read
 * @return {map of string to string} the effective values (real env wins)
 */
export func resolve(dir as string, profile as string, opts? as Options) as map of string to string {
    def m as map of string to string init readCascade($dir, $profile, $opts);
    def out as map of string to string init {};
    for (def key in $m) {
        if (os.hasEnv($key)) {
            $out[$key] = os.getEnv($key);
        } else {
            $out[$key] = $m[$key];
        }
    }
    return $out;
}

/**
 * Merge the `.env` layers (`readCascade`) then `os.setEnv` each variable **only
 * when it is not already set** in the real environment - a real env var is never
 * clobbered by a committed file. A variable set to the **empty string** is set,
 * and keeps its empty value; unset it (`os.unsetEnv`) to let the file fill it. Returns the
 * file map (all keys, whether or not they were set). To force-override instead,
 * use `readCascade` + your own `os.setEnv` loop.
 * @param dir {string} the base directory
 * @param profile {string} the profile label, or "" for base files only
 * @param opts? {Options} `allowInsecureFiles` reads a file others could read
 * @return {map of string to string} the merged file variables
 * @throws {Error} kind "dotenv" on an invalid profile label or variable name,
 *   or a layer that fails the checks of `fs.readSecretBytes`
 */
export func loadCascade(
    dir as string,
    profile as string,
    opts? as Options) as map of string to string {
    def m as map of string to string init readCascade($dir, $profile, $opts);
    checkEnv($m, "loadCascade");
    for (def key in $m) {
        if (not os.hasEnv($key)) {
            os.setEnv($key, $m[$key]);
        }
    }
    return $m;
}

/**
 * Convenience: `loadCascade(dir, JENNIFER_ENV)` - the layered, real-env-wins load
 * with the profile taken from the `JENNIFER_ENV` environment variable (empty =
 * base files only). The one env var this module reads to pick a profile.
 * @param dir {string} the base directory (usually `os.cwd()`)
 * @param opts? {Options} `allowInsecureFiles` reads a file others could read
 * @return {map of string to string} the merged file variables
 * @throws {Error} kind "dotenv" on an invalid profile label or variable name,
 *   or a layer that fails the checks of `fs.readSecretBytes`
 */
export func autoload(dir as string, opts? as Options) as map of string to string {
    return loadCascade($dir, os.getEnv("JENNIFER_ENV"), $opts);
}

/**
 * Replace each `NAME_FILE` variable by `NAME` holding the content of the file
 * it names: the Docker / Compose secrets convention (`DB_PASSWORD_FILE=
 * /run/secrets/db`). The file is read with the checks of `fs.readSecretBytes`
 * unless the options opt out, and one trailing newline (`\n` or `\r\n`, as
 * `echo` and most editors leave) is dropped. Other variables pass through.
 * @param env {map of string to string} the variables, from `resolve` or
 *   `readCascade`
 * @param opts? {Options} `allowInsecureFiles` reads a file others could read
 * @return {map of string to string} the variables with each `NAME_FILE`
 *   replaced by `NAME`
 * @throws {Error} kind "dotenv" when `NAME` and `NAME_FILE` are both set, the file cannot
 *   be read or is not UTF-8, or it fails the checks of `fs.readSecretBytes`
 */
export func resolveFiles(
    env as map of string to string,
    opts? as Options) as map of string to string {
    def out as map of string to string init {};
    for (def key in $env) {
        if (len($key) <= 5 or not strings.endsWith($key, "_FILE")) {
            $out[$key] = $env[$key];
            continue;
        }
        def name as string init $key[0..len($key) - 5];
        if (maps.has($env, $name)) {
            throw Error{
                kind: "dotenv",
                message: "dotenv.resolveFiles: both " + $name + " and " + $key +
                    " are set; set one",
                file: "",
                line: 0,
                col: 0
            };
        }
        def text as string;
        try {
            $text = readEnvFile($env[$key], $opts);
        } catch (e) {
            if ($e.kind == "runtime" or $e.kind == "dotenv") {
                throw Error{
                    kind: "dotenv",
                    message: "dotenv.resolveFiles: " + $key + ": " +
                        strings.trimPrefix($e.message, "dotenv: "),
                    file: "",
                    line: 0,
                    col: 0
                };
            }
            throw $e;
        }
        if (strings.endsWith($text, "\r\n")) {
            $text = strings.trimSuffix($text, "\r\n");
        } else {
            $text = strings.trimSuffix($text, "\n");
        }
        $out[$name] = $text;
    }
    return $out;
}
