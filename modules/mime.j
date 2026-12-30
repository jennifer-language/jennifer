# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.31.0

/**
 * Build and parse MIME messages (RFC 5322 headers + RFC 2045/2046 bodies): a
 * header-and-boundary structure that is exactly the text orchestration a `.j`
 * module does well. The transfer codecs (base64, quoted-printable) are delegated
 * to the `encoding` system library. This is the message-structure foundation the
 * mail clients (SMTP / POP3 / IMAP) build on; it does no networking itself. A
 * `Part` is a leaf (headers + a decoded `body`/`data` with a transfer `encoding`)
 * or a multipart container (headers + child `parts` + a `boundary`); bodies are
 * held decoded as text, encode applies the transfer encoding and parse removes
 * it. RFC 2047 encoded-words are applied automatically on encode and decoded on
 * parse, with `encodeWord` / `decodeWord` exposed for manual use. Every leaf
 * carries its raw decoded `data` (`bytes`), so binary attachments round-trip;
 * `body` is the text view, populated for text parts and decoded per the
 * Content-Type `charset` (UTF-8 by default; ISO-8859 / Windows single-byte
 * codecs are honoured, with a UTF-8 fallback for an unknown label). Attachment
 * filenames are read and written in RFC 2231 extended form (`filename*=`) when
 * they carry non-ASCII characters. Use `walk` / `attachments` / `textBodies` to
 * pull parts out of a received message.
 * @module mime
 * @example
 * use io;
 * import "mime.j" as mime;
 * def msg as mime.Part init mime.text("text/plain", "Hello, monde: café.");
 * $msg = mime.withHeader($msg, "Subject", "Hi");
 * io.printf("%s", mime.encode($msg));
 * def back as mime.Part init mime.parse(mime.encode($msg));
 */

use strings;
use convert;
use encoding;
use regex;
use binary;
use lists;
use maps;
use math;

/**
 * A single header field.
 * @field name {string} the field name (e.g. "Subject")
 * @field value {string} the field value
 */
export def struct Header {
    name as string,
    value as string
};

/**
 * A MIME part: a leaf (`data`/`body` + `encoding`, `parts` empty) or a multipart
 * container (`parts` + `boundary`, `body`/`data` empty).
 * @field headers {list of Header} the part's header fields
 * @field body {string} the decoded text body of a text part ("" for a binary part)
 * @field encoding {string} a leaf's transfer encoding: "7bit" (the default), "8bit",
 *   "binary", "base64" or "quoted-printable", any case; `encode` refuses another
 *   value, "" included (a container's is not read)
 * @field parts {list of Part} the child parts of a multipart container
 * @field boundary {string} the multipart boundary delimiter
 * @field data {bytes} the decoded content of a leaf, byte for byte; of a text part in 7bit, 8bit or
 *   binary with its CRLF line ends as LF
 */
export def struct Part {
    headers as list of Header,
    body as string,
    encoding as string init "7bit",
    parts as list of Part,
    boundary as string,
    data as bytes
};

# --- small text helpers (private) ----------------------------------

func mkHeader(name as string, value as string) {
    return Header{name: $name, value: $value};
}

# crlf normalises any line endings to CRLF (canonical for a MIME message).
func crlf(s as string) {
    def out as string init strings.replace($s, "\r\n", "\n");
    return strings.replace($out, "\n", "\r\n");
}

# stripCR drops a single trailing CR (a line split off a CRLF stream).
func stripCR(line as string) {
    if (strings.endsWith($line, "\r")) {
        return $line[..len($line) - 1];
    }
    return $line;
}

# stripWS removes all spaces, tabs and line breaks (base64 tolerates none on
# decode).
func stripWS(s as string) {
    def out as string init strings.replace($s, "\r", "");
    $out = strings.replace($out, "\n", "");
    $out = strings.replace($out, "\t", "");
    return strings.replace($out, " ", "");
}

# fail throws the module's error for a message whose structure cannot be read
# correctly (a malformed header line, transfer encoding or multipart body).
func fail(msg as string) {
    throw Error{kind: "mime", message: "mime: " + $msg};
}

# stripNL removes CR and LF from a header-bound field so a crafted name or value
# cannot inject or fold an extra header line (RFC 5322 header injection). Applied
# on the build / encode side only (header names and values at serialize time,
# addresses, the disposition filename) - never on the tolerant parse path, which
# must keep accepting whatever it reads.
func stripNL(s as string) {
    def out as string init strings.replace($s, "\r", "");
    return strings.replace($out, "\n", "");
}

# checkBoundary refuses a boundary that would not read back: over RFC 2046's 70
# characters or empty, with a space at its end, or with a character that ends
# the quoted parameter or the delimiter line it is written in.
func checkBoundary(s as string) {
    if (not regex.matches('^[ !#-\[\]-~]{0,69}[!#-\[\]-~]$', $s)) {
        fail("a boundary must be 1 to 70 printable ASCII characters without `\"` and `\\`, " +
            "and not end in a space");
    }
    return;
}

# wrapLines folds a long unbroken string (base64) into 76-column CRLF lines.
# The input is ASCII base64, so slicing by rune index equals slicing by column;
# collecting the 76-char lines and joining once keeps a large attachment linear
# (a per-character `+` would be O(N^2)).
func wrapLines(s as string) {
    def n as int init len($s);
    def lines as list of string init [];
    def i as int init 0;
    while ($i < $n) {
        def end as int init $i + 76;
        if ($end > $n) {
            $end = $n;
        }
        $lines[] = $s[$i..$end];
        $i = $end;
    }
    return strings.join($lines, "\r\n");
}

# --- transfer encoding (private) -----------------------------------

# The transfer encodings `encode` writes, lower case.
def const ENCODINGS as list of string init ["7bit", "8bit", "binary", "base64", "quoted-printable"];

def const LF as bytes init encoding.encode("utf-8", "\n");
def const CRLF as bytes init encoding.encode("utf-8", "\r\n");
def const LF_DASHES as bytes init encoding.encode("utf-8", "\n--");
def const DASHES as bytes init encoding.encode("utf-8", "--");

# octets is the bytes of an octet string, one character per byte (the form header
# lines are parsed in); octetString is its inverse.
func octets(s as string) as bytes {
    return encoding.encode("iso-8859-1", $s);
}

func octetString(b as bytes) as string {
    return encoding.decode("iso-8859-1", $b);
}

# emptyBytes returns an empty `bytes` value (for the `data:` slot of a container
# part, which has no leaf content).
func emptyBytes() {
    def b as bytes;
    return $b;
}

# isSharedKind reports whether an error kind has the same meaning everywhere, so
# a handler that rewraps or swallows errors passes it on.
func isSharedKind(kind as string) as bool {
    return $kind == "limit" or $kind == "timeout" or $kind == "closed" or $kind == "cancelled";
}

# lineFeeds writes each CRLF as LF.
func lineFeeds(raw as bytes) as bytes {
    if (not binary.contains($raw, CRLF)) {
        return $raw;
    }
    return octets(strings.replace(octetString($raw), "\r\n", "\n"));
}

# decodeBytes reverses the transfer encoding of a body to the raw content bytes.
# It never forces UTF-8, so a binary attachment survives intact.
# A body that is not valid for its declared encoding cannot be read correctly,
# so it throws kind "mime" rather than hand the caller undecoded base64 as if it
# were the content. Any other transfer
# encoding (7bit, 8bit, binary, or an unrecognised label, which RFC 2045 says to
# treat as opaque data) is taken as is.
func decodeBytes(raw as bytes, enc as string) as bytes {
    def e as string init strings.lower(strings.trim($enc));
    if ($e != "base64" and $e != "quoted-printable") {
        return $raw;
    }
    # The codecs refuse malformed input as kind "encoding"; other kinds
    # ("limit") pass on.
    try {
        if ($e == "base64") {
            return encoding.fromText("base64", stripWS(octetString($raw)));
        }
        return encoding.fromText("quoted-printable", escapeOctets(octetString($raw)));
    } catch (err) {
        if ($err.kind != "encoding") {
            throw $err;
        }
    }
    fail("malformed " + $e + " body");
}

# escapeOctets writes the raw 8-bit octets a quoted-printable body should not
# carry, but may, as the `=XX` escapes that stand for them.
func escapeOctets(raw as string) {
    if (isAsciiText($raw)) {
        return $raw;
    }
    def out as string init $raw;
    for (def code in 128..256) {
        $out = strings.replace($out, convert.fromCodepoint($code), "=" + hexByte($code));
    }
    return $out;
}

# --- header lookup (private) ---------------------------------------

