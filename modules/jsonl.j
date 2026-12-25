# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.29.0

/**
 * JSON Lines (JSONL / NDJSON): newline-delimited JSON, one independent value per
 * line. A thin framing layer over `json` - each record is a `json.Value`, so
 * `encode` / `decode` compose `json.encode` / `json.decode` with a `\n` split /
 * join, and the file helpers add `fs`. Pure Jennifer; both binaries.
 *
 * `encode(records)` writes one compact JSON value per line (trailing newline);
 * `decode(text)` parses each non-blank line back into a `json.Value`, so
 * `decode(encode(records))` round-trips. Whole-file `readFile` / `writeFile` /
 * `appendFile` cover the common case; a streaming `Reader` reads one record at a
 * time for files too large to hold in memory.
 * @module jsonl
 * @example
 * use io;
 * use json;
 * import "jsonl.j" as jsonl;
 *
 * def rows as list of json.Value init [json.decode('{"a":1}'), json.decode("[2,3]")];
 * def text as string init jsonl.encode($rows);   # {"a":1}\n[2,3]\n
 * def back as list of json.Value init jsonl.decode($text);
 * io.printf("%d records, first %s\n", len($back), json.encode($back[0]));
 */
use channel;
use json;
use strings;
use fs;

# trimJson strips the whitespace JSON allows around a value (RFC 8259: space,
# tab, CR, LF) and nothing else: strings.trim would also take U+00A0 or U+3000,
# which json.decode rejects inside a line.
func trimJson(s as string) {
    return strings.trimSet($s, " \t\r\n");
}

# decodeLine decodes one non-blank line, naming it in the error: in a large log
# the bare json error does not say which record is bad. The kind stays json's.
func decodeLine(line as string, n as int) {
    try {
        return json.decode($line);
    } catch (e) {
        throw Error{kind: $e.kind, message: "jsonl: line {$n}: " + $e.message};
    }
}

# --- in-memory (exported) ---------------------------------------------------

/**
 * Encode records as JSONL: one compact JSON value per line, each terminated by a
 * newline. An empty list yields the empty string.
 * @param records {list of json.Value} the records to encode
 * @return {string} the JSONL text
 */
export func encode(records as list of json.Value) as string {
    # Collect encoded records and join once (with a trailing newline): an
    # accumulating `+` over a growing log would be O(N^2) in the output size.
    if (len($records) == 0) {
        return "";
    }
    def parts as list of string init [];
    for (def rec in $records) {
        $parts[] = json.encode($rec);
    }
    return strings.join($parts, "\n") + "\n";
}

/**
 * Decode JSONL text into records, one `json.Value` per non-blank line. Blank
 * lines and lines of JSON whitespace only (space, tab, CR) are skipped, and a
 * trailing `\r` (CRLF input) is trimmed, so `decode(encode(records))`
 * round-trips. Other whitespace, such as U+00A0, is not JSON's and makes the
 * line invalid.
 * A line that is not valid JSON throws json's error, its message prefixed with
 * `jsonl: line N:`.
 * @param text {string} the JSONL text
 * @return {list of json.Value} the parsed records
 */
export func decode(text as string) as list of json.Value {
    def records as list of json.Value init [];
    def n as int init 0;
    for (def raw in strings.split($text, "\n")) {
        $n = $n + 1;
        def line as string init trimJson($raw);
        if (not ($line == "")) {
            $records[] = decodeLine($line, $n);
        }
    }
    return $records;
}

# --- whole-file (exported) --------------------------------------------------

/**
 * Read and decode a whole JSONL file.
 * @param path {string} the file path
 * @return {list of json.Value} the records
 */
export func readFile(path as string) as list of json.Value {
    return decode(fs.readString($path));
}

/**
 * Encode records and write them to a file, replacing any existing content.
 * @param path {string} the file path
 * @param records {list of json.Value} the records to write
 */
export func writeFile(path as string, records as list of json.Value) as null {
    fs.writeString($path, encode($records));
}

# endsMidLine reports whether a file has text after its last line feed.
func endsMidLine(path as string) as bool {
    if (not fs.exists($path)) {
        return false;
    }
    def size as int init fs.stat($path).size;
    if ($size == 0) {
        return false;
    }
    def f as fs.File init fs.open($path, "read");
    defer fs.close($f);
    fs.seek($f, $size - 1);
    return fs.readBytes($f, 1)[0] != 10;
}

/**
 * Encode records and append them to a file (created if missing) - the common
 * JSONL pattern of adding rows to a growing log. A last line without its line
 * feed is ended first, so the first new record gets a line of its own; the
 * file must be readable to check that.
 * @param path {string} the file path
 * @param records {list of json.Value} the records to append
 */
export func appendFile(path as string, records as list of json.Value) as null {
    def text as string init encode($records);
    if ($text != "" and endsMidLine($path)) {
        $text = "\n" + $text;
    }
    fs.appendString($path, $text);
}

# --- streaming reader (exported) --------------------------------------------

