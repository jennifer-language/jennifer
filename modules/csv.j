# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.31.0

# A hand-rolled quoting-aware scanner: its record engine legitimately runs past
# the L201 statement-count limit. Every other lint check stays active.
# lint-disable-file: L201

/**
 * RFC 4180 comma-separated values: parse text into rows of fields and format
 * rows back into text. Pure Jennifer - no Go, no system library. The delimiter
 * is configurable, so the same code reads and writes TSV and other
 * single-character-separated formats. Parsing is strict: a quote inside an
 * unquoted field, text after a closing quote, an unclosed quote and records of
 * different widths are `csv` errors. Records separate on CRLF, LF or a bare CR.
 * format() quotes a field with `"` when it contains the delimiter, a quote or a
 * line break, doubles an embedded quote, and joins records with CRLF without a
 * trailing line break, so parse(format(rows)) returns the rows.
 * @module csv
 * @note `formatSafe` / `writeRowSafe` defuse spreadsheet formulas in untrusted
 *   cells.
 * @example
 * import "csv.j" as csv;
 * def rows as list of list of string init csv.parse("a,b\n1,\"x,y\"");
 * def recs as list of map of string to string init csv.toRecords($rows);
 */
use channel;
use encoding;
use fs;
use json;
use lists;
use maps;
use strings;

/**
 * The largest record the streaming reader frames, in UTF-8 bytes (16 MiB),
 * its line breaks inside quoted fields included; a comment line counts too. A
 * larger one is a kind `"limit"` error and stops the reader.
 */
export def const MAX_RECORD_BYTES as int init 16777216;

/**
 * The most fields a table built by `fromJson` may have, the header row and the
 * empty fields of missing keys included (10,000,000). A larger one is a kind
 * `"limit"` error: objects that share no keys make a table that grows with the
 * square of their number.
 */
export def const MAX_JSON_FIELDS as int init 10000000;

# fail throws a catchable csv error.
func fail(msg as string) {
    throw Error{kind: "csv", message: "csv: " + $msg};
}

# checkWidth rejects a Dialect width other than -1 (any), 0 (the first
# record's) or a field count.
func checkWidth(width as int) {
    if ($width < -1) {
        fail("the width must be -1, 0 or a field count, got {$width}");
    }
}

# checkWidths fails on the first record whose field count differs from the
# expected one: `width` fields, the first record's when `width` is 0, any when
# it is -1.
func checkWidths(rows as list of list of string, width as int) {
    if ($width < 0 or len($rows) == 0) {
        return null;
    }
    def want as int init $width;
    if ($want == 0) {
        $want = len($rows[0]);
    }
    def n as int init 0;
    for (def row in $rows) {
        $n = $n + 1;
        def got as int init len($row);
        if ($got != $want) {
            fail("record {$n} has {$got} fields, expected {$want}");
        }
    }
    return null;
}

# checkChars rejects a delimiter or quote that is not exactly one character, is
# a line break, or is the same as the other: none of those can delimit fields.
func checkChars(delim as string, quote as string) {
    if (len($delim) != 1 or $delim == "\n" or $delim == "\r") {
        fail("the delimiter must be one character other than a line break, got '" + $delim + "'");
    }
    if (len($quote) != 1 or $quote == "\n" or $quote == "\r" or $quote == $delim) {
        fail("the quote must be one character other than a line break and the delimiter");
    }
}

# checkDialect rejects a dialect no record can be read or written under: a bad
# delimiter or quote, a bad width, or a comment prefix holding the delimiter,
# the quote or a line break. Without those three a formatted record starts with
# the prefix only when its first field does, which formatting quotes.
func checkDialect(d as Dialect) {
    checkChars($d.delimiter, $d.quote);
    checkWidth($d.width);
    def c as string init $d.comment;
    if (strings.contains($c, $d.delimiter) or strings.contains($c, $d.quote) or
        strings.contains($c, "\n") or strings.contains($c, "\r")) {
        fail("the comment prefix must not hold the delimiter, the quote or a line break");
    }
}

# --- parse (exported) ----------------------------------------------

/**
 * Parse CSV text and return its rows, each a list of string fields: standard
 * comma-delimited CSV, or under a Dialect (delimiter and quote, comment-line
 * skipping, trimming, the record width). A quoted field may hold the
 * delimiter, line breaks and doubled quotes, and keeps its content verbatim; a
 * blank line is a record with one empty field; an empty input yields no rows.
 * By default every record must have as many fields as the first.
 * @param s {string} the CSV text to parse
 * @param d? {Dialect} the dialect; left out, comma-delimited with the defaults
 * @return {list of list of string} the parsed rows of fields
 * @throws {Error} kind `"csv"` on a bad dialect, malformed quoting (with its
 *   line and column) or a record of the wrong width
 * @example
 * def rows as list of list of string init csv.parse("a,b\n1,2");
 * def tsv as list of list of string init csv.parse("a\tb", csv.dialect("\t"));
 */
export func parse(s as string, d? as Dialect) as list of list of string {
    return parseCore($s, $d);
}

# --- format (exported) ---------------------------------------------

/**
 * Join rows into CSV text, quoting each field as needed: standard
 * comma-delimited CSV, or under a Dialect (delimiter, quote, width). Records
 * are separated by CRLF (RFC 4180) with no trailing line break. A record that
 * is one empty field is written `""`, so it reads back as a record. A field
 * that trimming would change and a first field starting with the comment
 * prefix are quoted, so `parse` with the same dialect returns the rows. By
 * default every row must have as many fields as the first, and at least one;
 * no rows give "".
 *
 * **Not safe for a spreadsheet target.** A field beginning `= + - @` (or a tab /
 * CR) is a formula that Excel / Google Sheets will execute on open (CWE-1236). If
 * the output is opened as a spreadsheet, use `formatSafe`, which neutralises
 * such fields.
 * @param rows {list of list of string} the rows of fields to format
 * @param d? {Dialect} the dialect; left out, comma-delimited with the defaults
 * @return {string} the formatted text
 * @throws {Error} kind `"csv"` on a bad dialect, a row with no fields, or a row
 *   of the wrong width
 */
export func format(rows as list of list of string, d? as Dialect) as string {
    return formatCore($rows, $d);
}

# --- header records (exported) -------------------------------------

# checkHeader fails on a header that names a column twice, and returns its
# names as a set.
func checkHeader(header as list of string) {
    def seen as map of string to bool init {};
    for (def name in $header) {
        if (maps.has($seen, $name)) {
            fail("the header names the column '{$name}' twice");
        }
        $seen[$name] = true;
    }
    return $seen;
}

/**
 * Treat the first row as a header and map each later row into a
 * `map of string to string` keyed by the header names. An empty input yields
 * no records.
 * @param rows {list of list of string} the rows, with the first as the header
 * @return {list of map of string to string} one record per non-header row
 * @throws {Error} kind `"csv"` when the header names a column twice or a row
 *   does not have one field per header name
 */
export func toRecords(rows as list of list of string) as list of map of string to string {
    def records as list of map of string to string init [];
    if (len($rows) == 0) {
        return $records;
    }
    def header as list of string init $rows[0];
    checkHeader($header);
    def r as int init 1;
    while ($r < len($rows)) {
        def row as list of string init $rows[$r];
        def got as int init len($row);
        def want as int init len($header);
        if ($got != $want) {
            fail("row {$r + 1} has {$got} fields, the header has {$want}");
        }
        def rec as map of string to string init {};
        for (def c in 0..len($header)) {
            $rec[$header[$c]] = $row[$c];
        }
        $records[] = $rec;
        $r = $r + 1;
    }
    return $records;
}

/**
 * The inverse of toRecords: emit the header row followed by one row per record,
 * taking fields in header order. The explicit header fixes the column order,
 * which map iteration does not.
 * @param header {list of string} the column names, in output order
 * @param records {list of map of string to string} the records to emit
 * @return {list of list of string} the header row followed by one row per record
 * @throws {Error} kind `"csv"` when the header names a column twice, or a
 *   record lacks a header key or has a key the header does not name
 */
