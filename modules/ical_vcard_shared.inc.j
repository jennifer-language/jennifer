# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.27.0
#
# ical_vcard_shared.inc.j - the shared "content line" codec for the text formats that
# descend from the vCard / iCalendar line grammar (RFC 5545 iCalendar, RFC 6350
# vCard): TEXT escaping (`\` `;` `,` and newline), 75-character line folding, and
# the name / value split. This file is spliced into ical.j and vcard.j via
# `include` and is not a standalone module: it declares no `use` of its own and
# relies on the including module's `use strings;`, `use encoding;`, `use regex;`
# and `use convert;`, and on its `failEncode(message)`, which throws the
# module's error for a value that cannot be written.

# --- text escaping ----------------------------------------------------------

# escapeText applies the RFC 5545 / 6350 TEXT escaping: backslash first, then the
# structural `;` / `,`, then any line break to a literal `\n`.
func escapeText(v as string) {
    def s as string init strings.replace($v, "\\", "\\\\");
    $s = strings.replace($s, ";", "\\;");
    $s = strings.replace($s, ",", "\\,");
    $s = strings.replace($s, "\r\n", "\\n");
    $s = strings.replace($s, "\r", "\\n");
    $s = strings.replace($s, "\n", "\\n");
    return $s;
}

# unescapeText reverses escapeText with a single left-to-right scan, so an
# escaped backslash never re-triggers on the following character. A value with
# no backslash (the usual one) comes back as is; otherwise it is split on the
# backslashes, so the work is per escape, not per character.
func unescapeText(v as string) {
    if (not strings.contains($v, "\\")) {
        return $v;
    }
    def parts as list of string init strings.split($v, "\\");
    def n as int init len($parts);
    def out as list of string init [$parts[0]];
    def i as int init 1;
    while ($i < $n) {
        def p as string init $parts[$i];
        if ($p == "") {
            # `\\` (an escaped backslash: the next part is plain text), or a
            # trailing backslash, which stays as it is.
            $out[] = "\\";
            if ($i + 1 < $n) {
                $out[] = $parts[$i + 1];
            }
            $i = $i + 2;
            continue;
        }
        def nx as string init $p[..1];
        if ($nx == "n" or $nx == "N") {
            $out[] = "\n";
        } else {
            $out[] = $nx;
        }
        $out[] = $p[1..];
        $i = $i + 1;
    }
    return strings.join($out, "");
}

# badEscape returns the first backslash escape in a TEXT value that is not one
# of those RFC 5545 3.3.11 / RFC 6350 3.4 allow (`\\` `\;` `\,` `\n` `\N`):
# the backslash and the character after it, or a lone trailing backslash. ""
# when every escape is valid.
func badEscape(v as string) {
    if (not strings.contains($v, "\\")) {
        return "";
    }
    def parts as list of string init strings.split($v, "\\");
    def n as int init len($parts);
    def i as int init 1;
    while ($i < $n) {
        def p as string init $parts[$i];
        if ($p == "") {
            if ($i + 1 >= $n) {
                return "\\";
            }
            $i = $i + 2;
            continue;
        }
        def nx as string init $p[..1];
        if (not ($nx == ";" or $nx == "," or $nx == "n" or $nx == "N")) {
            return "\\" + $nx;
        }
        $i = $i + 1;
    }
    return "";
}

# --- line folding -----------------------------------------------------------

# fold breaks a content line longer than 75 OCTETS into CRLF + space
# continuations (RFC 5545 3.1 / RFC 6350 3.2). The limit is bytes, not runes -
# a rune-counted fold produces physical lines up to ~4x the octet limit that
# strict validators reject - and folds only on rune boundaries so a multi-byte
# character is never split. A continuation line's leading space counts toward
# its 75 octets, so it carries 74 content octets. The line is cut as UTF-8
# bytes, one step per physical line: a cut that lands on a continuation byte
# (0x80..0xBF) backs off to the start of its character.
func fold(line as string) {
    def b as bytes init encoding.encode("utf-8", $line);
    def n as int init len($b);
    if ($n <= 75) {
        return $line;
    }
    def parts as list of string init [];
    def pos as int init 0;
    def limit as int init 75;
    while ($pos < $n) {
        def end as int init $pos + $limit;
        if ($end >= $n) {
            $end = $n;
        } else {
            while ($b[$end] >= 0x80 and $b[$end] < 0xC0) {
                $end = $end - 1;
            }
        }
        $parts[] = encoding.decode("utf-8", $b[$pos..$end]);
        $pos = $end;
        $limit = 74; # continuation lines: 1 octet is the leading space
    }
    return strings.join($parts, "\r\n ");
}