# findHeader returns the value of the named header (case-insensitive) or "".
func findHeader(headers as list of Header, name as string) {
    def lname as string init strings.lower($name);
    for (def h in $headers) {
        if (strings.lower($h.name) == $lname) {
            return $h.value;
        }
    }
    return "";
}

# setHeaderIn returns the header list with `name` set (replaced if present,
# else appended).
func setHeaderIn(headers as list of Header, name as string, value as string) {
    def out as list of Header init [];
    def lname as string init strings.lower($name);
    def found as bool init false;
    for (def h in $headers) {
        if (strings.lower($h.name) == $lname) {
            $out[] = mkHeader($h.name, $value);
            $found = true;
        } else {
            $out[] = $h;
        }
    }
    if (not $found) {
        $out[] = mkHeader($name, $value);
    }
    return $out;
}

# --- content-type parsing (private) --------------------------------

# typeOnly is the media type without parameters ("text/plain" from
# "text/plain; charset=utf-8").
func typeOnly(ct as string) {
    def semi as int init strings.indexOf($ct, ";");
    if ($semi >= 0) {
        return strings.trim($ct[..$semi]);
    }
    return strings.trim($ct);
}

# extractBoundary reads the `boundary` parameter of a Content-Type, quoted or
# bare, or "" when absent. It is matched as a whole parameter name (getParam),
# so an `xboundary=` parameter before it is not taken for it.
func extractBoundary(ct as string) {
    return getParam($ct, "boundary");
}

# --- header parsing (private) --------------------------------------

# splitHeaderLine parses one unfolded `Name: value` line. A line without a
# colon, or with a field name that is empty or holds a space or control
# character (RFC 5322 2.2), is not a header field: kind "mime".
func splitHeaderLine(line as string) {
    def idx as int init strings.indexOf($line, ":");
    if ($idx < 0) {
        fail("header line without a colon");
    }
    def name as string init strings.trim($line[..$idx]);
    if (not regex.matches("^[!-9;-~]+$", $name)) {
        fail("malformed header field name");
    }
    def value as string init strings.trim($line[$idx + 1..]);
    return mkHeader($name, $value);
}

# headerText reads one header line's octets: UTF-8 (RFC 6532), or, when they are
# no valid UTF-8, the ASCII characters with U+FFFD for every other octet, whose
# charset nothing names.
func headerText(line as string) {
    if (isAsciiText($line)) {
        return $line;
    }
    def raw as bytes init octets($line);
    if (isUtf8($raw)) {
        return encoding.decode("utf-8", $raw);
    }
    return regex.replace('[^\x00-\x7f]', $line, "\uFFFD");
}

# parseHeaders parses the lines of a header block, unfolding continuation lines
# (those that begin with whitespace) into the field above.
func parseHeaders(lines as list of string) {
    def hs as list of Header init [];
    # A folded header's continuation lines are collected and joined once at
    # flush, so unfolding a header across many lines never re-copies the
    # accumulated value per line.
    def cur as list of string init [];
    def size as int init 0;
    def started as bool init false;
    for (def line in $lines) {
        def l as string init headerText(stripCR($line));
        def folds as bool init strings.startsWith($l, " ") or strings.startsWith($l, "\t");
        if (len($l) > 0 and $folds) {
            $cur[] = strings.trim($l);
            $started = true;
            $size = $size + len($l);
        } else {
            if ($started) {
                $hs[] = splitHeaderLine(strings.join($cur, " "));
            }
            $cur = [$l];
            $started = len($l) > 0;
            $size = len($l);
        }
        if ($size > MAX_FIELD) {
            throw Error{
                kind: "limit",
                message: "mime: a header field of more than {MAX_FIELD} characters"
            };
        }
    }
    if ($started) {
        $hs[] = splitHeaderLine(strings.join($cur, " "));
    }
    return $hs;
}

# --- RFC 2047 encoded-words (exported + private) -------------------

# isAsciiText reports whether `s` is pure ASCII (no encoded-word needed).
func isAsciiText(s as string) {
    return encoding.isAscii(encoding.encode("utf-8", $s));
}

# isBlank reports whether `s` is empty or only linear whitespace.
func isBlank(s as string) {
    return regex.matches("^[ \t\r\n]*$", $s);
}

# encodeWordChunk wraps one rune-safe slice as a single UTF-8 B encoded-word.
func encodeWordChunk(s as string) {
    def b as bytes init encoding.encode("utf-8", $s);
    return "=?UTF-8?B?" + encoding.toText("base64", $b) + "?=";
}

/**
 * Render `text` as one or more RFC 2047 UTF-8 base64 encoded-words, each kept
 * under the 75-character limit (split on rune boundaries, never mid-character)
 * and folded with CRLF + space when more than one is needed.
 * @param text {string} the text to encode
 * @return {string} the encoded-word sequence
 */
export func encodeWord(text as string) as string {
    def words as list of string init [];
    def chunk as string init "";
    def chunkBytes as int init 0;
    for (def ch in strings.chars($text)) {
        def w as int init len(encoding.encode("utf-8", $ch));
        if ($chunkBytes + $w > 45 and $chunkBytes > 0) {
            $words[] = encodeWordChunk($chunk);
            $chunk = "";
            $chunkBytes = 0;
        }
        $chunk = $chunk + $ch;
        $chunkBytes = $chunkBytes + $w;
    }
    $words[] = encodeWordChunk($chunk);
    return strings.join($words, "\r\n ");
}

# hexDigit maps one hex character to its value (0..15), or -1.
func hexDigit(c as string) {
    return strings.indexOf("0123456789abcdef", strings.lower($c));
}

# decodeQ decodes RFC 2047 "Q" text ("_"=space, "=XX"=byte) to bytes. An `=`
# without two hex digits, or a character that is not ASCII, is malformed: kind
# "mime".
func decodeQ(text as string) {
    def out as bytes;
    def cs as list of string init strings.chars($text);
    def n as int init len($cs);
    def i as int init 0;
    while ($i < $n) {
        def ch as string init $cs[$i];
        if ($ch == "_") {
            $out[] = 32;
            $i = $i + 1;
        } elseif ($ch == "=") {
            if ($i + 2 >= $n or hexDigit($cs[$i + 1]) < 0 or hexDigit($cs[$i + 2]) < 0) {
                fail("malformed escape in a Q encoded-word");
            }
            $out[] = hexDigit($cs[$i + 1]) * 16 + hexDigit($cs[$i + 2]);
            $i = $i + 3;
        } else {
            def code as int init convert.toCodepoint($ch);
            if ($code > 127) {
                fail("a Q encoded-word holds a character that is not ASCII");
            }
            $out[] = $code;
            $i = $i + 1;
        }
    }
    return $out;
}

# decodeCharset turns decoded bytes into a string per the encoded-word charset.
func decodeCharset(raw as bytes, charset as string) {
    if ($charset == "utf-8" or $charset == "utf8") {
        return encoding.decode("utf-8", $raw);
    }
    if ($charset == "us-ascii" or $charset == "ascii") {
        return encoding.decode("ascii", $raw);
    }
    return encoding.decode($charset, $raw);
}

# isUtf8 reports whether `raw` is valid UTF-8.
func isUtf8(raw as bytes) {
    try {
        encoding.lenRunes($raw);
    } catch (e) {
        if ($e.kind != "encoding") {
            throw $e;
        }
        return false;
    }
    return true;
}

# safeCharset decodes bytes to text per `charset`. An empty, UTF-8 or US-ASCII
# label is read as UTF-8 (a superset of ASCII); a label the `encoding` library
# has a codec for is decoded with it. Bytes that are not valid in such a
# charset are a malformed body: kind "mime". A label with no codec (a
# multibyte legacy charset such as shift_jis) is read as UTF-8 when the bytes
# are valid UTF-8 and otherwise gives "" (the caller keeps the exact bytes).
func safeCharset(raw as bytes, charset as string) {
    def cs as string init strings.lower(strings.trim($charset));
    if (len($cs) == 0 or $cs == "utf-8" or $cs == "utf8" or $cs == "us-ascii" or $cs == "ascii") {
        if (not isUtf8($raw)) {
            fail("text is not valid UTF-8");
        }
        return encoding.decode("utf-8", $raw);
    }
    if (lists.contains(encoding.codecs(), $cs)) {
        try {
            return encoding.decode($cs, $raw);
        } catch (e) {
            if (isSharedKind($e.kind)) {
                throw $e;
            }
            fail("text is not valid " + $cs);
        }
    }
    if (isUtf8($raw)) {
        return encoding.decode("utf-8", $raw);
    }
    return "";
}