export func fromRecords(
    header as list of string,
    records as list of map of string to string) as list of list of string { # lint-disable: L203
    def known as map of string to bool init checkHeader($header);
    def rows as list of list of string init [];
    $rows[] = $header;
    def n as int init 0;
    for (def rec in $records) {
        $n = $n + 1;
        for (def key in maps.keys($rec)) {
            if (not maps.has($known, $key)) {
                fail("record {$n} has the key '{$key}', which the header does not name");
            }
        }
        def row as list of string init [];
        for (def col in $header) {
            if (not maps.has($rec, $col)) {
                fail("record {$n} has no '{$col}' key");
            }
            $row[] = $rec[$col];
        }
        $rows[] = $row;
    }
    return $rows;
}

# --- JSON records (exported) -----------------------------------------

# jsonPtr escapes a member name for a JSON Pointer (RFC 6901).
func jsonPtr(name as string) as string {
    return "/" + strings.replace(strings.replace($name, "~", "~0"), "/", "~1");
}

# jsonField writes the member at `ptr` of an object as a field: a string as it
# is, a number or boolean as json.encode writes it, null as "". `where` names
# it in a message.
func jsonField(obj as json.Value, ptr as string, where as string) as string {
    def t as string init json.typeOf($obj, $ptr);
    if ($t == "string") {
        return json.asString($obj, $ptr);
    }
    if ($t == "null") {
        return "";
    }
    if ($t != "int" and $t != "float" and $t != "bool") {
        fail($where + " is " + $t + ", which a field cannot hold");
    }
    return json.encode(json.get($obj, $ptr));
}

# checkNewKey refuses a key fromJson has not seen as a column: one the header
# does not name, or an empty one.
func checkNewKey(key as string, i as int, fixed as bool) {
    if ($fixed) {
        fail("element {$i} has the key '{$key}', which the header does not name");
    }
    if ($key == "") {
        fail("element {$i} has an empty key, which cannot name a column");
    }
}

# checkFields refuses a table of `rows` rows and `cols` columns over
# MAX_JSON_FIELDS.
func checkFields(rows as int, cols as int) {
    if ($cols > MAX_JSON_FIELDS // $rows) {
        throw Error{
            kind: "limit",
            message: "csv: {$rows} rows of {$cols} columns are over {MAX_JSON_FIELDS} fields"
        };
    }
}

/**
 * A JSON list of objects as rows, the header first: one row per object, one
 * column per key. A string goes in as it is, a number or boolean as
 * `json.encode` writes it (`3`, `1.5`, `true`; `1e300` becomes `1e+300`), and
 * null or a missing key as an empty field. With an explicit header and no
 * objects the result is `[header]`; with `[]` and no objects it is `[]`, which
 * `format` writes as "". Pair with `formatSafe` for a file a spreadsheet
 * opens.
 * @param v {json.Value} a list of objects
 * @param header {list of string} the columns, in order; `[]` takes every key,
 *   in the order first seen
 * @return {list of list of string} the header row, then one row per object
 * @throws {Error} kind `"csv"` when `v` is not a list of objects, a value is an
 *   object or a list, an object has a key the header does not name, a column
 *   name is empty, the header names a column twice, or the objects have no
 *   keys at all (no column to write); kind `"limit"` when the table would have
 *   more than `MAX_JSON_FIELDS` fields
 * @example
 * def rows as list of list of string init csv.fromJson(json.decode('[{"a": 1, "b": "x"}]'), []);
 */
export func fromJson(v as json.Value, header as list of string) as list of list of string {
    if (json.typeOf($v) != "list") {
        fail("fromJson takes a list of objects, got " + json.typeOf($v));
    }
    def index as map of string to int init {}; # column name -> position
    def cols as list of string init [];
    def ptrs as list of string init [];
    for (def name in $header) {
        if ($name == "") {
            fail("the header has an empty column name");
        }
        if (maps.has($index, $name)) {
            fail("the header names the column '{$name}' twice");
        }
        $index[$name] = len($cols);
        $cols[] = $name;
        $ptrs[] = jsonPtr($name);
    }
    def fixed as bool init len($header) > 0;
    def n as int init json.length($v);
    checkFields($n + 1, len($cols));
    def rows as list of list of string init [[]]; # the header goes in at the end
    for (def i as int init 0; $i < $n; $i = $i + 1) {
        def obj as json.Value init json.get($v, "/{$i}");
        def t as string init json.typeOf($obj);
        if ($t != "map") {
            fail("element {$i} is {$t}, not an object");
        }
        def row as list of string init lists.replicate([""], len($cols));
        for (def key in json.keys($obj)) {
            if (not maps.has($index, $key)) {
                checkNewKey($key, $i, $fixed);
                checkFields($n + 1, len($cols) + 1);
                $index[$key] = len($cols);
                $cols[] = $key;
                $ptrs[] = jsonPtr($key);
                $row[] = "";
            }
            def c as int init $index[$key];
            $row[$c] = jsonField($obj, $ptrs[$c], "element {$i}, key '{$key}',");
        }
        $rows[] = $row;
    }
    def width as int init len($cols);
    if ($width == 0) {
        if ($n > 0) {
            fail("the objects have no keys, so there is no column to write");
        }
        return [];
    }
    for (def r as int init 1; $r < len($rows); $r = $r + 1) {
        def missing as int init $width - len($rows[$r]);
        if ($missing > 0) { # keys first seen in a later object
            $rows[$r] = lists.concat($rows[$r], lists.replicate([""], $missing));
        }
    }
    $rows[0] = $cols;
    return $rows;
}

/**
 * Rows, the first a header, as a JSON list of objects: one object per later
 * row, its keys the header names. Every value is a string; nothing is guessed
 * (`007` stays `"007"`), so a caller converts the columns it knows. The
 * inverse of `fromJson` for string values.
 * @param rows {list of list of string} the rows, the first the header
 * @return {json.Value} a list of objects (empty for no rows or a header alone)
 * @throws {Error} kind `"csv"` when the header names a column twice or has an
 *   empty name, or a row does not have one field per header name
 * @example
 * def users as json.Value init csv.toJson(csv.parse("name,age\nada,36"));
 */
export func toJson(rows as list of list of string) as json.Value {
    def out as list of json.Value init [];
    if (len($rows) == 0) {
        return json.list($out);
    }
    def header as list of string init $rows[0];
    for (def name in $header) {
        if ($name == "") {
            fail("the header has an empty column name");
        }
    }
    checkHeader($header);
    def want as int init len($header);
    for (def r as int init 1; $r < len($rows); $r = $r + 1) {
        def got as int init len($rows[$r]);
        if ($got != $want) {
            fail("row {$r + 1} has {$got} fields, the header has {$want}");
        }
        def rec as map of string to string init {};
        for (def c as int init 0; $c < $want; $c = $c + 1) {
            $rec[$header[$c]] = $rows[$r][$c];
        }
        $out[] = json.map($rec);
    }
    return json.list($out);
}

# --- formula-injection-safe format (exported) ----------------------

# sanitizeField neutralises a spreadsheet-injection payload (CWE-1236): a field
# whose FIRST character is one of `= + - @`, a tab, or a CR is prefixed with a
# single apostrophe, which every major spreadsheet treats as "this is text, do
# not evaluate". A field not starting with a dangerous character is returned
# unchanged. Pure and per-field, so it unit-tests directly.
func sanitizeField(s as string) {
    if (len($s) == 0) {
        return $s;
    }
    def first as string init $s[..1];
    if ($first == "=" or $first == "+" or $first == "-" or $first == "@" or $first == "\t" or
        $first == "\r") {
        return "'" + $s;
    }
    return $s;
}

# sanitizeRow applies sanitizeField to every field of a row.
func sanitizeRow(row as list of string) as list of string {
    def out as list of string init [];
    for (def field in $row) {
        $out[] = sanitizeField($field);
    }
    return $out;
}