# unfold removes line folds: a line break followed by a space or tab rejoins the
# continuation, for both CRLF and bare-LF input.
func unfold(text as string) {
    def s as string init strings.replace($text, "\r\n ", "");
    $s = strings.replace($s, "\r\n\t", "");
    $s = strings.replace($s, "\n ", "");
    $s = strings.replace($s, "\n\t", "");
    return $s;
}

# A logical content line after unfolding, with the 1-based number of the
# physical line it starts on (for error messages).
def struct ContentLine {
    text as string,
    line as int
};

# contentLines splits text into unfolded logical content lines: CRLF / CR / LF
# all end a physical line, and a physical line that starts with a space or tab
# continues the previous one (RFC 5545 3.1 / RFC 6350 3.2). Each logical line
# keeps the number of the physical line it starts on. Pieces collect in a list
# joined once, so a value folded over many lines stays linear.
func contentLines(text as string) {
    def out as list of ContentLine init [];
    def phys as list of string init splitLines($text);
    def cur as list of string init [];
    def curLine as int init 0;
    def i as int init 0;
    while ($i < len($phys)) {
        def p as string init $phys[$i];
        def isCont as bool init strings.startsWith($p, " ") or strings.startsWith($p, "\t");
        if ($isCont and $curLine > 0) {
            $cur[] = $p[1..];
        } else {
            if ($curLine > 0) {
                $out[] = ContentLine{text: strings.join($cur, ""), line: $curLine};
            }
            $cur = [$p];
            $curLine = $i + 1;
        }
        $i = $i + 1;
    }
    if ($curLine > 0) {
        $out[] = ContentLine{text: strings.join($cur, ""), line: $curLine};
    }
    return $out;
}

# --- name / value split -----------------------------------------------------

# splitLines normalises CRLF / CR to LF and splits into physical lines.
func splitLines(text as string) {
    def s as string init strings.replace($text, "\r\n", "\n");
    $s = strings.replace($s, "\r", "\n");
    return strings.split($s, "\n");
}

# propName returns the upper-cased property name (the part before the first `;`
# parameter or the `:` value separator) of a content line's name section.
func propName(nameSection as string) {
    def semi as int init strings.indexOf($nameSection, ";");
    if ($semi >= 0) {
        return strings.upper($nameSection[..$semi]);
    }
    return strings.upper($nameSection);
}

# quoteParam encodes a parameter value. A double quote or a line break cannot
# appear in one at all (it would end the quoted string, or the line, and let the
# value inject parameters or properties), so they are caret-encoded per RFC 6868
# (`^` -> `^^`, line break -> `^n`, `"` -> `^'`); then a value holding `;`, `:` or
# `,` is wrapped in double quotes. `paramValue` reverses both.
func quoteParam(v as string) {
    def s as string init strings.replace($v, "^", "^^");
    $s = strings.replace($s, "\r\n", "^n");
    $s = strings.replace($s, "\r", "^n");
    $s = strings.replace($s, "\n", "^n");
    $s = strings.replace($s, "\"", "^'");
    if (strings.contains($s, ";") or strings.contains($s, ":") or strings.contains($s, ",")) {
        return "\"" + $s + "\"";
    }
    return $s;
}

# caretDecode reverses RFC 6868 parameter-value encoding: `^^` -> `^`, `^n` -> a
# newline, `^'` -> `"`; any other `^` is kept as is.
func caretDecode(v as string) {
    if (not strings.contains($v, "^")) {
        return $v;
    }
    def out as list of string init [];
    def cs as list of string init strings.chars($v);
    def n as int init len($cs);
    def i as int init 0;
    while ($i < $n) {
        if ($cs[$i] == "^" and $i + 1 < $n) {
            def nx as string init $cs[$i + 1];
            if ($nx == "^") {
                $out[] = "^";
                $i = $i + 2;
                continue;
            }
            if ($nx == "n") {
                $out[] = "\n";
                $i = $i + 2;
                continue;
            }
            if ($nx == "'") {
                $out[] = "\"";
                $i = $i + 2;
                continue;
            }
        }
        $out[] = $cs[$i];
        $i = $i + 1;
    }
    return strings.join($out, "");
}

# unquoteList strips the quotes of each value in a comma-separated parameter
# value list; a comma inside quotes belongs to its value.
func unquoteList(raw as string) {
    if (not strings.contains($raw, "\"")) {
        return $raw;
    }
    # The odd pieces between quotes are inside them.
    def pieces as list of string init strings.split($raw, "\"");
    def out as list of string init [];
    def cur as string init "";
    for (def i in 0..len($pieces)) {
        def subs as list of string init [$pieces[$i]];
        if ($i % 2 == 0) {
            $subs = strings.split($pieces[$i], ",");
        }
        for (def k in 0..len($subs)) {
            if ($k > 0) {
                $out[] = $cur;
                $cur = "";
            }
            $cur = $cur + $subs[$k];
        }
    }
    $out[] = $cur;
    return strings.join($out, ",");
}