# decodeOneWord decodes a single encoded-word's (charset, encoding, text) triple.
# The charset may carry a language (`UTF-8*en`, RFC 2231 5), which is dropped.
func decodeOneWord(label as string, enc as string, text as string) {
    def charset as string init $label;
    def star as int init strings.indexOf($label, "*");
    if ($star >= 0) {
        $charset = $label[..$star];
    }
    def up as string init strings.upper($enc);
    def raw as bytes;
    if ($up == "B") {
        $raw = encoding.fromText("base64", stripWS($text));
    } else {
        $raw = decodeQ($text);
    }
    return decodeCharset($raw, strings.lower($charset));
}

/**
 * Decode every RFC 2047 encoded-word in `value`, dropping the linear whitespace
 * that separates two adjacent encoded-words (as a reader should). A word that
 * fails to decode is left verbatim, as RFC 2047 6.3 says to.
 * @param value {string} the header value possibly carrying encoded-words
 * @return {string} the decoded text
 */
export func decodeWord(value as string) as string {
    def pat as string init "=\\?([^?]+)\\?([BbQq])\\?([^?]*)\\?=";
    def ms as list of regex.Match init regex.findAll($pat, $value);
    if (len($ms) == 0) {
        return $value;
    }
    # Each between-run and decoded word is appended and the sequence joined once,
    # so a value carrying many encoded-words never re-copies the accumulated
    # result per word.
    def chunks as list of string init [];
    def prevEnd as int init 0;
    def prevWord as bool init false;
    for (def m in $ms) {
        def between as string init $value[$prevEnd..$m.start];
        if (not ($prevWord and isBlank($between))) {
            $chunks[] = $between;
        }
        def decoded as string init $value[$m.start..$m.end];
        try {
            $decoded = decodeOneWord($m.groups[0], $m.groups[1], $m.groups[2]);
        } catch (e) {
            if (isSharedKind($e.kind)) {
                throw $e;
            }
        }
        $chunks[] = $decoded;
        $prevEnd = $m.end;
        $prevWord = true;
    }
    $chunks[] = $value[$prevEnd..];
    return strings.join($chunks, "");
}

# isEncodedWordHeader reports whether a header is an unstructured field whose
# encoded-words are decoded on parse and written on encode.
func isEncodedWordHeader(name as string) {
    def n as string init strings.lower($name);
    return $n == "subject" or $n == "comments";
}

# isAddressHeader reports whether a header holds mailbox addresses.
func isAddressHeader(name as string) {
    def n as string init strings.lower($name);
    if ($n == "from" or $n == "to" or $n == "cc") {
        return true;
    }
    return $n == "bcc" or $n == "reply-to" or $n == "sender";
}

# scanQuotes returns whether the position after `s` is inside a quoted string,
# given whether the one before it was.
func scanQuotes(s as string, inQuote as bool) {
    def quoted as bool init $inQuote;
    def esc as bool init false;
    for (def m in regex.findAll('[\\"]|[^\\"]+', $s)) {
        if ($esc) {
            # A backslash escapes one character: a `\` or `"` of its own match,
            # or the first of a run.
            $esc = false;
        } elseif ($m.text == "\\") {
            $esc = $quoted;
        } elseif ($m.text == "\"") {
            $quoted = not $quoted;
        }
    }
    return $quoted;
}

# quoteText escapes `\` and `"` for the inside of a quoted string.
func quoteText(s as string) {
    # `\` first, so the backslash escaping a `"` is not doubled; a lone trailing
    # `\` would otherwise escape the closing quote.
    return strings.replace(strings.replace($s, "\\", "\\\\"), "\"", "\\\"");
}

# decodeAddressHeader decodes the encoded-words of an address-list header. RFC
# 2047 6.2 reads the address syntax first, so a decoded phrase never becomes
# part of it: one that holds a character with a meaning in an address (`,`, `<`,
# `@`, ...) comes back as a quoted string, and one the sender had put in quotes
# is escaped. An encoded-word inside `<...>` is no phrase and stays as it is.
func decodeAddressHeader(value as string) {
    def word as string init '=\?[^?]+\?[BbQq]\?[^?]*\?=';
    def chunks as list of string init [];
    def prevEnd as int init 0;
    def inQuote as bool init false;
    def inAngle as bool init false;
    for (def m in regex.findAll($word + '(?:[ \t]*' + $word + ')*', $value)) {
        def between as string init $value[$prevEnd..$m.start];
        $chunks[] = $between;
        $inQuote = scanQuotes($between, $inQuote);
        def open as int init strings.lastIndexOf($between, "<");
        def shut as int init strings.lastIndexOf($between, ">");
        if (not $inQuote and $open != $shut) {
            $inAngle = $open > $shut;
        }
        def decoded as string init $m.text;
        if (not $inAngle or $inQuote) {
            $decoded = decodeWord($m.text);
        }
        if ($decoded != $m.text and $inQuote) {
            $decoded = quoteText($decoded);
        } elseif ($decoded != $m.text and regex.matches('[()<>\[\]:;@\\,"]', $decoded)) {
            $decoded = "\"" + quoteText($decoded) + "\"";
        }
        $chunks[] = $decoded;
        $prevEnd = $m.end;
    }
    $chunks[] = $value[$prevEnd..];
    return strings.join($chunks, "");
}

# autoDecodeHeaders decodes encoded-words in the header fields that may carry
# them, leaving structured fields (Message-ID, Date, Content-*) untouched.
func autoDecodeHeaders(headers as list of Header) {
    def out as list of Header init [];
    for (def h in $headers) {
        if (isAddressHeader($h.name)) {
            $out[] = mkHeader($h.name, decodeAddressHeader($h.value));
        } elseif (isEncodedWordHeader($h.name)) {
            $out[] = mkHeader($h.name, decodeWord($h.value));
        } else {
            $out[] = $h;
        }
    }
    return $out;
}

# unquote strips a surrounding quoted-string and reverses RFC 5322 quoting: a
# backslash escapes the following character, so `\"` -> `"` and `\\` -> `\` (the
# inverse of the escaping `attachment` applies). A value that is not a
# quoted-string is returned unchanged.
func unquote(s as string) {
    if (not (len($s) >= 2 and strings.startsWith($s, "\"") and strings.endsWith($s, "\""))) {
        return $s;
    }
    def cs as list of string init strings.chars($s[1..len($s) - 1]);
    def n as int init len($cs);
    def out as list of string init [];
    def i as int init 0;
    while ($i < $n) {
        if ($cs[$i] == "\\" and $i + 1 < $n) {
            $out[] = $cs[$i + 1];
            $i = $i + 2;
        } else {
            $out[] = $cs[$i];
            $i = $i + 1;
        }
    }
    return strings.join($out, "");
}

# splitTopLevelCommas splits an address-list value on commas that are outside a
# quoted display name (a comma inside `"Last, First"` is not a separator, nor
# is one after a `\"` in it).
func splitTopLevelCommas(s as string) {
    def out as list of string init [];
    def cur as list of string init [];
    def inQuote as bool init false;
    def esc as bool init false;
    for (def c in strings.chars($s)) {
        if ($esc) {
            $esc = false;
        } elseif ($c == "\\") {
            $esc = $inQuote;
        } elseif ($c == "\"") {
            $inQuote = not $inQuote;
        } elseif ($c == "," and not $inQuote) {
            $out[] = strings.join($cur, "");
            $cur = [];
            continue;
        }
        $cur[] = $c;
    }
    $out[] = strings.join($cur, "");
    return $out;
}

# phraseText is the text of a display name: each quoted string in it without
# its quotes and escapes (`"Doe, J" Smith` is a phrase of two words).
func phraseText(phrase as string) {
    def out as list of string init [];
    def inQuote as bool init false;
    def esc as bool init false;
    for (def c in strings.chars($phrase)) {
        if ($esc) {
            $esc = false;
        } elseif ($c == "\\" and $inQuote) {
            $esc = true;
            continue;
        } elseif ($c == "\"") {
            $inQuote = not $inQuote;
            continue;
        }
        $out[] = $c;
    }
    return strings.join($out, "");
}

# angleStart is the position of the `<` that opens a mailbox's address, not one
# inside a quoted display name, or -1.
func angleStart(value as string) {
    def at as int init strings.indexOf($value, "<");
    while ($at >= 0 and scanQuotes($value[..$at], false)) {
        $at = strings.indexOf($value, "<", $at + 1);
    }
    return $at;
}

# encodeOneAddress encodes a non-ASCII display name in a single `Name <addr>`
# mailbox (or a bare non-ASCII phrase), leaving the address alone.
func encodeOneAddress(value as string) {
    def lt as int init angleStart($value);
    if ($lt < 0) {
        if (isAsciiText($value)) {
            return $value;
        }
        return encodeWord(phraseText($value));
    }
    def phrase as string init strings.trim($value[..$lt]);
    if (isAsciiText($phrase)) {
        return $value;
    }
    def addr as string init $value[$lt..];
    return encodeWord(phraseText($phrase)) + " " + $addr;
}