# checkSafeQuote rejects a quote character that a spreadsheet reads as the
# start of a formula: a quoted field would begin with it.
func checkSafeQuote(d as Dialect) {
    def q as string init $d.quote;
    if ($q == "=" or $q == "+" or $q == "-" or $q == "@" or $q == "\t" or $q == "\r") {
        fail("an injection-safe format needs a quote other than = + - @, a tab or a CR");
    }
}

/**
 * Like format, but neutralises spreadsheet formula injection (CWE-1236)
 * before quoting: any field whose first character is `=`, `+`, `-` (a negative
 * number too), `@`, a tab, or a CR is prefixed with a single apostrophe so
 * Excel / Google Sheets import it as literal text instead of executing it. Use
 * this - not format - for any CSV a spreadsheet will open.
 * @param rows {list of list of string} the rows of fields to format
 * @param d? {Dialect} the dialect, whose quote must not be `= + - @` or a tab;
 *   left out, comma-delimited with the defaults
 * @return {string} the formatted, injection-neutralised text
 * @throws {Error} kind `"csv"` on a bad dialect, a quote a spreadsheet reads as
 *   a formula, a row with no fields, or a row of the wrong width
 * @example
 * def tsv as string init csv.formatSafe($rows, csv.dialect("\t"));
 */
export func formatSafe(rows as list of list of string, d? as Dialect) as string {
    checkSafeQuote($d);
    def safe as list of list of string init [];
    for (def row in $rows) {
        $safe[] = sanitizeRow($row);
    }
    return formatCore($safe, $d);
}

/**
 * Injection-safe CSV under a Dialect.
 * @param rows {list of list of string} the rows of fields to format
 * @param d {Dialect} the dialect
 * @return {string} the formatted, injection-neutralised text
 * @throws {Error} kind `"csv"` as formatSafe
 * @deprecated use `csv.formatSafe`; removed in 0.32.0
 */
export func formatSafeDialect(rows as list of list of string, d as Dialect) as string {
    return formatSafe($rows, $d);
}

# --- dialects (exported) -------------------------------------------

/**
 * A CSV dialect: the field delimiter, the quote character, an optional
 * comment-line prefix (a physical line whose record starts with it is skipped
 * on parse; "" disables comments), whether whitespace around fields is trimmed
 * on parse, and the record width. `Dialect{}` is standard CSV; build one with
 * `dialect(delimiter)`, or a literal naming the fields that differ.
 * @field delimiter {string} the single-character field delimiter (default `,`)
 * @field quote {string} the quote character (default `"`)
 * @field comment {string} the comment-line prefix, or "" for none; it must not
 *   hold the delimiter, the quote, a CR or an LF
 * @field trim {bool} trim whitespace from unquoted fields, and allow spaces and
 *   tabs around a quoted field (its content stays verbatim)
 * @field width {int} the fields every record must have: 0 (default) as many as
 *   the first record, a count, or -1 for any number
 */
export def struct Dialect {
    delimiter as string init ",",
    quote as string init '"',
    comment as string,
    trim as bool,
    width as int
};

/**
 * A Dialect with the given delimiter and the defaults: quote `"`, no comment
 * prefix, no trimming, every record as wide as the first. Set the other fields
 * to customise. The dialect is checked where it is used, not here.
 * @param delimiter {string} the single-character field delimiter
 * @return {Dialect} the dialect
 */
export func dialect(delimiter as string) as Dialect {
    return Dialect{delimiter: $delimiter, quote: '"', comment: "", trim: false, width: 0};
}

# --- the record engine ----------------------------------------------
#
# parse and the streaming reader share one engine. Input arrives in
# blocks (feed). takeLine cuts the next physical line off the block with index
# searches for LF and CR; nextRecord groups lines into records: a line break
# ends a record unless it is inside a quoted field. A line with an even number
# of quotes cannot leave one open; any other goes through quoteState, which
# also ends a record at a quoting fault, so a stray quote does not pull in the
# rest of the input. Inside an open quoted field, skipQuoted moves every line
# before the next quote into the record at once. A record is then split
# natively (splitRecord), or field by field by scanRecord, which names the
# first fault. No step walks the text one character at a time, and the state
# holds no per-line list (a reader's state is copied out of its channel on
# every call).

# ReadState is the engine's state; a streaming reader keeps it in a one-slot
# channel so every copy of the Reader shares it. `buf` is the current block,
# `pos` the first character not consumed, `size` its length, `nlAt` / `crAt`
# the next LF / CR at or after `pos` (-1 none, -2 not searched yet). `partial`
# holds the text after a block's last line break until its line ends,
# `partBytes` its size; `lastCR` a block that ended on CR, whose LF may open
# the next. takeLine leaves a line in `piece` / `term` (its line break, "" at
# the end of the input) with `hasLine`, and `lineBytes` for a line joined from
# `partial`; `held` keeps a line readerEof looked at. `rec` holds a record
# still open across lines (`recBytes` its size, `recLine` its first line).
# After nextRecord, `status` and, for a record, `text`; `failKind` /
# `failMessage` a failed read. `width` is the record width (0 until the first
# record), `record` the records read, `line` the line the next line starts on.
def struct ReadState {
    buf as string,
    pos as int,
    size as int,
    nlAt as int,
    crAt as int,
    partial as list of string,
    partBytes as int,
    lastCR as bool,
    eof as bool,
    piece as string,
    term as string,
    hasLine as bool,
    lineBytes as int,
    held as bool,
    rec as list of string,
    recBytes as int,
    recLine as int,
    started as bool,
    status as int,
    text as string,
    failKind as string,
    failMessage as string,
    width as int,
    record as int,
    line as int
};

# The engine's status after feed or nextRecord.
def const S_NEED as int init 0; # the next record needs more input
def const S_RECORD as int init 1; # `text` holds the next record
def const S_END as int init 2; # no record is left
def const S_LIMIT as int init 3; # a record is over MAX_RECORD_BYTES
def const S_FAIL as int init 4; # reading the file failed
def const S_LOST as int init 5; # a call stopped inside a record; for good

# The number of characters a reader takes from its file at a time, and the
# size of the blocks parse cuts a text into.
def const READ_CHUNK as int init 4096;
def const PARSE_BLOCK as int init 65536;

# The quoting states quoteState moves through: at a field's start, inside an
# unquoted field, inside a quoted field, just after a quote in a quoted field
# (its end, or the first of an escaped pair), past a quoting fault, and after
# the spaces and tabs that may follow a closing quote when trimming.
def const Q_START as int init 0;
def const Q_PLAIN as int init 1;
def const Q_OPEN as int init 2;
def const Q_CLOSED as int init 3;
def const Q_BROKEN as int init 4;
def const Q_TAIL as int init 5;

# newState is the engine's state before any input, records numbered from line 1.
func newState() as ReadState {
    return ReadState{
        buf: "",
        pos: 0,
        size: 0,
        nlAt: -1,
        crAt: -1,
        partial: [],
        partBytes: 0,
        lastCR: false,
        eof: false,
        piece: "",
        term: "",
        hasLine: false,
        lineBytes: 0,
        held: false,
        rec: [],
        recBytes: 0,
        recLine: 1,
        started: false,
        status: S_NEED,
        text: "",
        failKind: "",
        failMessage: "",
        width: 0,
        record: 0,
        line: 1
    };
}

# feed hands the engine the next block of input, once takeLine found no line
# break left in the last. `last` marks the end of the input. A CRLF split
# between two blocks is joined back: the LF is dropped (the CR counted the
# line), or added to an open quoted field that holds the CR.
func feed(st as ReadState, block as string, last as bool) as ReadState {
    def text as string init $block;
    if ($st.lastCR and strings.startsWith($text, "\n")) {
        $text = $text[1..];
        if ($st.started) {
            $st.rec[] = "\n";
        }
    }
    $st.lastCR = strings.endsWith($text, "\r");
    $st.buf = $text;
    $st.pos = 0;
    $st.size = len($text);
    $st.nlAt = -2;
    $st.crAt = -2;
    if ($last) {
        $st.eof = true;
    }
    $st.status = S_NEED;
    return $st;
}