/**
 * A line-at-a-time reader over an open file, for JSONL too large to hold in
 * memory. Build with `openReader`; the wrapped `fs.File` shares its read
 * position across value copies (a handle), so successive `readRecord` calls
 * advance the same stream.
 * @field file {fs.File} the underlying open file handle
 * @field lines {channel of int} the lines read so far, for error messages
 *   (internal, shared by every copy like the file)
 */
export def struct Reader {
    file as fs.File,
    lines as channel of int
};

# newReader wraps an open file with a line count of zero.
func newReader(file as fs.File) {
    def lines as channel of int init channel.make(1);
    channel.send($lines, 0);
    return Reader{file: $file, lines: $lines};
}

/**
 * Open a JSONL file for streaming.
 * @param path {string} the file path
 * @return {Reader} the reader
 */
export func openReader(path as string) as Reader {
    return newReader(fs.open($path, "read"));
}

/**
 * One streaming read: a decoded record, or `done` set once the stream is
 * exhausted. `done` is the reliable end signal - a raw `not eof` check is not,
 * because trailing blank lines leave the file un-exhausted yet carry no record.
 * @field value {json.Value} the decoded record (undefined when `done`)
 * @field done {bool} true once no further record remains
 */
export def struct Record {
    value as json.Value,
    done as bool
};

/**
 * Whether the reader is not yet at end-of-file. This is a coarse check: it can
 * report `true` when only trailing blank lines remain, which carry no record.
 * Prefer looping on `readRecord(...).done` - the reliable end signal.
 * @param reader {Reader} the reader
 * @return {bool} true if the file still has unread bytes
 */
export func hasMore(reader as Reader) as bool {
    return not fs.eof($reader.file);
}

/**
 * Read and decode the next record, skipping blank lines. Returns a `Record`:
 * `{value, done: false}` for a record, or `{done: true}` once the stream is
 * exhausted (including when only trailing blank lines remained). Loop until
 * `done` rather than guarding with `hasMore`, which cannot see trailing blanks.
 * Blank lines are those `decode` skips; a line that is not valid JSON throws
 * json's error, its message prefixed with `jsonl: line N:` as in `decode`.
 * @param reader {Reader} the reader
 * @return {Record} the next record, or a `done` marker at end
 */
export func readRecord(reader as Reader) as Record {
    while (not fs.eof($reader.file)) {
        def n as int init channel.recv($reader.lines) + 1;
        channel.send($reader.lines, $n);
        def line as string init trimJson(fs.readLine($reader.file));
        if (not ($line == "")) {
            return Record{value: decodeLine($line, $n), done: false};
        }
    }
    def empty as json.Value init json.decode("null");
    return Record{value: $empty, done: true};
}

/**
 * Close a streaming reader.
 * @param reader {Reader} the reader
 */
export func closeReader(reader as Reader) as null {
    fs.close($reader.file);
}

# --- file-handle streaming (exported) ---------------------------------------

/**
 * Wrap an already-open, read-mode `fs.File` as a streaming reader. Use this when
 * the caller owns the file handle (openReader opens the path for you). The file
 * is a handle, so successive `readValue` calls advance the same stream.
 * @param file {fs.File} an open read-mode file handle
 * @return {Reader} the reader
 */
export func reader(file as fs.File) as Reader {
    return newReader($file);
}

/**
 * Read and decode the next record, skipping blank lines, and return the
 * `json.Value` directly. At end-of-stream this returns a JSON `null`; guard the
 * loop with `not fs.eof(...)` (JSONL written by `writeValue` has one value per
 * line and no trailing blanks) or use `readRecord` when you need the explicit
 * `done` flag to distinguish end-of-stream from a genuine `null` record.
 * @param reader {Reader} the reader
 * @return {json.Value} the next record, or a JSON `null` at end
 */
export func readValue(reader as Reader) as json.Value {
    def rec as Record init readRecord($reader);
    return $rec.value;
}

/**
 * A streaming JSONL writer over an open `fs.File`. Each `writeValue` call appends
 * one compact JSON value terminated by a newline, so a growing log is written
 * without building the whole text in memory. It does not look at what the file
 * already holds: a handle opened to append must be at the start of a line.
 * @field file {fs.File} the underlying open write/append-mode file handle
 */
export def struct Writer {
    file as fs.File
};

/**
 * Wrap an open write/append-mode `fs.File` as a streaming JSONL writer.
 * @param file {fs.File} an open write- or append-mode file handle
 * @return {Writer} the writer
 */
export func writer(file as fs.File) as Writer {
    return Writer{file: $file};
}

/**
 * Append one record to the writer: the compact JSON encoding followed by a
 * newline.
 * @param writer {Writer} the writer
 * @param value {json.Value} the record to append
 */
export func writeValue(writer as Writer, value as json.Value) as null {
    fs.writeString($writer.file, json.encode($value) + "\n");
}

/**
 * Close a streaming writer (closes the underlying file handle).
 * @param writer {Writer} the writer
 */
export func closeWriter(writer as Writer) as null {
    fs.close($writer.file);
}