# encodeAddressHeader encodes each mailbox of an address-list header, so an
# international display name survives even in a multi-address To / Cc / From
# (splitting on top-level commas rather than bailing out on the first comma,
# which would serialize the whole value as raw 8-bit).
func encodeAddressHeader(value as string) {
    def encoded as list of string init [];
    for (def part in splitTopLevelCommas($value)) {
        $encoded[] = encodeOneAddress(strings.trim($part));
    }
    return strings.join($encoded, ", ");
}

# encodeHeaderValue applies encoded-word encoding to a non-ASCII header value
# that may carry one; ASCII values and structured fields pass through unchanged.
func encodeHeaderValue(name as string, value as string) {
    if (isAsciiText($value)) {
        return $value;
    }
    if (isEncodedWordHeader($name)) {
        return encodeWord($value);
    }
    if (isAddressHeader($name)) {
        return encodeAddressHeader($value);
    }
    return $value;
}

# --- header folding (private) --------------------------------------

# MAX_LINE is RFC 5322 2.1.1's limit on a line, without its CRLF; FOLD_LINE is
# the length it recommends.
def const MAX_LINE as int init 998;
def const FOLD_LINE as int init 78;

# foldAt joins `segments` with a space, or with a line break and a space where
# the line would grow past `width`. `first` characters are on the line already.
func foldAt(segments as list of string, first as int, width as int) {
    def out as list of string init [];
    def used as int init $first;
    for (def seg in $segments) {
        if (len($out) == 0) {
            $out[] = $seg;
            $used = $used + len($seg);
        } elseif ($used + 1 + len($seg) > $width) {
            $out[] = "\r\n " + $seg;
            $used = 1 + len($seg);
        } else {
            $out[] = " " + $seg;
            $used = $used + 1 + len($seg);
        }
    }
    return strings.join($out, "");
}

# longestLine is the length of the longest line of a folded header field.
func longestLine(field as string) {
    def longest as int init 0;
    for (def line in strings.split($field, "\r\n")) {
        $longest = math.max($longest, len($line));
    }
    return $longest;
}

# wordSegments splits a value between adjacent encoded-words, and between an
# encoded-word and the address after it.
func wordSegments(value as string) {
    def marked as string init strings.replace($value, "?= =?", "?=\n=?");
    return strings.split(strings.replace($marked, "?= <", "?=\n<"), "\n");
}

# headerLine renders one header field, without its last line break. A field over
# 78 characters is folded where the text says the same without the break: after
# the comma of an address list and between encoded-words. One that then still
# has a line over 998 characters, which RFC 5322 forbids, is folded at its
# spaces; a subject without enough of them is sent as encoded-words.
func headerLine(h as Header) {
    # CR/LF stripped from both name and value at the serialize choke point, so
    # no header field can inject an extra line into the message.
    def name as string init stripNL($h.name) + ": ";
    def value as string init stripNL(encodeHeaderValue($h.name, $h.value));
    if (len($name) + len($value) <= FOLD_LINE) {
        return $name + $value;
    }
    def segments as list of string init [];
    if (isAddressHeader($h.name)) {
        def boxes as list of string init splitTopLevelCommas($value);
        for (def i in 0..len($boxes)) {
            def box as string init strings.trim($boxes[$i]);
            if ($i + 1 < len($boxes)) {
                $box = $box + ",";
            }
            $segments = lists.concat($segments, wordSegments($box));
        }
    } else {
        $segments = wordSegments($value);
    }
    def line as string init $name + foldAt($segments, len($name), FOLD_LINE);
    if (longestLine($line) <= MAX_LINE) {
        return $line;
    }
    $line = $name + foldAt(strings.split($value, " "), len($name), FOLD_LINE);
    if (longestLine($line) <= MAX_LINE) {
        return $line;
    }
    if (isEncodedWordHeader($h.name)) {
        return $name + encodeWord($h.value);
    }
    fail("the header " + $h.name +
        " has more than {MAX_LINE} characters without a space to fold it");
}

# --- building (exported) -------------------------------------------

# hasLongLine reports whether a line of `s` is longer than MAX_LINE characters
# (a CR before the LF does not count).
func hasLongLine(s as string) {
    if (len($s) <= MAX_LINE) {
        return false;
    }
    for (def line in strings.split($s, "\n")) {
        if (len(stripCR($line)) > MAX_LINE) {
            return true;
        }
    }
    return false;
}

/**
 * Build a leaf text part; the body is sent 7bit when ASCII with no line over
 * 998 characters (RFC 5322 2.1.1), else quoted-printable, whose soft line
 * breaks keep every line short. `charset=utf-8` is appended to the content
 * type.
 * @param contentType {string} the media type (e.g. "text/plain")
 * @param body {string} the decoded text body
 * @return {Part} the leaf text part
 */
export func text(contentType as string, body as string) as Part {
    def enc as string init "7bit";
    if (not encoding.isAscii(encoding.encode("utf-8", $body)) or hasLongLine($body)) {
        $enc = "quoted-printable";
    }
    def hs as list of Header init [];
    $hs[] = mkHeader("Content-Type", $contentType + "; charset=utf-8");
    $hs[] = mkHeader("Content-Transfer-Encoding", $enc);
    return Part{
        headers: $hs,
        body: $body,
        encoding: $enc,
        parts: [],
        boundary: "",
        data: encoding.encode("utf-8", $body)
    };
}

/**
 * Build a base64 leaf part with a filename. `body` is text content (UTF-8);
 * binary bodies are not yet supported.
 * @param filename {string} the attachment filename
 * @param contentType {string} the media type
 * @param body {string} the text content to attach
 * @return {Part} the attachment part
 */
export func attachment(filename as string, contentType as string, body as string) as Part {
    def hs as list of Header init [];
    $hs[] = mkHeader("Content-Type", $contentType);
    $hs[] = mkHeader("Content-Transfer-Encoding", "base64");
    $hs[] = mkHeader(
        "Content-Disposition",
        "attachment; " + dispositionFilename("filename", $filename));
    return Part{
        headers: $hs,
        body: $body,
        encoding: "base64",
        parts: [],
        boundary: "",
        data: encoding.encode("utf-8", $body)
    };
}

/**
 * Build a base64 attachment part from raw `bytes` (images, PDFs, any binary).
 * The binary counterpart to `attachment`; `encode` base64-wraps the data and
 * `parse` restores it, so it round-trips intact.
 * @param filename {string} the attachment filename
 * @param contentType {string} the media type (e.g. "image/png")
 * @param data {bytes} the raw file content
 * @return {Part} the attachment part
 */
export func attachmentBytes(filename as string, contentType as string, data as bytes) as Part {
    def hs as list of Header init [];
    $hs[] = mkHeader("Content-Type", $contentType);
    $hs[] = mkHeader("Content-Transfer-Encoding", "base64");
    $hs[] = mkHeader(
        "Content-Disposition",
        "attachment; " + dispositionFilename("filename", $filename));
    return Part{headers: $hs, body: "", encoding: "base64", parts: [], boundary: "", data: $data};
}

/**
 * Build a container part; every child ships under one `boundary`.
 * @param subtype {string} the multipart subtype (e.g. "mixed", "alternative")
 * @param parts {list of Part} the child parts
 * @param boundary {string} the boundary delimiter separating children
 * @return {Part} the multipart container part
 * @throws {Error} kind "mime" for a boundary that is not 1 to 70 printable ASCII characters, holds
 *   a `"` or `\`, or ends in a space
 */
export func multipartOf(subtype as string, parts as list of Part, boundary as string) as Part {
    checkBoundary($boundary);
    def hs as list of Header init [];
    $hs[] = mkHeader("Content-Type", "multipart/" + $subtype + "; boundary=\"" + $boundary + "\"");
    return Part{
        headers: $hs,
        body: "",
        encoding: "",
        parts: $parts,
        boundary: $boundary,
        data: emptyBytes()
    };
}

/**
 * Return a copy of the part with `name` set (replaced or appended).
 * @param part {Part} the part to copy
 * @param name {string} the header name to set
 * @param value {string} the header value
 * @return {Part} the updated copy
 */
export func withHeader(part as Part, name as string, value as string) as Part {
    def np as Part init $part;
    $np.headers = setHeaderIn($part.headers, $name, $value);
    return $np;
}

# --- encoding (exported) -------------------------------------------