# holdRest moves the block's text after its last line break to `partial`, a
# list joined once the line ends, so a long line costs linear time. At the end
# of the input the waiting text is the last line.
func holdRest(st as ReadState, limit as int) as ReadState {
    if ($st.pos < $st.size) {
        def rest as string init $st.buf[$st.pos..];
        $st.partial[] = $rest;
        if ($limit > 0) {
            $st.partBytes = $st.partBytes + encoding.lenBytes($rest);
        }
        $st.pos = $st.size;
    }
    if ($st.eof and len($st.partial) > 0) {
        $st.piece = strings.join($st.partial, "");
        $st.term = "";
        $st.lineBytes = $st.partBytes;
        $st.partial = [];
        $st.partBytes = 0;
        $st.hasLine = true;
    }
    return $st;
}

# takeLine cuts the next line off the block into `piece` and its line break
# (LF, CRLF or a bare CR) into `term`, setting `hasLine`; without a line break
# left, the rest waits in `partial` (holdRest). A line readerEof held comes
# first.
func takeLine(st as ReadState, limit as int) as ReadState {
    $st.lineBytes = 0;
    if ($st.held) {
        $st.held = false;
        $st.hasLine = true;
        return $st;
    }
    $st.hasLine = false;
    if ($st.nlAt != -1 and $st.nlAt < $st.pos) {
        $st.nlAt = strings.indexOf($st.buf, "\n", $st.pos);
    }
    if ($st.crAt != -1 and $st.crAt < $st.pos) {
        $st.crAt = strings.indexOf($st.buf, "\r", $st.pos);
    }
    def b as int init $st.nlAt;
    if ($st.crAt >= 0 and ($b < 0 or $st.crAt < $b)) {
        $b = $st.crAt;
    }
    if ($b < 0) {
        $st = holdRest($st, $limit);
        return $st;
    }
    def line as string init $st.buf[$st.pos..$b];
    $st.term = "\n";
    $st.pos = $b + 1;
    if ($b == $st.crAt) {
        $st.term = "\r";
        if ($st.nlAt == $b + 1) {
            $st.term = "\r\n";
            $st.pos = $b + 2;
        }
    }
    if (len($st.partial) > 0) {
        $st.partial[] = $line;
        $line = strings.join($st.partial, "");
        $st.partial = [];
        $st.partBytes = 0;
        if ($limit > 0) {
            $st.lineBytes = encoding.lenBytes($line);
        }
    }
    $st.piece = $line;
    $st.hasLine = true;
    return $st;
}

# skipQuoted moves the text of an open quoted field up to the line that holds
# the next quote (all of the block when none does) straight into `rec`: none of
# it can end the record.
func skipQuoted(st as ReadState, quote as string, limit as int) as ReadState {
    if ($st.pos >= $st.size) {
        return $st;
    }
    def q as int init strings.indexOf($st.buf, $quote, $st.pos);
    def chunk as string init "";
    if ($q < 0) {
        $chunk = $st.buf[$st.pos..];
    } else {
        def seg as string init $st.buf[$st.pos..$q];
        def brk as int init strings.lastIndexOf($seg, "\n");
        def cr as int init strings.lastIndexOf($seg, "\r");
        if ($cr > $brk) {
            $brk = $cr;
        }
        if ($brk < 0) {
            return $st;
        }
        $chunk = $seg[..$brk + 1];
    }
    $st.rec[] = $chunk;
    $st.line = $st.line + lineBreaks($chunk);
    $st.pos = $st.pos + len($chunk);
    if ($limit > 0) {
        $st.recBytes = $st.recBytes + encoding.lenBytes($chunk);
    }
    return $st;
}

# quoteState advances the quoting state over `seg`, one physical line, from
# `state` (Q_START at a record's start, Q_OPEN inside a quoted field), by the
# rules scanRecord enforces: a quote opens a field only at its start (after
# spaces and tabs when trimming), and a closing quote is followed by the
# delimiter, a second quote (an escaped pair) or the line break (or, when
# trimming, spaces and tabs first). It jumps from quote to quote with index
# searches. The record goes on past the line break only at Q_OPEN.
func quoteState(seg as string, d as Dialect, state as int) as int {
    def quote as string init $d.quote;
    def delim as string init $d.delimiter;
    def n as int init len($seg);
    def st as int init $state;
    def k as int init 0;
    while (true) {
        if ($st == Q_OPEN) {
            def close as int init strings.indexOf($seg, $quote, $k);
            if ($close < 0) {
                return Q_OPEN;
            }
            $st = Q_CLOSED;
            $k = $close + 1;
            continue;
        }
        if ($st == Q_CLOSED or $st == Q_TAIL) {
            if ($k >= $n) {
                return $st;
            }
            def c as string init $seg[$k..$k + 1];
            $k = $k + 1;
            if ($c == $delim) {
                $st = Q_START;
            } elseif ($c == $quote and $st == Q_CLOSED) {
                $st = Q_OPEN; # the second quote of an escaped pair
            } elseif ($d.trim and ($c == " " or $c == "\t")) {
                $st = Q_TAIL;
            } else {
                return Q_BROKEN;
            }
            continue;
        }
        # At a field's start: the next quote must open the field it is in.
        def open as int init strings.indexOf($seg, $quote, $k);
        if ($open < 0) {
            return Q_PLAIN;
        }
        def lead as string init $seg[$k..$open];
        def cut as int init strings.lastIndexOf($lead, $delim);
        if ($cut >= 0) {
            $lead = $lead[$cut + 1..];
        }
        if ($lead != "" and not ($d.trim and strings.trimSet($lead, " \t") == "")) {
            return Q_BROKEN;
        }
        $st = Q_OPEN;
        $k = $open + 1;
    }
    return $st;
}

# endRecord sets `text` to the record held in `rec` and empties it.
func endRecord(st as ReadState) as ReadState {
    $st.text = strings.join($st.rec, "");
    $st.rec = [];
    $st.recBytes = 0;
    $st.started = false;
    $st.status = S_RECORD;
    return $st;
}

# nextRecord takes the next record from the input fed so far: S_RECORD with
# its text (no line break outside quotes) in `text` and its first line in
# `recLine`, S_NEED when the block ran out first, S_END when no record is
# left, or S_LIMIT when `limit` (0: none) is passed. Comment lines are
# skipped where a record starts.
func nextRecord(st as ReadState, d as Dialect, limit as int) as ReadState {
    while (true) {
        if ($st.started and len($st.partial) == 0) {
            $st = skipQuoted($st, $d.quote, $limit);
        }
        $st = takeLine($st, $limit);
        if ($limit > 0 and $st.recBytes + $st.partBytes + $st.lineBytes > $limit) {
            $st.status = S_LIMIT;
            return $st;
        }
        if (not $st.hasLine) {
            break;
        }
        def piece as string init $st.piece;
        def term as string init $st.term;
        $st.line = $st.line + 1;
        if (not $st.started) {
            if ($d.comment != "" and strings.startsWith($piece, $d.comment)) {
                continue;
            }
            $st.recLine = $st.line - 1;
            if ($term == "" or strings.count($piece, $d.quote) % 2 == 0 or
                quoteState($piece, $d, Q_START) != Q_OPEN) {
                $st.text = $piece;
                $st.status = S_RECORD;
                return $st;
            }
            $st.started = true;
        } elseif ($term == "" or
            (strings.contains($piece, $d.quote) and quoteState($piece, $d, Q_OPEN) != Q_OPEN)) {
            $st.rec[] = $piece;
            $st = endRecord($st);
            return $st;
        }
        $st.rec[] = $piece;
        $st.rec[] = $term;
        if ($limit > 0) {
            $st.recBytes = $st.recBytes + encoding.lenBytes($piece) + encoding.lenBytes($term);
            if ($st.recBytes > $limit) {
                $st.status = S_LIMIT;
                return $st;
            }
        }
    }
    if (not $st.eof) {
        $st.status = S_NEED;
    } elseif ($st.started) {
        $st = endRecord($st); # a quoted field the input leaves open
    } else {
        $st.status = S_END;
    }
    return $st;
}