# paramValue returns the value of the named parameter (case-insensitive name) in
# a content line's name section (`EMAIL;TYPE=work;PREF=1` -> "work" for "TYPE"),
# or "" when absent. A `;`-separated parameter list is walked honouring quotes; a
# quoted value has its surrounding quotes stripped, then RFC 6868 caret escapes
# are decoded. The name section is the
# part before the value colon. A list of values (`TYPE="work","home"`) comes
# back joined with commas, each without its quotes.
func paramValue(nameSection as string, param as string) {
    def want as string init strings.upper($param);
    # Fast path: a name section that cannot hold the parameter (no `;`, or no
    # mention of its name) skips the character walk.
    if (not strings.contains($nameSection, ";") or
        not strings.contains(strings.upper($nameSection), $want)) {
        return "";
    }
    def cs as list of string init strings.chars($nameSection);
    def n as int init len($cs);
    # Skip the property name (up to the first ';').
    def i as int init 0;
    while ($i < $n and not ($cs[$i] == ";")) {
        $i = $i + 1;
    }
    while ($i < $n) {
        $i = $i + 1; # step past the ';'
        def keyStart as int init $i;
        while ($i < $n and not ($cs[$i] == "=") and not ($cs[$i] == ";")) {
            $i = $i + 1;
        }
        def key as string init strings.upper(strings.join($cs[$keyStart..$i], ""));
        def val as string init "";
        if ($i < $n and $cs[$i] == "=") {
            $i = $i + 1; # step past the '='
            def inQuote as bool init false;
            def vs as int init $i;
            while ($i < $n and (not ($cs[$i] == ";") or $inQuote)) {
                if ($cs[$i] == "\"") {
                    $inQuote = not $inQuote;
                }
                $i = $i + 1;
            }
            $val = unquoteList(strings.join($cs[$vs..$i], ""));
        }
        if ($key == $want) {
            return caretDecode($val);
        }
    }
    return "";
}

# CONTROL_CHARS are the characters no content line may hold: every control
# character but tab.
def const CONTROL_CHARS as string init '[\x00-\x08\x0A-\x1F\x7F]';

# controlIn describes the first such character in s ("" for none).
func controlIn(s as string) as string {
    def bad as regex.Match init regex.find(CONTROL_CHARS, $s);
    if ($bad.start < 0) {
        return "";
    }
    if ($bad.text == "\n" or $bad.text == "\r") {
        return "a line break";
    }
    def cp as int init convert.toCodepoint($bad.text);
    return "the control character {$cp}";
}

# quotesOk reports whether each quoted string in a line's name section is a
# whole parameter value or list item: it follows a `=` or `,`, and a `,`, a `;` or
# the end follows it.
func quotesOk(nameSection as string) as bool {
    if (not strings.contains($nameSection, "\"")) {
        return true;
    }
    # The even pieces between quotes are outside them.
    def pieces as list of string init strings.split($nameSection, "\"");
    def last as int init len($pieces) - 1;
    def i as int init 0;
    while ($i <= $last) {
        def p as string init $pieces[$i];
        if ($i > 0 and not ($i == $last and $p == "") and not strings.startsWith($p, ",") and
            not strings.startsWith($p, ";")) {
            return false;
        }
        if ($i < $last and not strings.endsWith($p, "=") and not strings.endsWith($p, ",")) {
            return false;
        }
        $i = $i + 2;
    }
    return $last % 2 == 0;
}

# valueColon returns the index of the value-separating colon, the first one
# outside a quoted parameter value, or -1 when there is none.
func valueColon(line as string) {
    def m as regex.Match init regex.find('^(?:[^":]|"[^"]*")*:', $line);
    if ($m.start < 0) {
        return -1;
    }
    return $m.end - 1;
}

# emitLine returns a folded `NAME:VALUE` content line. Callers append it
# directly (`$lines[] = emitLine(...)`), which mutates their own list in place -
# `emit`'s `lists.push` copied the whole growing line list on every call
# (O(L^2) over a large calendar / contact).
func emitLine(name as string, value as string) {
    # A bare CR / LF would end the line and inject a forged property. A text
    # value that needs a line break carries the `\n` escape (escapeText), a
    # parameter the `^n` one (quoteParam), so any left here is a bad value.
    def line as string init $name + ":" + $value;
    def bad as string init controlIn($line);
    if ($bad != "") {
        failEncode(propName($name) + " holds " + $bad);
    }
    return fold($line);
}