# encodeMultipart renders a container. A child whose encoded form has a line
# starting with `--<boundary>` (a 7bit or quoted-printable body, a header, or
# a nested container whose boundary has this one as a prefix) would end its
# part early and inject parts of its own (RFC 2046 5.1.1), so it is refused:
# the caller chose the boundary, and only a different one makes the message
# readable as built.
func encodeMultipart(p as Part) {
    checkBoundary($p.boundary);
    # Each child is rendered into the list and the list joined once, so the
    # growing message is never re-copied per attachment - O(N^2) in the total
    # message size for a multi-attachment message otherwise.
    def delim as string init "--" + $p.boundary;
    def chunks as list of string init [];
    for (def sub in $p.parts) {
        def child as string init encode($sub);
        # A bare CR counts as a line break too: smtp turns it into CRLF.
        if (strings.startsWith($child, $delim) or strings.contains($child, "\n" + $delim) or
            strings.contains($child, "\r" + $delim)) {
            fail("a child part contains a line starting with the boundary delimiter " + $delim +
                "; choose another boundary");
        }
        $chunks[] = $delim + "\r\n" + $child + "\r\n";
    }
    return strings.join($chunks, "") + $delim + "--\r\n";
}

# setCharset returns a Content-Type value with its charset parameter replaced.
func setCharset(contentType as string, charset as string) {
    def out as list of string init [typeOnly($contentType)];
    for (def p in splitParams($contentType)) {
        def value as string init $p.value;
        if ($p.name == "charset") {
            $value = $charset;
        }
        $out[] = $p.name + "=\"" + quoteText($value) + "\"";
    }
    return strings.join($out, "; ");
}

# isTextType reports whether a Content-Type value names text; a part without one
# is text/plain.
func isTextType(contentType as string) {
    def ct as string init strings.lower(typeOnly($contentType));
    return len($ct) == 0 or strings.startsWith($ct, "text/");
}

# decodesTo reports whether `raw` read in `charset` is the text `body`.
func decodesTo(raw as bytes, charset as string, body as string) {
    try {
        return safeCharset($raw, $charset) == $body;
    } catch (e) {
        if ($e.kind != "mime") {
            throw $e;
        }
    }
    return false;
}

# Leaf is the content of a leaf as `encode` writes it, with the headers that
# describe it.
def struct Leaf {
    headers as list of Header,
    raw as bytes,
    text as bool
};

# leafContent picks the bytes of a leaf. `data` holds them as they were read or
# built; a `body` that no longer says the same was changed by the caller and
# wins, in the declared charset, or in UTF-8 (and then declared as such) when
# that charset has no codec or no such character.
func leafContent(part as Part) as Leaf {
    def ct as string init findHeader($part.headers, "Content-Type");
    def isText as bool init isTextType($ct);
    def data as bytes init $part.data;
    if (strings.startsWith(strings.lower(typeOnly($ct)), "message/")) {
        # A message has CRLF line ends, and may not be put in base64.
        $data = octets(crlf(octetString($data)));
    }
    def leaf as Leaf init Leaf{
        headers: $part.headers,
        raw: $data,
        text: $isText or len($part.body) > 0
    };
    def charset as string init "";
    if ($isText) {
        $charset = strings.lower(strings.trim(getParam($ct, "charset")));
    }
    if (len($part.body) == 0 or
        (len($part.data) > 0 and decodesTo($part.data, $charset, $part.body))) {
        return $leaf;
    }
    $leaf.raw = encoding.encode("utf-8", $part.body);
    if (len($charset) == 0 or decodesTo($leaf.raw, $charset, $part.body)) {
        return $leaf;
    }
    if (lists.contains(encoding.codecs(), $charset)) {
        def raw as bytes;
        try {
            $raw = encoding.encode($charset, $part.body);
        } catch (e) {
            if (isSharedKind($e.kind)) {
                throw $e;
            }
        }
        if (len($raw) > 0) {
            $leaf.raw = $raw;
            return $leaf;
        }
    }
    $leaf.headers = setHeaderIn($part.headers, "Content-Type", setCharset($ct, "utf-8"));
    return $leaf;
}

# fitsEncoding reports whether a leaf can be written in the transfer encoding
# `enc`. Without an encoding the content must fit in a string, whose bytes are
# UTF-8, with no line over 998 characters, and be ASCII for 7bit; and content
# that is not text must have no line end but CRLF, since every other one is
# written as CRLF.
func fitsEncoding(leaf as Leaf, enc as string) {
    if ($enc == "base64" or $enc == "quoted-printable") {
        return true;
    }
    if (not $leaf.text) {
        def lone as string init strings.replace(octetString($leaf.raw), "\r\n", "");
        if (strings.contains($lone, "\r") or strings.contains($lone, "\n")) {
            return false;
        }
    }
    if (not encoding.isAscii($leaf.raw) and ($enc == "7bit" or not isUtf8($leaf.raw))) {
        return false;
    }
    return not hasLongLine(encoding.decode("utf-8", $leaf.raw));
}

# encodeLeaf renders a leaf: its headers and its content in the declared
# transfer encoding, or, when the content does not fit that one, in
# quoted-printable (text) or base64, which the header then names.
func encodeLeaf(part as Part, declared as string) {
    def leaf as Leaf init leafContent($part);
    def enc as string init $declared;
    if (not fitsEncoding($leaf, $enc)) {
        $enc = "base64";
        if ($leaf.text) {
            $enc = "quoted-printable";
        }
    }
    def named as string init strings.lower(strings.trim(
        findHeader($leaf.headers, "Content-Transfer-Encoding")));
    if ($named != $enc and not (len($named) == 0 and $enc == "7bit")) {
        $leaf.headers = setHeaderIn($leaf.headers, "Content-Transfer-Encoding", $enc);
    }
    def head as string init renderHeaders($leaf.headers);
    if ($enc == "base64") {
        return $head + wrapLines(encoding.toText("base64", $leaf.raw));
    }
    if ($enc == "quoted-printable") {
        # The codec keeps a CRLF as a line break and escapes a lone LF, so text
        # gets CRLF line ends and other content keeps its bytes.
        if ($leaf.text) {
            $leaf.raw = octets(crlf(octetString($leaf.raw)));
        }
        return $head + encoding.toText("quoted-printable", $leaf.raw);
    }
    return $head + crlf(encoding.decode("utf-8", $leaf.raw));
}

# renderHeaders renders a header block with the blank line that ends it. The
# lines are joined once, so a part with many headers stays linear.
func renderHeaders(headers as list of Header) {
    def lines as list of string init [];
    for (def h in $headers) {
        $lines[] = headerLine($h) + "\r\n";
    }
    $lines[] = "\r\n";
    return strings.join($lines, "");
}

/**
 * Serialize a part (and its subtree) to a MIME message string with CRLF line
 * endings and the declared transfer encodings applied. A leaf is written from
 * its `data`, unless its `body` was changed; when the content does not fit the
 * declared charset or transfer encoding (an 8bit part that is not UTF-8, a line
 * over 998 characters), the headers name the one that was used instead. A header
 * field over 78 characters is folded.
 * @param part {Part} the part to serialize
 * @return {string} the encoded MIME message
 * @throws {Error} kind "mime" when a child of a multipart container has a line
 *   starting with `--` and the container's boundary (it would split the part;
 *   choose another boundary), a boundary is one `multipartOf` refuses, a leaf's `encoding`
 *   is not one `Part` lists, or a header has over 998 characters without a space to fold it
 */
export func encode(part as Part) as string {
    if (len($part.boundary) > 0) {
        return renderHeaders($part.headers) + encodeMultipart($part);
    }
    def enc as string init strings.lower(strings.trim($part.encoding));
    if (not lists.contains(ENCODINGS, $enc)) {
        fail("unknown transfer encoding \"" + $part.encoding +
            "\" (want 7bit, 8bit, binary, base64 or quoted-printable)");
    }
    return encodeLeaf($part, $enc);
}

# --- parsing (exported) --------------------------------------------

# Maximum multipart nesting the parser descends into. A message nested deeper
# throws kind "limit" (an opaque leaf at the cap would silently hide the parts
# below it). Real mail nests only a handful of levels.
def const MAX_MIME_DEPTH as int init 100;

# MAX_PARTS caps the body parts of one message over all levels: an empty part
# costs its sender 5 bytes and the reader a Part.
def const MAX_PARTS as int init 10000;

# MAX_HEADER_LINES caps the header lines of one message over all levels, and
# MAX_FIELD the length of one unfolded field, for the same reason.
def const MAX_HEADER_LINES as int init 100000;
def const MAX_FIELD as int init 1048576;