# FastSplit is splitRecord's result: ok is false when the record needs
# scanRecord.
def struct FastSplit {
    ok as bool,
    fields as list of string
};

# splitRecord splits one record natively: split on the delimiter, rejoin
# segments while a quoted field is open (odd quote count), then unquote each
# field of the form "..." whose inner quotes are all doubled. Any other use of
# the quote character (one mid-field, text after a closing quote, spaces around
# a quoted field) is left to scanRecord, which accepts or rejects it.
func splitRecord(text as string, delim as string, quote as string, trim as bool) {
    def out as list of string init [];
    def none as FastSplit init FastSplit{ok: false, fields: []};
    def segs as list of string init strings.split($text, $delim);
    def n as int init len($segs);
    def k as int init 0;
    while ($k < $n) {
        def field as string init $segs[$k];
        $k = $k + 1;
        if (not strings.contains($field, $quote)) {
            if ($trim) {
                $field = strings.trim($field);
            }
            $out[] = $field;
            continue;
        }
        def q as int init strings.count($field, $quote);
        def parts as list of string init [$field];
        while ($q % 2 == 1 and $k < $n) {
            $parts[] = $segs[$k];
            $q = $q + strings.count($segs[$k], $quote);
            $k = $k + 1;
        }
        if ($q % 2 == 1) {
            return $none; # an unclosed quote: scanRecord reports it
        }
        def whole as string init strings.join($parts, $delim);
        if (len($whole) < 2 or not strings.startsWith($whole, $quote) or
            not strings.endsWith($whole, $quote)) {
            return $none;
        }
        def inner as string init $whole[1..len($whole) - 1];
        def pair as string init $quote + $quote;
        if (strings.contains(strings.replace($inner, $pair, ""), $quote)) {
            return $none;
        }
        $out[] = strings.replace($inner, $pair, $quote);
    }
    return FastSplit{ok: true, fields: $out};
}

# position names index k of a record's text as "line L, column C", the record
# starting on line `line0`. Lines inside quoted fields count; columns count
# characters from 1.
func position(text as string, k as int, line0 as int) as string {
    def before as string init $text[..$k];
    def brk as int init strings.lastIndexOf($before, "\n");
    def cr as int init strings.lastIndexOf($before, "\r");
    if ($cr > $brk) {
        $brk = $cr;
    }
    def line as int init $line0 + lineBreaks($before);
    def col as int init $k - $brk;
    return "line {$line}, column {$col}";
}

# skipBlank returns the index of the first character at or after k that is
# not a space or tab (or is the delimiter), n when there is none.
func skipBlank(text as string, k as int, n as int, delim as string) as int {
    def i as int init $k;
    while ($i < $n) {
        def c as string init $text[$i..$i + 1];
        if ($c == $delim or ($c != " " and $c != "\t")) {
            return $i;
        }
        $i = $i + 1;
    }
    return $i;
}

# Quoted is quotedField's result: the field's content and the index after its
# closing quote.
def struct Quoted {
    value as string,
    end as int
};

# quotedField reads the quoted field whose opening quote is at index q.
func quotedField(text as string, q as int, n as int, quote as string, line0 as int) as Quoted {
    def parts as list of string init [];
    def k as int init $q + 1;
    while (true) {
        def e as int init strings.indexOf($text, $quote, $k);
        if ($e < 0) {
            fail("the quoted field opened at " + position($text, $q, $line0) + " is not closed");
        }
        $parts[] = $text[$k..$e];
        if ($e + 1 < $n and $text[$e + 1..$e + 2] == $quote) {
            $parts[] = $quote;
            $k = $e + 2;
            continue;
        }
        return Quoted{value: strings.join($parts, ""), end: $e + 1};
    }
    return Quoted{value: "", end: $n};
}

# scanRecord parses one record splitRecord cannot (a quoting fault, or spaces
# around a quoted field when trimming) field by field with index searches. It
# accepts what RFC 4180 and the dialect accept and names the first fault with
# its line and column; `line0` is the line the record starts on.
func scanRecord(text as string, d as Dialect, line0 as int) as list of string {
    def delim as string init $d.delimiter;
    def quote as string init $d.quote;
    def fields as list of string init [];
    def n as int init len($text);
    def p as int init 0;
    while (true) {
        def q as int init $p;
        if ($d.trim) {
            $q = skipBlank($text, $p, $n, $delim);
        }
        if ($q < $n and $text[$q..$q + 1] == $quote) {
            def f as Quoted init quotedField($text, $q, $n, $quote, $line0);
            $fields[] = $f.value;
            def k as int init $f.end;
            if ($d.trim) {
                $k = skipBlank($text, $k, $n, $delim);
            }
            if ($k >= $n) {
                return $fields;
            }
            if ($text[$k..$k + 1] != $delim) {
                fail("text after a closing quote at " + position($text, $k, $line0));
            }
            $p = $k + 1;
            continue;
        }
        def e as int init strings.indexOf($text, $delim, $p);
        if ($e < 0) {
            $e = $n;
        }
        def raw as string init $text[$p..$e];
        def at as int init strings.indexOf($raw, $quote);
        if ($at >= 0) {
            fail("a quote inside an unquoted field at " + position($text, $p + $at, $line0));
        }
        if ($d.trim) {
            $raw = strings.trim($raw);
        }
        $fields[] = $raw;
        if ($e >= $n) {
            return $fields;
        }
        $p = $e + 1;
    }
    return $fields;
}

# recordFields parses one record's text (no line break outside quotes); `line0`
# is the line it starts on. An empty text is a record with one empty field.
func recordFields(text as string, d as Dialect, line0 as int) as list of string {
    if ($text == "") {
        return [""];
    }
    if (not $d.trim and not strings.contains($text, $d.quote)) {
        return strings.split($text, $d.delimiter); # no quoted field: one native split
    }
    def sp as FastSplit init splitRecord($text, $d.delimiter, $d.quote, $d.trim);
    if ($sp.ok) {
        return $sp.fields;
    }
    return scanRecord($text, $d, $line0);
}

# lineBreaks counts the line breaks in s: LF, CRLF and bare CR each count once.
func lineBreaks(s as string) {
    return strings.count($s, "\n") + strings.count($s, "\r") - strings.count($s, "\r\n");
}

# --- whole-text parsing ----------------------------------------------
#
# parse groups lines into records by the rule nextRecord applies, over
# local lists: the text is cut into blocks of about PARSE_BLOCK characters
# that end after a line break, and each block into lines with two native
# splits. Nothing caps the record size, and no step walks the text one
# character at a time.

# Lines is splitLines' result: the pieces and the line break after each.
def struct Lines {
    pieces as list of string,
    terms as list of string
};

# splitLines cuts text into physical lines: each piece is followed by its line
# break (LF, CRLF or a bare CR) in `terms`, and the last piece is the text after
# the last line break, with "" as its break. `terms` is empty when the text
# holds no CR: then every break is an LF.
func splitLines(text as string) as Lines {
    def pieces as list of string init [];
    def terms as list of string init [];
    def lines as list of string init strings.split($text, "\n");
    if (not strings.contains($text, "\r")) {
        return Lines{pieces: $lines, terms: []}; # every break an LF
    }
    def last as int init len($lines) - 1;
    for (def i as int init 0; $i <= $last; $i = $i + 1) {
        def line as string init $lines[$i];
        def term as string init "\n";
        if ($i == $last) {
            $term = "";
        }
        if (strings.contains($line, "\r")) {
            if ($term == "\n" and strings.endsWith($line, "\r")) {
                $line = strings.trimSuffix($line, "\r");
                $term = "\r\n";
            }
            def subs as list of string init strings.split($line, "\r");
            def ns as int init len($subs) - 1;
            for (def k as int init 0; $k < $ns; $k = $k + 1) {
                $pieces[] = $subs[$k];
                $terms[] = "\r";
            }
            $line = $subs[$ns];
        }
        $pieces[] = $line;
        $terms[] = $term;
    }
    return Lines{pieces: $pieces, terms: $terms};
}

# Grouping is what parseCore carries from block to block: the rows so far, a
# record still open across lines (`group`, from line `recLine`), the line the
# next piece starts on, the next LF / CR at or after the last block end (-1
# none, -2 not searched yet), and the end of the next block.
def struct Grouping {
    rows as list of list of string,
    group as list of string,
    open as bool,
    recLine as int,
    line as int,
    nlAt as int,
    crAt as int,
    end as int
};

# blockEnd sets `end` to the index just past the first line break at or after
# pos + PARSE_BLOCK (a CRLF kept whole), or n when there is none.
func blockEnd(g as Grouping, s as string, pos as int, n as int) as Grouping {
    $g.end = $n;
    def from as int init $pos + PARSE_BLOCK;
    if ($from >= $n) {
        return $g;
    }
    if ($g.nlAt != -1 and $g.nlAt < $from) {
        $g.nlAt = strings.indexOf($s, "\n", $from);
    }
    if ($g.crAt != -1 and $g.crAt < $from) {
        $g.crAt = strings.indexOf($s, "\r", $from);
    }
    def b as int init $g.nlAt;
    if ($g.crAt >= 0 and ($b < 0 or $g.crAt < $b)) {
        $b = $g.crAt;
    }
    if ($b < 0) {
        return $g;
    }
    $g.end = $b + 1;
    if ($b == $g.crAt and $g.nlAt == $b + 1) {
        $g.end = $b + 2;
    }
    return $g;
}

# quoteLine returns the index of the first line from i (below stop) that holds
# the quote, or stop.
func quoteLine(pieces as list of string, i as int, stop as int, quote as string) as int {
    def j as int init $i;
    while ($j < $stop and not strings.contains($pieces[$j], $quote)) {
        $j = $j + 1;
    }
    return $j;
}

# groupLines adds the first `count` lines of a block to the records.
func groupLines(g as Grouping, lines as Lines, count as int, d as Dialect) as Grouping {
    def last as int init len($lines.pieces) - 1;
    def crs as bool init len($lines.terms) > 0;
    def stop as int init $count; # lines that end on LF, when the block has no CR
    if ($count > $last) {
        $stop = $last;
    }
    def i as int init 0;
    while ($i < $count) {
        if ($g.open and not $crs) {
            # Lines without a quote stay inside the open field: take them at once.
            def j as int init quoteLine($lines.pieces, $i, $stop, $d.quote);
            if ($j > $i) {
                $g.group[] = strings.join($lines.pieces[$i..$j], "\n") + "\n";
                $g.line = $g.line + $j - $i;
                $i = $j;
                continue;
            }
        }
        def k as int init $i;
        $i = $i + 1;
        def piece as string init $lines.pieces[$k];
        def term as string init "\n";
        if ($crs) {
            $term = $lines.terms[$k];
        } elseif ($k == $last) {
            $term = "";
        }
        $g.line = $g.line + 1;
        if ($g.open) {
            $g = groupOpen($g, $piece, $term, $d);
            continue;
        }
        if ($term == "" and $piece == "") {
            continue; # nothing after the last line break
        }
        if ($d.comment != "" and strings.startsWith($piece, $d.comment)) {
            continue;
        }
        def q as int init strings.count($piece, $d.quote);
        if ($q == 0 and not $d.trim) {
            def plain as list of string init strings.split($piece, $d.delimiter);
            $g.rows[] = $plain;
        } elseif ($term == "" or $q % 2 == 0 or quoteState($piece, $d, Q_START) != Q_OPEN) {
            def sp as FastSplit init splitRecord($piece, $d.delimiter, $d.quote, $d.trim);
            if (not $sp.ok) {
                $sp.fields = scanRecord($piece, $d, $g.line - 1);
            }
            $g.rows[] = $sp.fields;
        } else {
            $g.open = true;
            $g.recLine = $g.line - 1;
            $g.group = [$piece, $term];
        }
    }
    return $g;
}

# groupOpen adds a line to the record open across lines, and ends the record
# when the line closes its quoted field or ends the input.
func groupOpen(g as Grouping, piece as string, term as string, d as Dialect) as Grouping {
    $g.group[] = $piece;
    if ($term != "" and
        (not strings.contains($piece, $d.quote) or quoteState($piece, $d, Q_OPEN) == Q_OPEN)) {
        $g.group[] = $term;
        return $g;
    }
    def text as string init strings.join($g.group, "");
    def fields as list of string init recordFields($text, $d, $g.recLine);
    $g.rows[] = $fields;
    $g.group = [];
    $g.open = false;
    return $g;
}

# parseCore parses a whole text under a dialect, block by block.
func parseCore(s as string, d as Dialect) as list of list of string {
    checkDialect($d);
    def g as Grouping init Grouping{
        rows: [],
        group: [],
        open: false,
        recLine: 1,
        line: 1,
        nlAt: -2,
        crAt: -2,
        end: 0
    };
    def n as int init len($s);
    def pos as int init 0;
    while ($pos < $n) {
        $g = blockEnd($g, $s, $pos, $n);
        def lines as Lines init splitLines($s[$pos..$g.end]);
        def count as int init len($lines.pieces);
        if ($g.end < $n) {
            $count = $count - 1; # the empty text after the block's last line break
        }
        $pos = $g.end;
        $g = groupLines($g, $lines, $count, $d);
    }
    checkWidths($g.rows, $d.width);
    return $g.rows;
}

/**
 * Parse CSV text under a Dialect.
 * @param text {string} the CSV text to parse
 * @param d {Dialect} the dialect
 * @return {list of list of string} the parsed rows of fields
 * @throws {Error} kind `"csv"` as parse
 * @deprecated use `csv.parse`; removed in 0.32.0
 */
export func parseDialect(text as string, d as Dialect) as list of list of string {
    return parse($text, $d);
}

# needsQuoteQ reports whether a field must be quoted to read back unchanged
# under the dialect: it holds the delimiter, the quote or a line break; it has
# surrounding whitespace that trimming would strip; or it is a record's first
# field and starts with the comment prefix.
func needsQuoteQ(f as string, d as Dialect, first as bool) {
    if (strings.contains($f, $d.delimiter) or strings.contains($f, $d.quote)) {
        return true;
    }
    if (strings.contains($f, "\n") or strings.contains($f, "\r")) {
        return true;
    }
    if ($d.trim and strings.trim($f) != $f) {
        return true;
    }
    return $first and $d.comment != "" and strings.startsWith($f, $d.comment);
}

func quoteFieldQ(f as string, d as Dialect, first as bool) {
    if (needsQuoteQ($f, $d, $first)) {
        return $d.quote + strings.replace($f, $d.quote, $d.quote + $d.quote) + $d.quote;
    }
    return $f;
}

# formatRecord formats one row as a record without its line break. `want` is
# the field count it must have (0 or -1: any), `n` its 1-based number for
# errors. A record needs at least one field, and a lone empty field is written
# quoted: unquoted it would be an empty line, which reads back as no record at
# the end of the text.
func formatRecord(row as list of string, d as Dialect, want as int, n as int) {
    if (len($row) == 0) {
        fail("row {$n} has no fields; a CSV record has at least one");
    }
    def got as int init len($row);
    if ($want > 0 and $got != $want) {
        fail("row {$n} has {$got} fields, expected {$want}");
    }
    if (len($row) == 1 and $row[0] == "") {
        return $d.quote + $d.quote;
    }
    # Fast path: a joined row with no quote or line break and exactly one
    # delimiter between each pair of fields has none in any field, so only
    # trimming or the comment prefix could still make one need quoting.
    def joined as string init strings.join($row, $d.delimiter);
    if (not $d.trim and
        ($d.comment == "" or not strings.startsWith($row[0], $d.comment)) and
        not strings.contains($joined, $d.quote) and
        not strings.contains($joined, "\n") and
        not strings.contains($joined, "\r") and
        strings.count($joined, $d.delimiter) == $got - 1) {
        return $joined;
    }
    def fields as list of string init [];
    def first as bool init true;
    for (def field in $row) {
        $fields[] = quoteFieldQ($field, $d, $first);
        $first = false;
    }
    return strings.join($fields, $d.delimiter);
}