/**
 * Read a MIME message string into a Part tree: headers are unfolded, a multipart
 * body is split on its boundary (recursively), and a leaf body is
 * transfer-decoded. A message whose structure cannot be read correctly throws.
 * The string's UTF-8 bytes are the message; one that is not UTF-8 (an 8bit part
 * in a legacy charset) is read with `parseBytes`.
 * @param text {string} the MIME message text
 * @return {Part} the parsed part tree
 * @throws {Error} kind "mime" for a header line without a colon (or with a
 *   malformed field name), a multipart type without a boundary, a multipart
 *   body without its closing delimiter or without a part, a malformed base64 /
 *   quoted-printable body, or a text body that is not valid in its declared
 *   charset; kind "limit" for multipart nesting deeper than 100, more than
 *   10000 parts or 100000 header lines, or a header field over 1 MiB
 */
export func parse(text as string) as Part {
    return parseOctets(encoding.encode("utf-8", $text));
}

/**
 * Read a raw MIME message into a Part tree, whatever its charsets: the form to
 * use on received mail (`pop.retrieveBytes`, `imap.fetchBytes`). An 8bit body is
 * decoded from its bytes in the declared charset. Header lines are UTF-8 (RFC
 * 6532); in one that is not, each octet that is not ASCII reads as U+FFFD, since
 * nothing names its charset.
 * @param raw {bytes} the raw message
 * @return {Part} the parsed part tree
 * @throws {Error} as `parse`
 */
export func parseBytes(raw as bytes) as Part {
    return parseOctets($raw);
}

# Frame is a multipart container whose parts are being read.
def struct Frame {
    headers as list of Header,
    boundary as string,
    delim as string,
    parts as list of Part
};

# containerBoundary is the boundary of a multipart Content-Type, "" for another
# type.
func containerBoundary(contentType as string) {
    if (not strings.startsWith(strings.lower(typeOnly($contentType)), "multipart/")) {
        return "";
    }
    def boundary as string init extractBoundary($contentType);
    if (len($boundary) == 0 or len($boundary) > 70) {
        fail("multipart type without a valid boundary parameter");
    }
    return $boundary;
}

# readLeaf builds a leaf from its headers and its undecoded body. The decoded
# bytes are always kept; the text `body` is only produced for a text part, so a
# binary attachment is never forced through a decode.
func readLeaf(headers as list of Header, raw as bytes) as Part {
    def ct as string init findHeader($headers, "Content-Type");
    def enc as string init findHeader($headers, "Content-Transfer-Encoding");
    if (len($enc) == 0) {
        $enc = "7bit";
    }
    def content as bytes init $raw;
    if (isTextType($ct)) {
        $content = lineFeeds($raw);
    }
    def data as bytes init decodeBytes($content, $enc);
    def bodyStr as string init "";
    if (isTextType($ct)) {
        # Honour the declared charset (default UTF-8); decode from the raw
        # transfer-decoded bytes so a Latin-1 / Windows-codepage body is not
        # mangled by a forced UTF-8 read.
        $bodyStr = safeCharset($data, getParam($ct, "charset"));
    }
    return Part{
        headers: $headers,
        body: $bodyStr,
        encoding: $enc,
        parts: [],
        boundary: "",
        data: $data
    };
}

# lineEnd is the offset of the LF that ends the line at `pos`, or the end of the
# message.
func lineEnd(raw as bytes, pos as int) as int {
    def nl as int init binary.indexOf($raw, LF, $pos);
    if ($nl < 0) {
        return len($raw);
    }
    return $nl;
}

# isDelimiter reports whether a line is a delimiter line of an open container.
func isDelimiter(level as map of string to int, line as string) {
    return strings.startsWith($line, "--") and maps.has($level, strings.trimRight($line));
}

# HeaderBlock is a part's header lines and where its body starts.
def struct HeaderBlock {
    lines as list of string,
    body as int
};

# headerBlock reads the header lines from `start` up to a blank line (which it
# skips), a delimiter line or the end. `before` is the number of header lines
# already read, for the cap.
func headerBlock(
    raw as bytes,
    level as map of string to int,
    start as int,
    before as int) as HeaderBlock {
    def lines as list of string init [];
    def pos as int init $start;
    while ($pos < len($raw)) {
        def end as int init lineEnd($raw, $pos);
        def next as int init math.min($end + 1, len($raw));
        def line as string init stripCR(octetString($raw[$pos..$end]));
        if (len($line) == 0) {
            return HeaderBlock{lines: $lines, body: $next};
        }
        if (isDelimiter($level, $line)) {
            break;
        }
        $lines[] = $line;
        if ($before + len($lines) > MAX_HEADER_LINES) {
            throw Error{kind: "limit", message: "mime: more than {MAX_HEADER_LINES} header lines"};
        }
        $pos = $next;
    }
    return HeaderBlock{lines: $lines, body: $pos};
}

# Delimiter is a delimiter line without its trailing white space: where it
# starts (-1 for none) and where the line after it does.
def struct Delimiter {
    line as string,
    at as int,
    next as int
};

# findDelimiter returns the first delimiter line of an open container from
# `start`, the start of a line, on.
func findDelimiter(raw as bytes, level as map of string to int, start as int) as Delimiter {
    def pos as int init $start;
    while (true) {
        if (binary.indexOf($raw, DASHES, $pos, math.min($pos + 2, len($raw))) == $pos) {
            def end as int init lineEnd($raw, $pos);
            def line as string init strings.trimRight(octetString($raw[$pos..$end]));
            if (maps.has($level, $line)) {
                return Delimiter{line: $line, at: $pos, next: math.min($end + 1, len($raw))};
            }
        }
        def lf as int init binary.indexOf($raw, LF_DASHES, $pos);
        if ($lf < 0) {
            return Delimiter{line: "", at: -1, next: len($raw)};
        }
        $pos = $lf + 1;
    }
}

# bodyBefore is the body from `start` up to the delimiter line at `at`, without
# the line break before that line, which belongs to it (RFC 2046 5.1.1).
func bodyBefore(raw as bytes, start as int, at as int) as bytes {
    def end as int init math.max($at - 1, $start);
    if ($end > $start and $raw[$end - 1] == 13) {
        $end = $end - 1;
    }
    return $raw[$start..$end];
}

# parseOctets parses a raw message in one pass. A body is cut from the message
# as it is, and never split into lines, which would cost a short line many
# times its size. `frames` holds the open containers in its first `depth`
# places (a closed one's place is used again: cutting the list would make each
# later append to a parent's `parts` copy them), `level` the depth each open
# delimiter line belongs to (the outermost one on a tie). The preamble before a
# container's first delimiter and the epilogue after its close delimiter are
# dropped. A delimiter line may carry trailing whitespace (RFC 2046 transport
# padding). A container that never reaches its close delimiter (a truncated
# message, or a boundary that matches no line) cannot be read correctly: kind
# "mime".
func parseOctets(raw as bytes) as Part {
    def frames as list of Frame init [];
    def depth as int init 0;
    def level as map of string to int init {};
    def count as int init 0;
    def headerLines as int init 0;
    def pos as int init 0;
    def inPart as bool init true;
    while (true) {
        def headers as list of Header init [];
        def nested as string init "";
        if ($inPart) {
            def block as HeaderBlock init headerBlock($raw, $level, $pos, $headerLines);
            $headerLines = $headerLines + len($block.lines);
            $pos = $block.body;
            $headers = autoDecodeHeaders(parseHeaders($block.lines));
            $nested = containerBoundary(findHeader($headers, "Content-Type"));
        }
        if (len($nested) > 0) {
            if ($depth >= MAX_MIME_DEPTH) {
                throw Error{
                    kind: "limit",
                    message: "mime: multipart nesting deeper than {MAX_MIME_DEPTH}"
                };
            }
            def delim as string init "--" + octetString(encoding.encode("utf-8", $nested));
            def frame as Frame init Frame{
                headers: $headers,
                boundary: $nested,
                delim: $delim,
                parts: []
            };
            if ($depth < len($frames)) {
                $frames[$depth] = $frame;
            } else {
                $frames[] = $frame;
            }
            $depth = $depth + 1;
            for (def key in [$delim, $delim + "--"]) {
                if (not maps.has($level, $key)) {
                    $level[$key] = $depth;
                }
            }
            $inPart = false;
        }
        # The body: up to the next delimiter line of an open container.
        if ($depth == 0) {
            return readLeaf($headers, $raw[$pos..]);
        }
        def found as Delimiter init findDelimiter($raw, $level, $pos);
        def top as int init $depth - 1;
        if ($found.at < 0 or $level[$found.line] != $depth) {
            fail("multipart body without its closing delimiter --" + $frames[$top].boundary + "--");
        }
        if ($inPart) {
            $frames[$top].parts[] = readLeaf($headers, bodyBefore($raw, $pos, $found.at));
        }
        $pos = $found.next;
        $inPart = $found.line == $frames[$top].delim;
        if ($inPart) {
            $count = $count + 1;
            if ($count > MAX_PARTS) {
                throw Error{kind: "limit", message: "mime: more than {MAX_PARTS} body parts"};
            }
            continue;
        }
        if (len($frames[$top].parts) == 0) {
            fail("multipart body without a body part");
        }
        def container as Part init Part{
            headers: $frames[$top].headers,
            body: "",
            encoding: "",
            parts: $frames[$top].parts,
            boundary: $frames[$top].boundary,
            data: emptyBytes()
        };
        if ($top == 0) {
            return $container;
        }
        for (def key in [$frames[$top].delim, $frames[$top].delim + "--"]) {
            if ($level[$key] == $depth) {
                $level = maps.delete($level, $key);
            }
        }
        $depth = $top;
        $frames[$depth - 1].parts[] = $container;
    }
}