# formatCore formats rows under a dialect so that parse with the same
# dialect returns them: CRLF between records, widths checked as parsing checks
# them. Records are collected and joined once: an accumulating `+` over a large
# table would be O(N^2) in the output size.
func formatCore(rows as list of list of string, d as Dialect) {
    checkDialect($d);
    def want as int init $d.width;
    if ($want == 0 and len($rows) > 0) {
        $want = len($rows[0]);
    }
    def lines as list of string init [];
    def n as int init 0;
    for (def row in $rows) {
        $n = $n + 1;
        $lines[] = formatRecord($row, $d, $want, $n);
    }
    return strings.join($lines, "\r\n");
}

/**
 * Format rows under a Dialect.
 * @param rows {list of list of string} the rows of fields to format
 * @param d {Dialect} the dialect
 * @return {string} the formatted text
 * @throws {Error} kind `"csv"` as format
 * @deprecated use `csv.format`; removed in 0.32.0
 */
export func formatDialect(rows as list of list of string, d as Dialect) as string {
    return format($rows, $d);
}

# --- streaming handles (exported) ----------------------------------

/**
 * A streaming CSV reader over an open `fs.File`, for tables too large to hold in
 * memory. The file and the read state are handles shared by every copy of the
 * reader, so successive `readRow` calls advance the same stream. Build it with
 * `reader`.
 * @field file {fs.File} the underlying open file handle
 * @field delim {string} the single-character field delimiter (the dialect's)
 * @field state {channel of ReadState} the read buffer and position (internal)
 * @field dialect {Dialect} the dialect the records are read under
 */
export def struct Reader {
    file as fs.File,
    delim as string,
    state as channel of ReadState,
    dialect as Dialect
};

/**
 * Wrap an open, read-mode `fs.File` as a streaming reader, comma-delimited or
 * under a Dialect. The reader honours every field as `parse` does: the
 * delimiter and quote, comment lines (skipped where a record starts),
 * trimming, and the width.
 * @param file {fs.File} an open read-mode file handle
 * @param d? {Dialect} the dialect; left out, comma-delimited with the defaults
 * @return {Reader} the reader
 * @throws {Error} kind `"csv"` on a bad dialect
 * @example
 * def r as csv.Reader init csv.reader($f, csv.dialect("\t"));
 */
export func reader(file as fs.File, d? as Dialect) as Reader {
    checkDialect($d);
    def st as ReadState init newState();
    if ($d.width > 0) {
        $st.width = $d.width;
    }
    def state as channel of ReadState init channel.make(1);
    channel.send($state, $st);
    return Reader{file: $file, delim: $d.delimiter, state: $state, dialect: $d};
}

/**
 * Wrap an open, read-mode `fs.File` as a streaming reader under a Dialect.
 * @param file {fs.File} an open read-mode file handle
 * @param d {Dialect} the dialect
 * @return {Reader} the reader
 * @throws {Error} kind `"csv"` on a bad dialect
 * @deprecated use `csv.reader`; removed in 0.32.0
 */
export func readerDialect(file as fs.File, d as Dialect) as Reader {
    return reader($file, $d);
}

# Chunk is readChunk's result: the text read, whether the file ended, and the
# kind and message of a failed read ("" when it did not fail).
def struct Chunk {
    text as string,
    last as bool,
    kind as string,
    message as string
};

# readChunk reads the file's next READ_CHUNK characters. A failed read comes
# back as its kind and message, so the caller can hand the reader state back
# before it throws.
func readChunk(file as fs.File) as Chunk {
    try {
        if (fs.eof($file)) {
            return Chunk{text: "", last: true, kind: "", message: ""};
        }
        def more as string init fs.readChars($file, READ_CHUNK);
        return Chunk{text: $more, last: $more == "" or fs.eof($file), kind: "", message: ""};
    } catch (e) {
        return Chunk{text: "", last: false, kind: $e.kind, message: $e.message};
    }
    return Chunk{text: "", last: true, kind: "", message: ""};
}

# feedFile feeds the engine the file's next chunk: S_NEED when it did, S_FAIL
# when the read failed.
func feedFile(file as fs.File, st as ReadState) as ReadState {
    def c as Chunk init readChunk($file);
    if ($c.kind != "") {
        $st.status = S_FAIL;
        $st.failKind = $c.kind;
        $st.failMessage = $c.message;
        return $st;
    }
    $st = feed($st, $c.text, $c.last);
    return $st;
}

# loseState puts back a state that says the reader lost its place, for a call
# that stops while it holds the state (a cancelled task): what it had read of
# the file is gone, so no later record can be framed.
func loseState(state as channel of ReadState) {
    def st as ReadState init newState();
    $st.status = S_LOST;
    channel.send($state, $st);
}

# pullRecord runs the engine over the file until a record, the end, or a
# failure.
func pullRecord(file as fs.File, d as Dialect, st as ReadState) as ReadState {
    if ($st.status == S_LOST) {
        return $st;
    }
    while (true) {
        $st = nextRecord($st, $d, MAX_RECORD_BYTES);
        if ($st.status != S_NEED) {
            return $st;
        }
        $st = feedFile($file, $st);
        if ($st.status != S_NEED) {
            return $st;
        }
    }
    return $st;
}

# throwFailure hands the state back and throws the failure it records. A read
# error passes on as it came. A record over MAX_RECORD_BYTES stops the reader:
# what follows it cannot be framed, so readerEof is true afterwards. A reader
# that lost its place stays so.
func throwFailure(reader as Reader, st as ReadState) {
    def kind as string init $st.failKind;
    def message as string init $st.failMessage;
    if ($st.status == S_LIMIT) {
        def at as int init $st.line;
        if ($st.started) {
            $at = $st.recLine;
        }
        $kind = "limit";
        $message = "csv: the record at line {$at} is over {MAX_RECORD_BYTES} bytes";
        $st.buf = "";
        $st.pos = 0;
        $st.size = 0;
        $st.nlAt = -1;
        $st.crAt = -1;
        $st.held = false;
        $st.partial = [];
        $st.partBytes = 0;
        $st.rec = [];
        $st.recBytes = 0;
        $st.started = false;
        $st.eof = true;
    }
    if ($st.status == S_LOST) {
        $kind = "closed";
        $message = "csv: the reader lost its place when a call on it was cancelled";
    } else {
        $st.status = S_NEED;
    }
    channel.send($reader.state, $st);
    throw Error{kind: $kind, message: $message};
}

# pullState takes the reader's state and runs pullRecord on it. The caller puts
# it back.
func pullState(reader as Reader) as ReadState {
    def st as ReadState init channel.recv($reader.state);
    errdefer loseState($reader.state);
    $st = pullRecord($reader.file, $reader.dialect, $st);
    return $st;
}

/**
 * Read the next record from the reader and return its fields. A quoted field
 * may span lines; CRLF, LF and a bare CR end a record, as in `parse`, and a
 * blank line is a record with one empty field `[""]`. Every record must have as
 * many fields as the dialect's width asks (by default the first's). Returns
 * `[]` once no record is left (guard the loop with `readerEof`). A malformed
 * record is consumed before its error is thrown, so a caller that catches it
 * can read on; a stray quote ends its record at the line break. A record over
 * `MAX_RECORD_BYTES` stops the reader. A task cancelled inside a call loses the
 * reader's place, and every later call throws `"closed"`.
 * @param reader {Reader} the reader
 * @return {list of string} the record's fields, or `[]` at the end
 * @throws {Error} kind `"csv"` on malformed quoting (with its line and column)
 *   or a record of a different width; kind `"limit"` on a record (or comment
 *   line) over `MAX_RECORD_BYTES`; kind `"closed"` once a cancelled call lost the
 *   reader's place; a failed read's own kind (`"fs"`, `"closed"`, ...)
 */