# --- accessors + helpers (exported) --------------------------------

/**
 * Return a part's header value (case-insensitive) or "".
 * @param part {Part} the part to read
 * @param name {string} the header name
 * @return {string} the header value, or "" when absent
 */
export func headerValue(part as Part, name as string) as string {
    return findHeader($part.headers, $name);
}

/**
 * Return a leaf part's decoded text body.
 * @param part {Part} the leaf part
 * @return {string} the decoded body text
 */
export func body(part as Part) as string {
    return $part.body;
}

/**
 * Return a multipart container's child parts.
 * @param part {Part} the multipart container
 * @return {list of Part} the child parts
 */
export func parts(part as Part) as list of Part {
    return $part.parts;
}

/**
 * Return a part's media type without parameters (e.g. "text/plain").
 * @param part {Part} the part to read
 * @return {string} the media type
 */
export func contentType(part as Part) as string {
    return typeOnly(findHeader($part.headers, "Content-Type"));
}

# splitParams tokenises a header value's `;`-separated parameters (respecting
# quoted strings), returning each as a Header{name (lowercased), value
# (unquoted)}. The leading segment (the media type / disposition token itself) is
# skipped, so only the parameters remain.
func splitParams(header as string) {
    def segs as list of string init [];
    def cur as list of string init [];
    def inQuote as bool init false;
    def esc as bool init false;
    for (def ch in strings.chars($header)) {
        if ($esc) {
            # A backslash-escaped character stays literal (kept with its escape so
            # unquote can reverse it), never a delimiter or a quote toggle.
            $cur[] = $ch;
            $esc = false;
        } elseif ($ch == "\\" and $inQuote) {
            $cur[] = $ch;
            $esc = true;
        } elseif ($ch == "\"") {
            $inQuote = not $inQuote;
            $cur[] = $ch;
        } elseif ($ch == ";" and not $inQuote) {
            $segs[] = strings.join($cur, "");
            $cur = [];
        } else {
            $cur[] = $ch;
        }
    }
    $segs[] = strings.join($cur, "");
    def out as list of Header init [];
    def first as bool init true;
    for (def s in $segs) {
        if ($first) {
            $first = false;
        } else {
            def t as string init strings.trim($s);
            if (len($t) > 0) {
                def eq as int init strings.indexOf($t, "=");
                if ($eq < 0) {
                    $out[] = mkHeader(strings.lower($t), "");
                } else {
                    def nm as string init strings.lower(strings.trim($t[..$eq]));
                    def vl as string init unquote(strings.trim($t[$eq + 1..]));
                    $out[] = mkHeader($nm, $vl);
                }
            }
        }
    }
    return $out;
}

# getParam reads a single `key=` parameter (exact, case-insensitive name match),
# or "" when absent. Unlike a substring scan it never confuses `name=` with the
# `name=` inside `filename=`.
func getParam(header as string, key as string) {
    def want as string init strings.lower($key);
    for (def p in splitParams($header)) {
        if ($p.name == $want) {
            return $p.value;
        }
    }
    return "";
}

# --- RFC 2231 extended / continued parameters (private) ------------

# pctDecodeBytes percent-decodes an RFC 2231 extended value (`%XX` -> a byte;
# other characters kept verbatim) into raw bytes.
func pctDecodeBytes(s as string) {
    def out as bytes;
    def cs as list of string init strings.chars($s);
    def n as int init len($cs);
    def i as int init 0;
    while ($i < $n) {
        def c as string init $cs[$i];
        if ($c == "%" and $i + 2 < $n and hexDigit($cs[$i + 1]) >= 0 and
            hexDigit($cs[$i + 2]) >= 0) {
            $out[] = hexDigit($cs[$i + 1]) * 16 + hexDigit($cs[$i + 2]);
            $i = $i + 3;
        } else {
            # A literal (non-`%XX`) character contributes its UTF-8 bytes one at a
            # time. ASCII stays 1:1, and a stray non-ASCII byte can never overflow
            # a byte slot. Appending is amortised O(N) - concatenating the whole
            # accumulated buffer per character would be O(N^2).
            def utf as bytes init encoding.encode("utf-8", $c);
            def bi as int init 0;
            while ($bi < len($utf)) {
                $out[] = $utf[$bi];
                $bi = $bi + 1;
            }
            $i = $i + 1;
        }
    }
    return $out;
}

# stripExtPrefix removes the `charset'lang'` prefix of an RFC 2231 extended
# value and returns [charset, percent-encoded-remainder]; a value with no prefix
# yields ["", value].
func stripExtPrefix(v as string) {
    def q1 as int init strings.indexOf($v, "'");
    if ($q1 < 0) {
        return ["", $v];
    }
    def charset as string init strings.lower($v[..$q1]);
    def rest as string init $v[$q1 + 1..];
    def q2 as int init strings.indexOf($rest, "'");
    if ($q2 < 0) {
        return ["", $v];
    }
    return [$charset, $rest[$q2 + 1..]];
}

# extText decodes the bytes of an extended parameter. Bytes that are not valid
# in the named charset, or a charset without a codec, give "": the caller falls
# back to the text as sent.
func extText(raw as bytes, charset as string) {
    try {
        return safeCharset($raw, $charset);
    } catch (e) {
        if ($e.kind != "mime") {
            throw $e;
        }
    }
    return "";
}

# rfc2231ExtValue decodes a single `charset'lang'pct-value` extended parameter,
# "" when it does not decode.
func rfc2231ExtValue(v as string) {
    def parts as list of string init stripExtPrefix($v);
    return extText(pctDecodeBytes($parts[1]), $parts[0]);
}

# assembleContinued concatenates RFC 2231 continued segments `key*0`, `key*1`,
# ... in numeric order. A `*`-suffixed segment is percent-encoded (the first also
# carrying the `charset'lang'` prefix); a bare segment is literal text. Every
# segment's bytes are gathered and charset-decoded once; when they do not decode,
# the segments come back joined as sent.
func assembleContinued(params as list of Header, key as string) {
    def charset as string init "";
    # The segments are indexed by name once, so each lookup is a map read: a
    # scan of every parameter per segment made a filename of N segments O(N^2).
    def prefix as string init $key + "*";
    def seg as map of string to string init {};
    for (def p in $params) {
        if (strings.startsWith($p.name, $prefix) and not maps.has($seg, $p.name)) {
            $seg[$p.name] = $p.value;
        }
    }
    # Each segment's decoded bytes are gathered and joined once, so a filename
    # split across many RFC 2231 segments never re-copies the accumulated bytes
    # per segment (which binary.concat-in-a-loop would make O(N^2)).
    def rawParts as list of bytes init [];
    def sent as list of string init [];
    def idx as int init 0;
    def more as bool init true;
    while ($more) {
        def wantPlain as string init "{$key}*{$idx}";
        def wantExt as string init $wantPlain + "*";
        if (maps.has($seg, $wantExt)) {
            def v as string init $seg[$wantExt];
            if ($idx == 0) {
                def pref as list of string init stripExtPrefix($v);
                $charset = $pref[0];
                $v = $pref[1];
            }
            $rawParts[] = pctDecodeBytes($v);
            $sent[] = $v;
            $idx = $idx + 1;
        } elseif (maps.has($seg, $wantPlain)) {
            $rawParts[] = encoding.encode("utf-8", $seg[$wantPlain]);
            $sent[] = $seg[$wantPlain];
            $idx = $idx + 1;
        } else {
            $more = false;
        }
    }
    def name as string init extText(binary.join($rawParts), $charset);
    if (len($name) == 0) {
        return strings.join($sent, "");
    }
    return $name;
}

# resolveFilename reads a `key` parameter honouring RFC 2231: a `key*=` extended
# form (`charset'lang'pct-encoded`), `key*0`/`key*1`... continued segments (plain
# or `*`-suffixed extended), or a plain `key=` (also RFC 2047-decoded). An
# extended form that does not decode gives way to the plain one, or without it
# to its own text as sent. Returns "" when the parameter is absent.
func resolveFilename(header as string, key as string) {
    def params as list of Header init splitParams($header);
    def star as string init "";
    def plain as string init "";
    def hasStar as bool init false;
    def hasPlain as bool init false;
    def hasContinued as bool init false;
    def contPrefix as string init $key + "*";
    for (def p in $params) {
        if ($p.name == $key) {
            $plain = $p.value;
            $hasPlain = true;
        } elseif ($p.name == $contPrefix) {
            $star = $p.value;
            $hasStar = true;
        } elseif (strings.startsWith($p.name, $contPrefix)) {
            $hasContinued = true;
        }
    }
    if ($hasContinued) {
        return assembleContinued($params, $key);
    }
    if ($hasStar) {
        def name as string init rfc2231ExtValue($star);
        if (len($name) > 0) {
            return $name;
        }
        if (not $hasPlain) {
            return stripExtPrefix($star)[1];
        }
    }
    if ($hasPlain) {
        return decodeWord($plain);
    }
    return "";
}

# hexByte renders a byte as two uppercase hex digits (for RFC 2231 pct-encoding).
func hexByte(code as int) {
    def digits as string init "0123456789ABCDEF";
    def hi as int init $code // 16;
    def lo as int init $code % 16;
    return $digits[$hi..$hi + 1] + $digits[$lo..$lo + 1];
}

# pctEncode percent-encodes a string's UTF-8 bytes per RFC 2231: the attribute
# characters (ALPHA / DIGIT and a few marks) pass through, every other byte
# becomes `%XX`.
func pctEncode(s as string) {
    def safe as string init "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz" +
        "0123456789!#$&+-.^_`|~";
    def b as bytes init encoding.encode("utf-8", $s);
    def out as list of string init [];
    def i as int init 0;
    while ($i < len($b)) {
        def code as int init $b[$i];
        def ch as string init "";
        if ($code < 128) {
            $ch = convert.fromCodepoint($code);
        }
        if ($code < 128 and strings.indexOf($safe, $ch) >= 0) {
            $out[] = $ch;
        } else {
            $out[] = "%" + hexByte($code);
        }
        $i = $i + 1;
    }
    return strings.join($out, "");
}

# dispositionFilename renders a `key` filename parameter for a header: a plain
# quoted `key="..."` for an ASCII name (backslash / quote escaped so a quote
# cannot break out), or an RFC 2231 extended `key*=UTF-8''<pct>` for a name that
# carries non-ASCII characters.
func dispositionFilename(key as string, name as string) {
    def nm as string init stripNL($name);
    if (isAsciiText($nm)) {
        return $key + "=\"" + quoteText($nm) + "\"";
    }
    return $key + "*=UTF-8''" + pctEncode($nm);
}

/**
 * Return a leaf part's raw decoded content bytes (any type, including binary
 * attachments). This is the byte-accurate counterpart to `body`.
 * @param part {Part} the leaf part
 * @return {bytes} the raw decoded content
 */
export func data(part as Part) as bytes {
    return $part.data;
}

/**
 * Return a part's Content-Disposition (lowercased, without parameters):
 * "attachment", "inline", or "" when the header is absent.
 * @param part {Part} the part to read
 * @return {string} the disposition
 */
export func disposition(part as Part) as string {
    return strings.lower(typeOnly(findHeader($part.headers, "Content-Disposition")));
}

/**
 * Return a part's filename: the Content-Disposition `filename` parameter, else
 * the Content-Type `name` parameter. RFC 2231 extended / continued forms
 * (`filename*=`, `filename*0=`...) and RFC 2047 encoded-words are both decoded;
 * "" when neither is present. A name that is not valid in the charset it names
 * comes back undecoded, as it was sent. The sender chose the name: never use it
 * as a path as it is.
 * @param part {Part} the part to read
 * @return {string} the filename
 */
export func filename(part as Part) as string {
    def name as string init resolveFilename(
        findHeader($part.headers, "Content-Disposition"),
        "filename");
    if (len($name) == 0) {
        $name = resolveFilename(findHeader($part.headers, "Content-Type"), "name");
    }
    return $name;
}

/**
 * Report whether a part is an attachment: Content-Disposition is "attachment",
 * or a filename is set.
 * @param part {Part} the part to read
 * @return {bool} true when the part is an attachment
 */
export func isAttachment(part as Part) as bool {
    return disposition($part) == "attachment" or len(filename($part)) > 0;
}

/**
 * Flatten a part tree to its leaf parts (depth-first). A leaf is a part with no
 * child `parts`; the building block for `attachments` / `textBodies`.
 * @param part {Part} the part (leaf or container) to walk
 * @return {list of Part} every leaf part, in document order
 */
export func walk(part as Part) as list of Part {
    def out as list of Part init [];
    if (len($part.parts) == 0) {
        $out[] = $part;
        return $out;
    }
    for (def child in $part.parts) {
        for (def leaf in walk($child)) {
            $out[] = $leaf;
        }
    }
    return $out;
}

/**
 * Return every attachment leaf in the message (see `isAttachment`). Each part's
 * bytes are `data($part)` and its name `filename($part)`.
 * @param part {Part} the parsed message (or any subtree)
 * @return {list of Part} the attachment parts
 */
export func attachments(part as Part) as list of Part {
    def out as list of Part init [];
    for (def leaf in walk($part)) {
        if (isAttachment($leaf)) {
            $out[] = $leaf;
        }
    }
    return $out;
}

/**
 * Return the readable text bodies: text parts (any `text/` subtype) that are not
 * attachments (so both the text/plain and text/html alternatives of a message).
 * @param part {Part} the parsed message (or any subtree)
 * @return {list of Part} the text body parts
 */
export func textBodies(part as Part) as list of Part {
    def out as list of Part init [];
    for (def leaf in walk($part)) {
        if (strings.startsWith(strings.lower(contentType($leaf)), "text/") and
            not isAttachment($leaf)) {
            $out[] = $leaf;
        }
    }
    return $out;
}

/**
 * Return every leaf whose media type equals `mediaType` (e.g. "text/html").
 * @param part {Part} the parsed message (or any subtree)
 * @param mediaType {string} the exact media type to match (case-insensitive)
 * @return {list of Part} the matching leaf parts
 */
export func findParts(part as Part, mediaType as string) as list of Part {
    def want as string init strings.lower($mediaType);
    def out as list of Part init [];
    for (def leaf in walk($part)) {
        if (strings.lower(contentType($leaf)) == $want) {
            $out[] = $leaf;
        }
    }
    return $out;
}

# needsQuoting reports whether a display name must be a quoted-string. RFC 5322
# lets a bare (atom) display name hold only atext characters and spaces; any
# other character (`.` `,` `:` `;` `(` `)` `<` `>` `@` `"` ...) forces quoting.
func needsQuoting(s as string) {
    # Any character outside atext + space (the negated class) forces quoting.
    return regex.matches("[^A-Za-z0-9!#$%&'*+\\-/=?^_`\{|\}~ ]", $s);
}

# MAILBOX matches an address: a local part (quoted or not) and, but for a local
# user name, a domain or an address literal in brackets.
def const MAILBOX as string init '^("([^"\\\x00-\x1f\x7f]|\\[\x20-\x7e])*"|' +
    '[^\s<>()\[\],;:\\"@\x00-\x1f\x7f]+)' +
    '(@([^\s<>()\[\],;:\\"@\x00-\x1f\x7f]+|\[[0-9A-Za-z.:-]+\]))?$';

/**
 * Format an RFC 5322 mailbox: `email` alone, or `Name <email>` with the name
 * quoted when it carries a special character (`\` and `"` are escaped inside
 * the quotes).
 * @param name {string} the display name (empty for a bare address)
 * @param email {string} the email address
 * @return {string} the formatted mailbox
 * @throws {Error} kind "mime" when the display name holds a CR, LF or NUL, or `email` is not one
 *   address (`local@domain` or a bare local part; a space, `,`, `<` or `>` outside a quoted local
 *   part, a control character)
 */
export func address(name as string, email as string) as string {
    # A CR / LF would inject a header line, and a NUL has no place in a header:
    # refused, not stripped. An address with a `,` or `>` would add a mailbox.
    if (regex.matches('[\r\n\x00]', $name)) {
        fail("address: the display name contains a CR, LF or NUL");
    }
    if (not regex.matches(MAILBOX, $email)) {
        fail("address: not an email address: " + stripNL($email));
    }
    def nm as string init $name;
    def em as string init $email;
    if (len($nm) == 0) {
        return $em;
    }
    if (not isAsciiText($nm)) {
        return encodeWord($nm) + " <" + $em + ">";
    }
    def display as string init $nm;
    if (needsQuoting($nm)) {
        $display = "\"" + quoteText($nm) + "\"";
    }
    return $display + " <" + $em + ">";
}