export func readRow(reader as Reader) as list of string {
    def st as ReadState init pullState($reader);
    if ($st.status == S_LIMIT or $st.status == S_FAIL or $st.status == S_LOST) {
        throwFailure($reader, $st);
    }
    if ($st.status == S_END) {
        channel.send($reader.state, $st);
        return [];
    }
    def text as string init $st.text;
    $st.text = "";
    $st.record = $st.record + 1;
    def fields as list of string init [""];
    def kind as string init "";
    def message as string init "";
    try {
        $fields = recordFields($text, $reader.dialect, $st.recLine);
        if ($reader.dialect.width >= 0) { # -1: any number of fields
            if ($st.width == 0) {
                $st.width = len($fields);
            } elseif (len($fields) != $st.width) {
                def got as int init len($fields);
                fail("record {$st.record} has {$got} fields, expected {$st.width}");
            }
        }
    } catch (e) {
        $kind = $e.kind;
        $message = $e.message;
    }
    channel.send($reader.state, $st);
    if ($kind != "") {
        throw Error{kind: $kind, message: $message};
    }
    return $fields;
}

# peekState takes the reader's state and reads ahead until it is clear whether
# a record is left (`hasLine`); `status` is S_NEED unless that failed. The
# caller puts it back.
func peekState(reader as Reader) as ReadState {
    def st as ReadState init channel.recv($reader.state);
    errdefer loseState($reader.state);
    if ($st.status == S_LOST) {
        return $st;
    }
    $st.status = S_NEED;
    def comment as string init $reader.dialect.comment;
    while (true) {
        if ($comment == "" and ($st.held or $st.pos < $st.size or len($st.partial) > 0)) {
            $st.hasLine = true; # some text is left, so a record is (no comment skips it)
            break;
        }
        if ($comment == "" and not $st.eof) {
            $st = feedFile($reader.file, $st);
            if ($st.status != S_NEED) {
                return $st;
            }
            continue;
        }
        $st = takeLine($st, MAX_RECORD_BYTES);
        if ($st.partBytes + $st.lineBytes > MAX_RECORD_BYTES) {
            $st.status = S_LIMIT;
            return $st;
        }
        if ($st.hasLine and $comment != "" and strings.startsWith($st.piece, $comment)) {
            $st.line = $st.line + 1;
            continue;
        }
        if ($st.hasLine or $st.eof) {
            break;
        }
        $st = feedFile($reader.file, $st);
        if ($st.status != S_NEED) {
            return $st;
        }
    }
    return $st;
}

/**
 * Whether the reader has no record left. Loop `while (not readerEof($r))`. It
 * reads ahead past comment lines to tell.
 * @param reader {Reader} the reader
 * @return {bool} true once the file is exhausted and every record returned
 * @throws {Error} kind `"limit"` on a comment line or record start over
 *   `MAX_RECORD_BYTES`; kind `"closed"` once a cancelled call lost the
 *   reader's place; a failed read's own kind (`"fs"`, `"closed"`, ...)
 */
export func readerEof(reader as Reader) as bool {
    def st as ReadState init peekState($reader);
    if ($st.status != S_NEED) {
        throwFailure($reader, $st);
    }
    def done as bool init not $st.hasLine;
    if ($reader.dialect.comment != "") {
        $st.held = $st.hasLine; # readRow takes the line takeLine cut next
    }
    channel.send($reader.state, $st);
    return $done;
}

/**
 * Close a streaming reader (closes the underlying file handle).
 * @param reader {Reader} the reader
 * @return {null} nothing
 * @throws {Error} what `fs.close` throws
 */
export func closeReader(reader as Reader) as null {
    fs.close($reader.file);
    return;
}

# WriteState is a streaming writer's state, shared like ReadState: the record
# width (0 until the first record) and the number of records written.
def struct WriteState {
    width as int,
    rows as int
};

/**
 * A streaming CSV writer over an open `fs.File`. Each `writeRow` call appends one
 * quoted-as-needed record terminated by CRLF, so a large table is written
 * without building the whole text in memory. Build it with `writer`.
 * @field file {fs.File} the underlying open write/append-mode file handle
 * @field delim {string} the single-character field delimiter (the dialect's)
 * @field state {channel of WriteState} the record width and count (internal)
 * @field dialect {Dialect} the dialect the records are written under
 */
export def struct Writer {
    file as fs.File,
    delim as string,
    state as channel of WriteState,
    dialect as Dialect
};

/**
 * Wrap an open write/append-mode `fs.File` as a streaming writer,
 * comma-delimited or under a Dialect. Records are written as `format` writes
 * them, so a `reader` with the same dialect reads them back: the delimiter and
 * quote, a field that trimming would change and a first field starting with
 * the comment prefix quoted, and the width checked.
 * @param file {fs.File} an open write- or append-mode file handle
 * @param d? {Dialect} the dialect; left out, comma-delimited with the defaults
 * @return {Writer} the writer
 * @throws {Error} kind `"csv"` on a bad dialect
 * @example
 * def w as csv.Writer init csv.writer($f, csv.dialect("\t"));
 */
export func writer(file as fs.File, d? as Dialect) as Writer {
    checkDialect($d);
    def width as int init 0;
    if ($d.width > 0) {
        $width = $d.width;
    }
    def state as channel of WriteState init channel.make(1);
    channel.send($state, WriteState{width: $width, rows: 0});
    return Writer{file: $file, delim: $d.delimiter, state: $state, dialect: $d};
}

/**
 * Wrap an open write/append-mode `fs.File` as a streaming writer under a
 * Dialect.
 * @param file {fs.File} an open write- or append-mode file handle
 * @param d {Dialect} the dialect
 * @return {Writer} the writer
 * @throws {Error} kind `"csv"` on a bad dialect
 * @deprecated use `csv.writer`; removed in 0.32.0
 */
export func writerDialect(file as fs.File, d as Dialect) as Writer {
    return writer($file, $d);
}

/**
 * Append one record to the writer: the fields, quoted as needed, followed by
 * CRLF. A record that is one empty field is written `""`. **Not safe for a
 * spreadsheet target**: use `writeRowSafe` for a file a spreadsheet opens.
 * @param writer {Writer} the writer
 * @param fields {list of string} the record's fields
 * @return {null} nothing
 * @throws {Error} kind `"csv"` when the record has no fields or not as many as
 *   the dialect's width asks (by default the first's), nothing written then; a
 *   failed write's own kind (`"fs"`, `"closed"`, ...)
 */
export func writeRow(writer as Writer, fields as list of string) as null {
    def ws as WriteState init channel.recv($writer.state);
    def text as string init "";
    try {
        $text = formatRecord($fields, $writer.dialect, $ws.width, $ws.rows + 1) + "\r\n";
        fs.writeString($writer.file, $text);
    } catch (e) {
        channel.send($writer.state, $ws);
        throw $e;
    }
    $ws.rows = $ws.rows + 1;
    if ($ws.width == 0 and $writer.dialect.width == 0) {
        $ws.width = len($fields);
    }
    channel.send($writer.state, $ws);
    return;
}

/**
 * Like writeRow, but neutralises spreadsheet formula injection as
 * `formatSafe` does: a field whose first character is `=`, `+`, `-`,
 * `@`, a tab or a CR is written with an apostrophe in front. Use it for a file
 * a spreadsheet will open.
 * @param writer {Writer} the writer; its dialect's quote must not be
 *   `= + - @` or a tab
 * @param fields {list of string} the record's fields
 * @return {null} nothing
 * @throws {Error} kind `"csv"` on a quote a spreadsheet reads as a formula, or
 *   as writeRow; a failed write's own kind
 * @example
 * csv.writeRowSafe($w, ["=SUM(A1:A9)", "-5"]);   # '=SUM(A1:A9),'-5
 */
export func writeRowSafe(writer as Writer, fields as list of string) as null {
    checkSafeQuote($writer.dialect);
    writeRow($writer, sanitizeRow($fields));
    return;
}

/**
 * Close a streaming writer (closes the underlying file handle).
 * @param writer {Writer} the writer
 * @return {null} nothing
 * @throws {Error} what `fs.close` throws
 */
export func closeWriter(writer as Writer) as null {
    fs.close($writer.file);
    return;
}
