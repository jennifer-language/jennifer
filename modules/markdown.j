# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.31.0

# A hand-rolled CommonMark parser: its line loop and inline scanner
# legitimately run past the L201 statement-count limit. Every other lint check
# stays active.
# lint-disable-file: L201

/**
 * A CommonMark reader. `parse` turns Markdown into a `doctree` document tree
 * (`doctree.Node`), which the doctree module walks and renders to HTML, XHTML,
 * styled terminal text and PDF; `toHtml` / `toXhtml` / `toAnsi` / `toPdf` here
 * are shortcuts from Markdown text. It also authors Markdown text (header /
 * style / link / list / codeBlock / table) and aligns table source
 * (`tablePretty`).
 *
 * The parser follows CommonMark's block and inline algorithms: block quotes
 * and list items are containers holding any blocks, with lazy continuation and
 * tight / loose lists; ATX and setext headings; indented and fenced code; HTML
 * blocks; thematic breaks; link reference definitions; emphasis by the
 * delimiter rules; code spans; inline, reference and autolinks; images;
 * backslash escapes; entities; hard and soft line breaks. Extensions: GFM
 * tables, task lists and `~~strikethrough~~`; `~sub~`, `^sup^`, `==mark==`;
 * definition lists (`term` then `: definition`); GitHub alerts (`> [!NOTE]`)
 * as admonitions; `{#id .class key="v"}` attribute lists on headings, links
 * and images. Raw inline HTML is recognised but kept as text. Pure Jennifer.
 * @module markdown
 * @note Maths and front matter are off by default (`ParseOptions`); `toHtml`
 *   escapes raw HTML unless `allowRawHtml`.
 * @example
 * use io;
 * import "markdown.j" as markdown;
 * io.printf("%s\n", markdown.toHtml("# Hi\n\nA **bold** word.\n\n> a quote"));
 * io.printf("%s\n", markdown.toAnsi("- one\n  - nested\n- two"));
 */
import "./doctree.j" as doctree;
use strings;
use regex;
use convert;
use lists;
use maps;
use math;
use yaml;

# positionsOf returns the rune index of every match of pattern in s, ascending.
# pattern must match exactly one character: the positions are the running sum of
# the pieces regex.split leaves between matches, which is cheaper than a Match
# struct per hit from regex.findAll.
func positionsOf(s as string, pattern as string) {
    def parts as list of string init regex.split($pattern, $s);
    def out as list of int init [];
    def pos as int init 0;
    for (def k in 0..len($parts) - 1) {
        $pos = $pos + len($parts[$k]);
        $out[] = $pos;
        $pos = $pos + 1;
    }
    return $out;
}

# AttrSplit is a heading's text with a trailing `{...}` attribute list peeled off.
def struct AttrSplit {
    text as string,
    attrs as map of string to string
};

# attrTokens splits an attribute-list body on whitespace, keeping a quoted value
# (`key="a b"`) as one token.
func attrTokens(body as string) {
    def cs as list of string init strings.chars($body);
    def n as int init len($cs);
    def toks as list of string init [];
    def cur as list of string init [];
    def inQuote as bool init false;
    for (def i in 0..$n) {
        def c as string init $cs[$i];
        if ($c == "\"") {
            $inQuote = not $inQuote;
            $cur[] = $c;
        } elseif (($c == " " or $c == "\t") and not $inQuote) {
            if (len($cur) > 0) {
                $toks[] = strings.join($cur, "");
                $cur = [];
            }
        } else {
            $cur[] = $c;
        }
    }
    if (len($cur) > 0) {
        $toks[] = strings.join($cur, "");
    }
    return $toks;
}

# parseAttrList parses an attribute-list body (`#id .class key="value"`): `#` sets
# id, `.` appends to a space-joined class, `key=value` (quotes optional) sets a
# named attribute. Returns the attrs map (empty when nothing valid is found).
func parseAttrList(body as string) {
    def attrs as map of string to string init {};
    def classes as list of string init [];
    for (def t in attrTokens($body)) {
        if (strings.startsWith($t, "#") and len($t) > 1) {
            $attrs["id"] = $t[1..];
        } elseif (strings.startsWith($t, ".") and len($t) > 1) {
            $classes[] = $t[1..];
        } else {
            def eq as int init strings.indexOf($t, "=");
            if ($eq > 0) {
                def k as string init $t[..$eq];
                def v as string init $t[$eq + 1..];
                if (len($v) >= 2 and strings.startsWith($v, "\"") and strings.endsWith($v, "\"")) {
                    $v = $v[1..len($v) - 1];
                }
                $attrs[$k] = $v;
            }
        }
    }
    if (len($classes) > 0) {
        $attrs["class"] = strings.join($classes, " ");
    }
    return $attrs;
}

# ATTR_ALIGNS are the `align` values an attribute list may set (doctree's
# renderers and `toJson` take these and no other).
def const ATTR_ALIGNS as list of string init ["left", "right", "center", "justify"];

# checkAlign refuses an attribute list whose `align` (any key case) is not one
# of ATTR_ALIGNS, naming the source line it was on.
func checkAlign(attrs as map of string to string, line as int) {
    for (def k in maps.keys($attrs)) {
        if (strings.lower($k) == "align" and not lists.contains(ATTR_ALIGNS, $attrs[$k])) {
            mdFail("markdown: line {$line}: align must be left, right, center or justify, got \"" +
                $attrs[$k] + "\"");
        }
    }
    return;
}

# checkAlignAt is checkAlign for an inline attribute list closing a link that
# ends at cs[end], in a paragraph starting on line `line`. Counting the lines
# before it costs O(n), so that is done only for the message of a refusal.
func checkAlignAt(attrs as map of string to string, cs as list of string, end as int, line as int) {
    for (def k in maps.keys($attrs)) {
        if (strings.lower($k) == "align" and not lists.contains(ATTR_ALIGNS, $attrs[$k])) {
            checkAlign($attrs, $line + strings.count(strings.join($cs[..$end], ""), "\n"));
        }
    }
    return;
}

# attrBraceEnd: when cs[j] opens an inline attribute list ("{"), the index of its
# closing "}" (no nesting - a stray inner "{" voids it), else -1.
func attrBraceEnd(cs as list of string, j as int, n as int) {
    if ($j >= $n or $cs[$j] != '{') {
        return -1;
    }
    for (def k in $j + 1..$n) {
        if ($cs[$k] == '}') {
            return $k;
        }
        if ($cs[$k] == '{') {
            return -1;
        }
    }
    return -1;
}

# splitTrailingAttrs peels a trailing `{...}` attribute list off a heading's text
# (`## H {#id .cls}`). Returns the text without it and the parsed attrs; with no
# valid trailing list the text is unchanged and attrs is empty.
func splitTrailingAttrs(s as string) {
    def none as AttrSplit init AttrSplit{text: $s, attrs: {}};
    def cs as list of string init strings.chars(strings.trimRight($s));
    def n as int init len($cs);
    if ($n == 0 or $cs[$n - 1] != '}' or isEscapedAt($cs, $n - 1)) {
        return $none;
    }
    def open as int init -1;
    for (def k as int init $n - 2; $k >= 0 and $open < 0; $k = $k - 1) {
        if ($cs[$k] == '{') {
            $open = $k;
        }
    }
    if ($open < 0 or isEscapedAt($cs, $open)) {
        return $none;
    }
    def attrs as map of string to string init parseAttrList(strings.join(
        $cs[$open + 1..$n - 1],
        ""));
    if (len(maps.keys($attrs)) == 0) {
        return $none;
    }
    def before as string init strings.trimRight(strings.join($cs[..$open], ""));
    return AttrSplit{text: $before, attrs: $attrs};
}

# isEscapedAt is true when a backslash escapes cs[k].
func isEscapedAt(cs as list of string, k as int) {
    def j as int init $k;
    while ($j > 0 and $cs[$j - 1] == "\\") {
        $j = $j - 1;
    }
    return ($k - $j) % 2 == 1;
}

# splitCells splits one table row into trimmed cell strings, dropping an
# optional leading / trailing `|` and treating `\|` as a literal pipe.
func splitCells(row as string) {
    # Without a backslash no pipe is escaped: a plain split does it natively.
    if (not strings.contains($row, "\\")) {
        def t as string init strings.trimSet($row, " \t");
        if (strings.startsWith($t, "|")) {
            $t = $t[1..];
        }
        if (strings.endsWith($t, "|")) {
            $t = $t[..len($t) - 1];
        }
        def fast as list of string init [];
        for (def part in strings.split($t, "|")) {
            $fast[] = strings.trimSet($part, " \t");
        }
        return $fast;
    }
    def cells as list of string init [];
    def cs as list of string init strings.chars(strings.trimSet($row, " \t"));
    def n as int init len($cs);
    def start as int init 0;
    def end as int init $n;
    if ($n > 0 and $cs[0] == "|") {
        $start = 1;
    }
    if ($end > $start and $cs[$end - 1] == "|" and not ($end > 1 and $cs[$end - 2] == "\\")) {
        $end = $end - 1;
    }
    def buf as list of string init [];
    def i as int init $start;
    while ($i < $end) {
        def c as string init $cs[$i];
        if ($c == "\\" and $i + 1 < $end and $cs[$i + 1] == "|") {
            $buf[] = "|";
            $i = $i + 2;
            continue;
        }
        if ($c == "|") {
            $cells[] = strings.trimSet(strings.join($buf, ""), " \t");
            $buf = [];
            $i = $i + 1;
            continue;
        }
        $buf[] = $c;
        $i = $i + 1;
    }
    $cells[] = strings.trimSet(strings.join($buf, ""), " \t");
    return $cells;
}

# cellAlign reads a delimiter cell (`:---`, `---:`, `:---:`, `---`) as an
# alignment name.
func cellAlign(cell as string) {
    def t as string init strings.trim($cell);
    def left as bool init strings.startsWith($t, ":");
    def right as bool init strings.endsWith($t, ":");
    if ($left and $right) {
        return "center";
    }
    if ($right) {
        return "right";
    }
    if ($left) {
        return "left";
    }
    return "none";
}

# parseAligns reads the per-column alignments from a delimiter row.
func parseAligns(delim as string) {
    def out as list of string init [];
    for (def cell in splitCells($delim)) {
        $out[] = cellAlign($cell);
    }
    return $out;
}

# isDelimiterRow reports whether a line is a table delimiter row: every cell is
# an optional-colon run of dashes.
func isDelimiterRow(s as string) {
    def t as string init strings.trim($s);
    if (not strings.contains($t, "-")) {
        return false;
    }
    for (def cell in splitCells($t)) {
        if (not regex.matches("^:?-+:?$", strings.trim($cell))) {
            return false;
        }
    }
    return true;
}

# The five admonition kinds, spelled as they are written. GitHub calls these
# alerts; the rest of the world calls the box they produce an admonition. A
# sixth word is a quotation that happens to start with a bracket, which is what
# every renderer that has never heard of the syntax makes of all of them.
def const ALERT_KINDS as list of string init ["note", "tip", "important", "warning", "caution"];

# What an admonition marker line opens: the kind, and the custom title that
# followed it on the same line. An empty kind means the line is not a marker.
def struct Alert {
    kind as string,
    title as string
};

# alertMarker reads `[!NOTE]`, optionally followed by a title, off the first line
# of a blockquote.
#
# This runs while the source is still lines, which is the whole reason the parser
# does it rather than a consumer: by the time the paragraph exists, the line
# break after the marker has been folded into a space and `> [!NOTE] Mind the
# gap` is indistinguishable from a marker with a body on the next line.
#
# The marker has to be the whole of what precedes the title, and the kind has to
# be one of the five: `[!NOTE]:` opening a quotation is prose, and so is
# `[!NOTES]`.
func alertMarker(line as string) {
    def none as Alert init Alert{kind: "", title: ""};
    def trimmed as string init strings.trim($line);
    if (not strings.startsWith($trimmed, "[!")) {
        return $none;
    }
    def close as int init strings.indexOf($trimmed, "]");
    if ($close < 3) {
        return $none;
    }
    def kind as string init strings.lower($trimmed[2..$close]);
    if (not lists.contains(ALERT_KINDS, $kind)) {
        return $none;
    }
    def rest as string init $trimmed[$close + 1..];
    if ($rest != "" and not strings.startsWith($rest, " ")) {
        return $none;
    }
    return Alert{kind: $kind, title: strings.trim($rest)};
}

# --- limits and errors ----------------------------------------------

# The nesting-depth cap, total-node budget and source size cap that turn a
# pathological document (deeply nested quotes / lists, or a huge input) into a
# catchable "limit" error rather than an unbounded recursion or allocation. The
# node budget is counted while the tree grows (`addNodes`), so a document over
# it fails before the rest of it is built.
def const MAX_DOC_DEPTH as int init 100;
def const MAX_DOC_NODES as int init 200000;
def const MAX_SOURCE as int init 4194304;

func mdFail(msg as string) {
    throw Error{kind: "markdown", message: $msg};
}

# mdLimit raises a reached budget (nesting depth, node count): kind "limit",
# the generic kind for a cap, with the message as mdFail would write it.
func mdLimit(msg as string) {
    throw Error{kind: "limit", message: "markdown: " + $msg};
}

# addNodes adds `k` nodes to a running node count and checks the budget. The
# count starts at what ParseOptions.maxNodes leaves out of the budget.
func addNodes(count as int, k as int) {
    def total as int init $count + $k;
    if ($total > MAX_DOC_NODES) {
        nodesSpent();
    }
    return $total;
}

func nodesSpent() {
    mdLimit("document too large (over {MAX_DOC_NODES} nodes, or over maxNodes)");
}

# nodeOf returns a zero-valued doctree.Node with only its kind set; callers fill the fields
# that kind uses (value semantics - each call is a fresh node).
func nodeOf(kind as string) {
    def n as doctree.Node;
    $n.kind = $kind;
    return $n;
}

func textNode(s as string) {
    def n as doctree.Node init nodeOf("text");
    $n.text = $s;
    return $n;
}

# The HTML 4 named entities (name -> Unicode code point), plus `apos`: the
# Latin-1, Greek, math and typographic set ordinary prose uses. Not HTML5's
# full ~2200-entry table; an unknown name stays literal text. Stored as code
# points (not literal characters) so this source stays ASCII; decodeEntities
# turns them into the actual character.
def const NAMED_ENTITIES as map of string to int init {
    "Aacute": 193,
    "aacute": 225,
    "Acirc": 194,
    "acirc": 226,
    "acute": 180,
    "AElig": 198,
    "aelig": 230,
    "Agrave": 192,
    "agrave": 224,
    "alefsym": 8501,
    "Alpha": 913,
    "alpha": 945,
    "amp": 38,
    "and": 8743,
    "ang": 8736,
    "apos": 39,
    "Aring": 197,
    "aring": 229,
    "asymp": 8776,
    "Atilde": 195,
    "atilde": 227,
    "Auml": 196,
    "auml": 228,
    "bdquo": 8222,
    "Beta": 914,
    "beta": 946,
    "brvbar": 166,
    "bull": 8226,
    "cap": 8745,
    "Ccedil": 199,
    "ccedil": 231,
    "cedil": 184,
    "cent": 162,
    "Chi": 935,
    "chi": 967,
    "circ": 710,
    "clubs": 9827,
    "cong": 8773,
    "copy": 169,
    "crarr": 8629,
    "cup": 8746,
    "curren": 164,
    "Dagger": 8225,
    "dagger": 8224,
    "dArr": 8659,
    "darr": 8595,
    "deg": 176,
    "Delta": 916,
    "delta": 948,
    "diams": 9830,
    "divide": 247,
    "Eacute": 201,
    "eacute": 233,
    "Ecirc": 202,
    "ecirc": 234,
    "Egrave": 200,
    "egrave": 232,
    "empty": 8709,
    "emsp": 8195,
    "ensp": 8194,
    "Epsilon": 917,
    "epsilon": 949,
    "equiv": 8801,
    "Eta": 919,
    "eta": 951,
    "ETH": 208,
    "eth": 240,
    "Euml": 203,
    "euml": 235,
    "euro": 8364,
    "exist": 8707,
    "fnof": 402,
    "forall": 8704,
    "frac12": 189,
    "frac14": 188,
    "frac34": 190,
    "frasl": 8260,
    "Gamma": 915,
    "gamma": 947,
    "ge": 8805,
    "gt": 62,
    "hArr": 8660,
    "harr": 8596,
    "hearts": 9829,
    "hellip": 8230,
    "Iacute": 205,
    "iacute": 237,
    "Icirc": 206,
    "icirc": 238,
    "iexcl": 161,
    "Igrave": 204,
    "igrave": 236,
    "image": 8465,
    "infin": 8734,
    "int": 8747,
    "Iota": 921,
    "iota": 953,
    "iquest": 191,
    "isin": 8712,
    "Iuml": 207,
    "iuml": 239,
    "Kappa": 922,
    "kappa": 954,
    "Lambda": 923,
    "lambda": 955,
    "lang": 9001,
    "laquo": 171,
    "lArr": 8656,
    "larr": 8592,
    "lceil": 8968,
    "ldquo": 8220,
    "le": 8804,
    "lfloor": 8970,
    "lowast": 8727,
    "loz": 9674,
    "lrm": 8206,
    "lsaquo": 8249,
    "lsquo": 8216,
    "lt": 60,
    "macr": 175,
    "mdash": 8212,
    "micro": 181,
    "middot": 183,
    "minus": 8722,
    "Mu": 924,
    "mu": 956,
    "nabla": 8711,
    "nbsp": 160,
    "ndash": 8211,
    "ne": 8800,
    "ni": 8715,
    "not": 172,
    "notin": 8713,
    "nsub": 8836,
    "Ntilde": 209,
    "ntilde": 241,
    "Nu": 925,
    "nu": 957,
    "Oacute": 211,
    "oacute": 243,
    "Ocirc": 212,
    "ocirc": 244,
    "OElig": 338,
    "oelig": 339,
    "Ograve": 210,
    "ograve": 242,
    "oline": 8254,
    "Omega": 937,
    "omega": 969,
    "Omicron": 927,
    "omicron": 959,
    "oplus": 8853,
    "or": 8744,
    "ordf": 170,
    "ordm": 186,
    "Oslash": 216,
    "oslash": 248,
    "Otilde": 213,
    "otilde": 245,
    "otimes": 8855,
    "Ouml": 214,
    "ouml": 246,
    "para": 182,
    "part": 8706,
    "permil": 8240,
    "perp": 8869,
    "Phi": 934,
    "phi": 966,
    "Pi": 928,
    "pi": 960,
    "piv": 982,
    "plusmn": 177,
    "pound": 163,
    "Prime": 8243,
    "prime": 8242,
    "prod": 8719,
    "prop": 8733,
    "Psi": 936,
    "psi": 968,
    "quot": 34,
    "radic": 8730,
    "rang": 9002,
    "raquo": 187,
    "rArr": 8658,
    "rarr": 8594,
    "rceil": 8969,
    "rdquo": 8221,
    "real": 8476,
    "reg": 174,
    "rfloor": 8971,
    "Rho": 929,
    "rho": 961,
    "rlm": 8207,
    "rsaquo": 8250,
    "rsquo": 8217,
    "sbquo": 8218,
    "Scaron": 352,
    "scaron": 353,
    "sdot": 8901,
    "sect": 167,
    "shy": 173,
    "Sigma": 931,
    "sigma": 963,
    "sigmaf": 962,
    "sim": 8764,
    "spades": 9824,
    "sub": 8834,
    "sube": 8838,
    "sum": 8721,
    "sup": 8835,
    "sup1": 185,
    "sup2": 178,
    "sup3": 179,
    "supe": 8839,
    "szlig": 223,
    "Tau": 932,
    "tau": 964,
    "there4": 8756,
    "Theta": 920,
    "theta": 952,
    "thetasym": 977,
    "thinsp": 8201,
    "THORN": 222,
    "thorn": 254,
    "tilde": 732,
    "times": 215,
    "trade": 8482,
    "Uacute": 218,
    "uacute": 250,
    "uArr": 8657,
    "uarr": 8593,
    "Ucirc": 219,
    "ucirc": 251,
    "Ugrave": 217,
    "ugrave": 249,
    "uml": 168,
    "upsih": 978,
    "Upsilon": 933,
    "upsilon": 965,
    "Uuml": 220,
    "uuml": 252,
    "weierp": 8472,
    "Xi": 926,
    "xi": 958,
    "Yacute": 221,
    "yacute": 253,
    "yen": 165,
    "Yuml": 376,
    "yuml": 255,
    "Zeta": 918,
    "zeta": 950,
    "zwj": 8205,
    "zwnj": 8204
};

# entityChar decodes one entity name (the text between `&` and `;`) to its
# character, or "" when it is not a recognised numeric or common-named reference.
# A numeric reference out of the Unicode range (or a surrogate) is treated as
# unrecognised, so a crafted `&#...;` can never produce an invalid value.
func entityChar(name as string) {
    if (len($name) == 0) {
        return "";
    }
    if (strings.startsWith($name, "#")) {
        def rest as string init $name[1..];
        if (not regex.matches('^(?:[0-9]{1,7}|[xX][0-9A-Fa-f]{1,6})$', $rest)) {
            return "";
        }
        def cp as int init -1;
        try {
            if (strings.startsWith($rest, "x") or strings.startsWith($rest, "X")) {
                $cp = convert.toInt($rest[1..], 16);
            } else {
                $cp = convert.toInt($rest, 10);
            }
        } catch (e) {
            return "";
        }
        if ($cp < 0 or $cp > 1114111) {
            return "";
        }
        if ($cp == 0) {
            # CommonMark: a NUL reference is the replacement character.
            return "\uFFFD";
        }
        try {
            return convert.fromCodepoint($cp);
        } catch (e2) {
            return "";
        }
    }
    if (maps.has(NAMED_ENTITIES, $name)) {
        return convert.fromCodepoint(NAMED_ENTITIES[$name]);
    }
    return "";
}

# decodeEntities replaces every recognised HTML entity reference in `s` with its
# actual character, in one left-to-right pass over the raw text. Decoding to the
# character (rather than passing the reference through) is what keeps it both
# correct and safe: a reference is resolved once here, and the renderer re-escapes
# the result, so `&#60;` becomes `&lt;` (never an injected `<`) and a plain text
# `&copy;` becomes the character (not the double-escaped `&amp;copy;`). Processing
# the raw text in a single pass keeps `&amp;copy;` (an escaped ampersand followed
# by literal text) distinct from `&copy;` (an entity). An unrecognised reference
# is left verbatim (its `&` escapes normally).
func decodeEntities(s as string) {
    return decodeText($s, false);
}

# decodeText is decodeEntities, with `escapes` also dropping the backslash of
# an escaped punctuation character (so an escaped `&` starts no entity).
func decodeText(s as string, escapes as bool) {
    if (not $escapes and not strings.contains($s, "&")) {
        return $s;
    }
    def cs as list of string init strings.chars($s);
    def n as int init len($cs);
    def out as list of string init [];
    def i as int init 0;
    while ($i < $n) {
        if ($escapes and $cs[$i] == "\\" and $i + 1 < $n and isAsciiPunct($cs[$i + 1])) {
            $out[] = $cs[$i + 1];
            $i = $i + 2;
        } elseif ($cs[$i] == "&") {
            # entity names are short: look for the terminating `;` in a bounded window.
            def semi as int init -1;
            def limit as int init $i + 32;
            if ($limit > $n) {
                $limit = $n;
            }
            def j as int init $i + 1;
            while ($j < $limit and $semi < 0) {
                if ($cs[$j] == ";") {
                    $semi = $j;
                }
                $j = $j + 1;
            }
            def decoded as string init "";
            if ($semi > $i + 1) {
                $decoded = entityChar(strings.join($cs[$i + 1..$semi], ""));
            }
            if ($decoded == "") {
                $out[] = "&";
                $i = $i + 1;
            } else {
                $out[] = $decoded;
                $i = $semi + 1;
            }
        } else {
            $out[] = $cs[$i];
            $i = $i + 1;
        }
    }
    return strings.join($out, "");
}

include "./markdown_inline.inc.j";
include "./markdown_blocks.inc.j";

# A node with its inline content parsed, and the running node count after it.
def struct Resolved {
    node as doctree.Node,
    count as int
};

# resolveInline replaces every md_inline placeholder under a node with the
# parsed inline nodes, now that all link reference definitions are known.
# `count` is the document's node count so far, a placeholder counted as one.
func resolveInline(
    n as doctree.Node,
    refs as map of string to list of string,
    depth as int,
    count as int,
    math as bool) {
    if ($depth > MAX_DOC_DEPTH) {
        mdLimit("document nesting too deep (over {MAX_DOC_DEPTH} levels)");
    }
    if (len($n.children) == 0) {
        return Resolved{node: $n, count: $count};
    }
    def total as int init $count;
    def kids as list of doctree.Node init [];
    for (def c in $n.children) {
        if ($c.kind == "md_inline") {
            def got as Inlines init parseInline(
                $c.text,
                $refs,
                $c.level,
                $math,
                MAX_DOC_NODES - $total + 1);
            for (def x in $got.nodes) {
                $kids[] = $x;
            }
            $total = addNodes($total, $got.cost - 1);
        } else {
            def sub as Resolved init resolveInline($c, $refs, $depth + 1, $total, $math);
            $total = $sub.count;
            $kids[] = $sub.node;
        }
    }
    # Built from the fields rather than copied: a copy of `n` would copy the
    # subtree it is about to replace.
    def node as doctree.Node init doctree.Node{
        kind: $n.kind,
        level: $n.level,
        text: $n.text,
        lang: $n.lang,
        ordered: $n.ordered,
        url: $n.url,
        title: $n.title,
        align: $n.align,
        attrs: $n.attrs,
        children: $kids,
        line: $n.line,
        col: $n.col,
        meta: $n.meta
    };
    return Resolved{node: $node, count: $total};
}

# The footnote numbering pass: the number each label got (in order of its
# first reference) and how many references each has had.
def struct Notes {
    order as list of string,
    num as map of string to int,
    seen as map of string to int,
    refNums as list of int,
    refIds as list of string
};

# numberRefs gives each footnote reference under a node its number, link and
# id: footnotes are numbered by first reference, a second reference to the same
# note gets an id of its own (`fnref-1-2`). Each reference's number and id are
# appended to `refNums` / `refIds` in the order linkPass meets them.
func numberRefs(n as doctree.Node, nt as Notes) { # lint-disable: L205
    if (len($n.children) == 0) {
        return $nt;
    }
    for (def c in $n.children) {
        if ($c.kind == "footnote_ref") {
            def key as string init normLabel($c.attrs["md-label"]);
            if (not maps.has($nt.num, $key)) {
                $nt.order[] = $key;
                $nt.num[$key] = len($nt.order);
                $nt.seen[$key] = 0;
            }
            $nt.seen[$key] = $nt.seen[$key] + 1;
            $nt.refNums[] = $nt.num[$key];
            $nt.refIds[] = refId($nt.num[$key], $nt.seen[$key]);
        } else {
            $nt = numberRefs($c, $nt);
        }
    }
    return $nt;
}

func refId(num as int, k as int) {
    if ($k <= 1) {
        return "fnref-{$num}";
    }
    return "fnref-{$num}-{$k}";
}

func withKidsOf(n as doctree.Node, kids as list of doctree.Node) {
    return doctree.Node{
        kind: $n.kind,
        level: $n.level,
        text: $n.text,
        lang: $n.lang,
        ordered: $n.ordered,
        url: $n.url,
        title: $n.title,
        align: $n.align,
        attrs: $n.attrs,
        children: $kids,
        line: $n.line,
        col: $n.col,
        meta: $n.meta
    };
}

# placeFootnotes numbers the footnote references (GFM: by first reference),
# links each to its note and back, and appends the referenced notes to the
# document in that order; a note that is never referenced is dropped. A
# reference inside a note numbers the notes it reaches in turn.
func placeFootnotes(
    doc as doctree.Node,
    notes as map of string to doctree.Node,
    refs as map of string to list of string,
    count as int,
    math as bool) {
    def nt as Notes;
    $nt = numberRefs($doc, $nt);
    def bodies as list of doctree.Node init [];
    def total as int init $count;
    def k as int init 0;
    while ($k < len($nt.order)) {
        def key as string init $nt.order[$k];
        def res as Resolved init resolveInline($notes[$key], $refs, 1, $total, $math);
        $total = $res.count;
        def body as doctree.Node init $res.node;
        $nt = numberRefs($body, $nt);
        $bodies[] = $body;
        $k = $k + 1;
    }
    # Second pass: link each reference, in the order numberRefs met them.
    def out as list of doctree.Node init [];
    def linked as LinkPass init linkPass($doc, $nt, 0);
    $out = $linked.node.children;
    def at as int init $linked.at;
    for (def j in 0..len($bodies)) {
        def num as int init $j + 1;
        def lp as LinkPass init linkPass($bodies[$j], $nt, $at);
        $at = $lp.at;
        def note as doctree.Node init withKidsOf($lp.node, $lp.node.children);
        $note.attrs = {"label": "{$num}", "id": "fn-{$num}", "backref": "fnref-{$num}"};
        $out[] = $note;
    }
    return withKidsOf($doc, $out);
}

# A node with its footnote references linked, and the index of the next
# reference after it.
def struct LinkPass {
    node as doctree.Node,
    at as int
};

# linkPass links the footnote references under a node: the k-th reference met
# takes number nt.refNums[k] and id nt.refIds[k] (numberRefs walked the same
# order), so only an index is carried through, never the Notes maps.
func linkPass(n as doctree.Node, nt as Notes, at as int) {
    if (len($n.children) == 0) {
        return LinkPass{node: $n, at: $at};
    }
    def cur as int init $at;
    def kids as list of doctree.Node init [];
    for (def c in $n.children) {
        if ($c.kind == "footnote_ref") {
            def num as int init $nt.refNums[$cur];
            def r as doctree.Node init nodeOf("footnote_ref");
            $r.text = "{$num}";
            $r.url = "#fn-{$num}";
            $r.attrs = {"id": $nt.refIds[$cur]};
            $cur = $cur + 1;
            $kids[] = $r;
        } else {
            def sub as LinkPass init linkPass($c, $nt, $cur);
            $cur = $sub.at;
            $kids[] = $sub.node;
        }
    }
    return LinkPass{node: withKidsOf($n, $kids), at: $cur};
}

# countNodes sums the nodes in a subtree. The depth cap already bounds recursion
# depth, so this cannot itself overflow.
func countNodes(n as doctree.Node) {
    def total as int init 1;
    for (def c in $n.children) {
        $total = $total + countNodes($c);
    }
    return $total;
}

/**
 * Options for `parse`. The zero value is what `parse` reads without them.
 * @field math {bool} read TeX maths: `$...$` as a `math_inline` node and a
 *   `$$` ... `$$` block as a `math` node. Off by default, since `$` is
 *   ordinary text in CommonMark. An inline `$` opens when a non-space follows
 *   it; the next unescaped `$` closes when a non-space precedes it and no
 *   digit follows it, else the opening `$` is text (so `$5 and $10` stays
 *   text). `$$...$$` inside a paragraph is inline too. A code span or a `\$`
 *   before it wins; the TeX between is kept as written, backslashes and all.
 *   A line starting with `$$` (indented up to three spaces) opens a block that
 *   runs to a line of `$$` alone, as a code fence does; `$$x$$` on a line of
 *   its own is a block of one line.
 * @field frontMatter {bool} read a YAML front-matter block that opens the
 *   document (a `---` line, the YAML, a `---` or `...` line) into the root's
 *   `meta` (see `frontMatterMeta`) instead of as a thematic break and text.
 *   Off by default, since `---` is a thematic break in CommonMark. A `---`
 *   first line without a closing line is Markdown as usual.
 * @field inlineMath {bool} with `math`, read the inline maths only: a line
 *   starting with `$$` opens no block. Without `math` it does nothing.
 * @field maxNodes {int} the most nodes the document may hold, 1 to 200000;
 *   0 is 200000
 */
export def struct ParseOptions {
    math as bool,
    frontMatter as bool,
    inlineMath as bool init false,
    maxNodes as int init 0
};

/**
 * Parse Markdown into a document tree, walked by the reader accessors (`typeOf` /
 * `children` / `text` / `level` / `attr` / `get` / `findAll` / `has`) - so a caller
 * can inspect or transform a document (pull the headings for a table of contents,
 * rewrite links, convert to another format) before `render`ing it. The returned node
 * is the document root (its `typeOf` is `"document"`); its children are the top-level
 * blocks. A source over 4194304 characters, a document whose blocks or inline
 * markup nest too deep, or one that holds over 200000 nodes (counted while it
 * is parsed; each 64 characters a reference link copies from its definition
 * count as one) is a catchable `"limit"` error. `ParseOptions` turns on TeX
 * maths and YAML front matter and lowers the node budget. A byte order mark at
 * the start is skipped.
 * @param md {string} the Markdown source
 * @param opts? {ParseOptions} the parse options; left out, no maths and no front matter
 * @return {doctree.Node} the document root node
 * @throws {Error} kind "markdown" for an attribute list whose `align` is not
 *   left, right, center or justify (the message names the line), or a
 *   `maxNodes` outside 0 to 200000
 */
export func parse(md as string, opts? as ParseOptions) as doctree.Node {
    if (len($md) > MAX_SOURCE) {
        mdLimit("document too large (over {MAX_SOURCE} characters)");
    }
    if ($opts.maxNodes < 0 or $opts.maxNodes > MAX_DOC_NODES) {
        mdFail("maxNodes must be 0 to {MAX_DOC_NODES}, got {$opts.maxNodes}");
    }
    def spent as int init 0;
    if ($opts.maxNodes > 0) {
        $spent = MAX_DOC_NODES - $opts.maxNodes;
    }
    def fmMeta as doctree.Meta;
    def src as string init $md;
    if (strings.startsWith($src, "\uFEFF")) {
        $src = $src[1..];
    }
    if ($opts.frontMatter) {
        def fm as FrontMatter init splitFrontMatter($src);
        if ($fm.found) {
            $fmMeta = frontMatterMeta($fm.text);
            $src = $fm.rest;
        }
    }
    def st as BP init blockParse($src, $opts.math and not $opts.inlineMath, $spent);
    def doc as doctree.Node init nodeOf("document");
    $doc.meta = $fmMeta;
    $doc.children = $st.open[0].kids;
    def refs as map of string to list of string init $st.refs;
    for (def key in maps.keys($st.notes)) {
        $refs[noteKey($key)] = [$st.notes[$key].attrs["md-label"], ""];
    }
    def res as Resolved init resolveInline($doc, $refs, 0, $st.nodes, $opts.math);
    $doc = $res.node;
    if (len($st.notes) > 0) {
        $doc = placeFootnotes($doc, $st.notes, $refs, $res.count, $opts.math);
    }
    addNodes($spent, countNodes($doc));
    return $doc;
}

/**
 * Parse Markdown with explicit options.
 * @param md {string} the Markdown source
 * @param opts {ParseOptions} the parse options
 * @return {doctree.Node} the document root node
 * @throws {Error} as `parse`
 * @deprecated use `markdown.parse`; removed in 0.32.0
 */
export func parseWith(md as string, opts as ParseOptions) as doctree.Node {
    return parse($md, $opts);
}

# --- front matter (M31.2) --------------------------------------------

# A front-matter block split off a source: its YAML, and the source with the
# block's lines left blank, so every line keeps its number.
def struct FrontMatter {
    found as bool,
    text as string,
    rest as string
};

# splitFrontMatter finds the front-matter block that opens `md`: a first line
# `---`, then the YAML up to a `---` or `...` line.
func splitFrontMatter(md as string) as FrontMatter {
    def none as FrontMatter init FrontMatter{found: false, text: "", rest: $md};
    if (not strings.startsWith($md, "---")) {
        return $none;
    }
    def lines as list of string init strings.split(
        strings.replace(strings.replace($md, "\r\n", "\n"), "\r", "\n"),
        "\n");
    if (strings.trimRight($lines[0]) != "---") {
        return $none;
    }
    for (def k in 1..len($lines)) {
        def t as string init strings.trimRight($lines[$k]);
        if ($t == "---" or $t == "...") {
            def out as list of string init [];
            for (def j in 0..$k + 1) {
                $out[] = "";
            }
            for (def l in $lines[$k + 1..]) {
                $out[] = $l;
            }
            return FrontMatter{
                found: true,
                text: strings.join($lines[1..$k], "\n"),
                rest: strings.join($out, "\n")
            };
        }
    }
    return $none;
}

func fmFail(msg as string) {
    throw Error{kind: "markdown", message: "front matter: " + $msg};
}

# The YAML types read as text: a scalar other than null.
def const FM_SCALARS as list of string init ["string", "int", "float", "bool", "datetime"];

# fmText is the scalar at `p` of `v` as text: a string as it is, any other
# scalar as YAML writes it (`2026-12-09`, `1.5`, `true`).
func fmText(v as yaml.Value, p as string) as string {
    if (yaml.typeOf($v, $p) == "string") {
        return yaml.asString($v, $p);
    }
    return strings.trim(yaml.encode(yaml.get($v, $p)));
}

# fmScalar is the text of the scalar member `p` of `v` (named `name` in a
# message), "" for null; anything else is refused.
func fmScalar(v as yaml.Value, p as string, name as string) as string {
    def t as string init yaml.typeOf($v, $p);
    if ($t == "null") {
        return "";
    }
    if (not lists.contains(FM_SCALARS, $t)) {
        fmFail($name + " must be a scalar, got " + $t);
    }
    return fmText($v, $p);
}

# fmNames reads `author` / `authors` or `keywords` (`name`): one scalar, or a
# list whose items are scalars or, for authors, maps with a scalar `name`. A
# keywords string is split at commas.
func fmNames(v as yaml.Value, p as string, name as string, split as bool) as list of string {
    def out as list of string init [];
    def t as string init yaml.typeOf($v, $p);
    if ($t == "null") {
        return $out;
    }
    if (lists.contains(FM_SCALARS, $t)) {
        if (not $split) {
            return [fmText($v, $p)];
        }
        for (def part in strings.split(fmText($v, $p), ",")) {
            if (strings.trim($part) != "") {
                $out[] = strings.trim($part);
            }
        }
        return $out;
    }
    if ($t != "list") {
        fmFail($name + " must be a scalar or a list, got " + $t);
    }
    for (def i in 0..yaml.length($v, $p)) {
        def ip as string init $p + "/{$i}";
        def it as string init yaml.typeOf($v, $ip);
        if (lists.contains(FM_SCALARS, $it)) {
            $out[] = fmText($v, $ip);
        } elseif ($it == "map" and not $split and
            lists.contains(FM_SCALARS, yaml.typeOf($v, $ip + "/name"))) {
            $out[] = fmText($v, $ip + "/name");
        } else {
            fmFail($name + "/{$i} must be a name, got " + $it);
        }
    }
    return $out;
}

/**
 * The document metadata a YAML front-matter block gives (the YAML between
 * the `---` lines, without them), as `parse` with `frontMatter` and
 * `myst.parse` read it. `title`, `subtitle` and `date` are scalars (a date
 * kept as YAML writes it); `author` or `authors` one name or a list of names
 * (an item may be a map with a `name`, as MyST writes authors); `lang` or
 * `language` the language; `keywords` a list, or one string split at commas.
 * Any other key with a scalar value goes into `extra` as text; one with a
 * list or map value is left out (read the YAML itself for it). A null value
 * counts as absent.
 * @param yamlText {string} the front matter's YAML
 * @return {doctree.Meta} the metadata
 * @throws {Error} kind "markdown": YAML that does not decode or is not a
 *   mapping, a known key of the wrong shape, both `author` and `authors` or
 *   both `lang` and `language`
 * @example
 * def m as doctree.Meta init markdown.frontMatterMeta("title: Notes\nauthor: Ada\n");
 */
export func frontMatterMeta(yamlText as string) as doctree.Meta {
    def m as doctree.Meta;
    def v as yaml.Value;
    try {
        $v = yaml.decode($yamlText);
    } catch (e) {
        if ($e.kind != "yaml") {
            throw $e;
        }
        fmFail($e.message);
    }
    def top as string init yaml.typeOf($v);
    if ($top == "null") {
        return $m;
    }
    if ($top != "map") {
        fmFail("must be a mapping, got " + $top);
    }
    def keys as list of string init yaml.keys($v);
    if (lists.contains($keys, "author") and lists.contains($keys, "authors")) {
        fmFail("both author and authors");
    }
    if (lists.contains($keys, "lang") and lists.contains($keys, "language")) {
        fmFail("both lang and language");
    }
    for (def key in $keys) {
        def p as string init "/" + strings.replace(strings.replace($key, "~", "~0"), "/", "~1");
        match ($key) {
            when "title" { $m.title = fmScalar($v, $p, $key); }
            when "subtitle" { $m.subtitle = fmScalar($v, $p, $key); }
            when "date" { $m.date = fmScalar($v, $p, $key); }
            when "lang", "language" { $m.lang = fmScalar($v, $p, $key); }
            when "author", "authors" { $m.authors = fmNames($v, $p, $key, false); }
            when "keywords" { $m.keywords = fmNames($v, $p, $key, true); }
            else {
                if ($key != "" and lists.contains(FM_SCALARS, yaml.typeOf($v, $p))) {
                    $m.extra[$key] = fmText($v, $p);
                }
            }
        }
    }
    return $m;
}

# alignOf returns the alignment for column `i`, or "none" past the list end.
func alignOf(aligns as list of string, i as int) {
    if ($i < len($aligns)) {
        return $aligns[$i];
    }
    return "none";
}

# --- rendering (exported) -------------------------------------------

/**
 * Options for HTML rendering.
 * @field allowRawHtml {bool} pass raw HTML blocks through verbatim (trusted input
 *   only). Default (zero value) is false: raw HTML is escaped, so untrusted
 *   Markdown cannot inject scripts or event handlers.
 */
export def struct HtmlOptions {
    allowRawHtml as bool
};

/**
 * Render Markdown to an HTML string (block elements concatenated, no
 * indentation). **Safe by default:** raw HTML in the source (an HTML block or
 * an inline tag) is escaped and rendered as literal text, so passing
 * untrusted Markdown (a README, a user comment) cannot inject a `<script>` or an
 * event-handler attribute. Everything the renderer builds is already escaped
 * (text, link URLs via an allow-list, image attributes). To pass raw HTML through
 * for **trusted** input, give `HtmlOptions` with `allowRawHtml: true`.
 * @param md {string} the Markdown source
 * @param opts? {HtmlOptions} the render options; left out, raw HTML is escaped
 * @return {string} the rendered HTML
 */
export func toHtml(md as string, opts? as HtmlOptions) as string {
    # A zero value, not a literal: a literal of another module's struct must name
    # every field unless that module is installed in the system module dir.
    def html as doctree.HtmlOptions;
    $html.allowRawHtml = $opts.allowRawHtml;
    return doctree.renderHtml(parse($md), $html);
}

/**
 * Render Markdown to a well-formed XHTML string: void elements self-close
 * (`<hr />`) and boolean attributes expand, so the output is an XHTML / EPUB
 * content document. Raw HTML in the source is escaped, exactly as `toHtml`;
 * otherwise identical.
 * @param md {string} the Markdown source
 * @return {string} the rendered XHTML
 */
export func toXhtml(md as string) as string {
    return doctree.render("xhtml", parse($md));
}

/**
 * Render Markdown to HTML with explicit options.
 * @param md {string} the Markdown source
 * @param opts {HtmlOptions} the render options
 * @return {string} the rendered HTML
 * @deprecated use `markdown.toHtml`; removed in 0.32.0
 */
export func toHtmlWith(md as string, opts as HtmlOptions) as string {
    return toHtml($md, $opts);
}

/**
 * Render Markdown to styled terminal text, blocks separated by a blank line.
 * @param md {string} the Markdown source
 * @return {string} the rendered terminal text
 */
export func toAnsi(md as string) as string {
    return doctree.render("ansi", parse($md));
}

# --- PDF (exported) -------------------------------------------------

/**
 * Render a Markdown string to PDF bytes.
 * @param md {string} the Markdown source
 * @param opts? {doctree.PdfOptions} the page geometry and fonts; left out,
 *   `doctree.pdfDefaults()`
 * @return {bytes} the PDF document
 */
export func toPdf(md as string, opts? as doctree.PdfOptions) as bytes {
    return doctree.renderPdf(parse($md), $opts);
}

/**
 * Render a Markdown string to PDF bytes with the given options.
 * @param md {string} the Markdown source
 * @param opts {doctree.PdfOptions} the page geometry and fonts
 * @return {bytes} the PDF document
 * @deprecated use `markdown.toPdf`; removed in 0.32.0
 */
export func toPdfWith(md as string, opts as doctree.PdfOptions) as bytes {
    return toPdf($md, $opts);
}

# --- authoring: build Markdown source (exported) -------------------
#
# These produce Markdown *text*, the inverse of toHtml / toAnsi, so a program
# can assemble a document and (round-trip) render it. Text is inserted as
# Markdown (a caller's `*` still emphasises), but each helper keeps its own
# structure whole: a code fence or span is longer than any backtick run inside
# it, a link destination is `<...>` with its text's brackets escaped, and a
# list item's later lines are indented under it.

# headerLevel maps an "h1".."h6" tag to its heading depth, or throws.
func headerLevel(level as string) {
    if ($level == "h1") {
        return 1;
    }
    if ($level == "h2") {
        return 2;
    }
    if ($level == "h3") {
        return 3;
    }
    if ($level == "h4") {
        return 4;
    }
    if ($level == "h5") {
        return 5;
    }
    if ($level == "h6") {
        return 6;
    }
    fail("markdown.header: level must be h1..h6, got " + $level);
}

# fail raises a catchable value error from an authoring helper.
func fail(msg as string) {
    throw Error{kind: "value", message: $msg};
}

/**
 * Render an ATX heading.
 * @param level {string} the heading depth, "h1".."h6"
 * @param text {string} the heading text
 * @return {string} the Markdown heading line
 * @throws {Error} when level is not "h1".."h6"
 */
export func header(level as string, text as string) as string {
    def t as string init regex.replace('\r\n|\r|\n', $text, " ");
    # A run of `#` after a space would close the heading: escaped, it is text.
    $t = regex.replace('(^|[ \t])(#+[ \t]*)$', $t, '${1}\${2}');
    return strings.replicate("#", headerLevel($level)) + " " + $t;
}

/**
 * Wrap text in an inline emphasis span.
 * @param kind {string} the emphasis, "bold" / "italic" / "code"
 * @param text {string} the text to wrap
 * @return {string} the emphasised Markdown span; a code span uses a backtick run
 *   longer than any in the text and reads back as the text (a line break as a space)
 * @throws {Error} kind "value" when kind is not "bold" / "italic" / "code", or the code text is
 *   empty
 */
export func style(kind as string, text as string) as string {
    match ($kind) {
        when "bold" { return "**" + $text + "**"; }
        when "italic" { return "*" + $text + "*"; }
        when "code" { return codeSpan($text); }
        else { fail("markdown.style: kind must be bold|italic|code, got " + $kind); }
    }
}

# longestTicks is the length of the longest run of backticks in s.
func longestTicks(s as string) {
    def most as int init 0;
    for (def m in regex.findAll('`+', $s)) {
        if ($m.end - $m.start > $most) {
            $most = $m.end - $m.start;
        }
    }
    return $most;
}

# codeSpan is a code span whose content reads back as text: its backtick run
# is longer than any inside, a line break becomes the space it would read as,
# and a space pads the content when it starts or ends with a backtick or both
# ends are spaces (one is stripped from each end on reading).
func codeSpan(text as string) {
    def t as string init strings.replace(strings.replace($text, "\r\n", " "), "\n", " ");
    $t = strings.replace($t, "\r", " ");
    if ($t == "") {
        fail("markdown.style: a code span cannot be empty");
    }
    def ticks as string init strings.replicate("`", longestTicks($t) + 1);
    if (strings.startsWith($t, "`") or strings.endsWith($t, "`") or
        (strings.startsWith($t, " ") and strings.endsWith($t, " ") and strings.trim($t) != "")) {
        $t = " " + $t + " ";
    }
    return $ticks + $t + $ticks;
}

/**
 * Render an inline link `[text](<url>)`. The text's `\`, `[` and `]` are
 * backslash-escaped and a line break in it becomes a space, so the text cannot
 * end the link early; the URL goes in `<...>` with `\`, `<`, `>` and an `&` that
 * would start an entity escaped, so spaces, parentheses and `&copy;` in it are
 * kept as written.
 * @param text {string} the link text
 * @param url {string} the link target
 * @return {string} the Markdown link
 * @throws {Error} kind "value" when the URL holds a line break
 */
export func link(text as string, url as string) as string {
    if (strings.contains($url, "\n") or strings.contains($url, "\r")) {
        fail("markdown.link: a URL cannot hold a line break");
    }
    def t as string init regex.replace('([\\\[\]])', $text, "\\$1");
    $t = regex.replace('\r\n|\r|\n', $t, " ");
    def u as string init regex.replace('([\\<>]|&#?[A-Za-z0-9]+;)', $url, "\\$1");
    return "[" + $t + "](<" + $u + ">)";
}

# listItem is one list item: the marker, then the item's lines, each line
# after the first indented to the item's content column (blank lines stay
# empty) so it stays inside the item.
func listItem(marker as string, item as string) {
    def pad as string init strings.replicate(" ", len($marker));
    def lines as list of string init strings.split(regex.replace('\r\n|\r', $item, "\n"), "\n");
    def out as list of string init [$marker + $lines[0]];
    for (def k in 1..len($lines)) {
        if (strings.trim($lines[$k]) == "") {
            $out[] = "";
        } else {
            $out[] = $pad + $lines[$k];
        }
    }
    return strings.join($out, "\n");
}

/**
 * Render an unordered list, one `- item` per item; an item's later lines are
 * indented under it, so they stay in the item.
 * @param items {list of string} the list items
 * @return {string} the Markdown bullet list
 */
export func bullets(items as list of string) as string {
    def out as list of string init [];
    for (def item in $items) {
        $out[] = listItem("- ", $item);
    }
    return strings.join($out, "\n");
}

/**
 * Render an ordered list, `1. item` upward; an item's later lines are
 * indented under it, so they stay in the item.
 * @param items {list of string} the list items
 * @return {string} the Markdown numbered list
 */
export func numbered(items as list of string) as string {
    def out as list of string init [];
    def i as int init 1;
    for (def item in $items) {
        $out[] = listItem("{$i}. ", $item);
        $i = $i + 1;
    }
    return strings.join($out, "\n");
}

/**
 * Render a fenced code block around verbatim text. The fence is a backtick run
 * longer than any in the text (at least three), so no line of it can close the
 * block early.
 * @param text {string} the verbatim code
 * @return {string} the fenced Markdown code block
 */
export func codeBlock(text as string) as string {
    def n as int init longestTicks($text) + 1;
    if ($n < 3) {
        $n = 3;
    }
    def fence as string init strings.replicate("`", $n);
    return $fence + "\n" + $text + "\n" + $fence;
}

# cellText makes a string safe inside a table cell: a pipe is escaped and a
# line break (which would end the row) becomes a space.
func cellText(s as string) {
    return regex.replace('\r\n|\r|\n', strings.replace($s, "|", "\\|"), " ");
}

# tableRow renders one `| a | b |` row, padded / truncated to `cols` columns.
func tableRow(cells as list of string, cols as int) {
    def parts as list of string init ["|"];
    def c as int init 0;
    while ($c < $cols) {
        def v as string init "";
        if ($c < len($cells)) {
            $v = $cells[$c];
        }
        $parts[] = " " + cellText($v) + " |";
        $c = $c + 1;
    }
    return strings.join($parts, "");
}

# alignSep renders one column's separator cell from its alignment.
func alignSep(a as string) {
    if ($a == "left") {
        return ":---";
    }
    if ($a == "right") {
        return "---:";
    }
    if ($a == "center") {
        return ":---:";
    }
    if ($a == "" or $a == "none") {
        return "---";
    }
    fail("markdown.table: align must be left|right|center|none, got " + $a);
}

# alignRow renders the `| :--- | ---: |` separator row under the header.
func alignRow(aligns as list of string, cols as int) {
    def parts as list of string init ["|"];
    def c as int init 0;
    while ($c < $cols) {
        def a as string init "";
        if ($c < len($aligns)) {
            $a = $aligns[$c];
        }
        $parts[] = " " + alignSep($a) + " |";
        $c = $c + 1;
    }
    return strings.join($parts, "");
}

/**
 * Render a GFM table. Columns follow `headings`: a short row is padded with
 * empty cells, extra cells are dropped. Pipes and newlines in a cell are made
 * safe.
 * @param headings {list of string} the column headings
 * @param aligns {list of string} the per-column alignment ("left" / "right" / "center" / "none";
 *   `[]` for all-default)
 * @param rows {list of list of string} the data rows, each a list of cell strings
 * @return {string} the GFM table source
 * @throws {Error} when an align value is not "left" / "right" / "center" / "none"
 */
export func table(
    headings as list of string,
    aligns as list of string,
    rows as list of list of string) as string {
    def cols as int init len($headings);
    def lines as list of string init [tableRow($headings, $cols), alignRow($aligns, $cols)];
    for (def row in $rows) {
        $lines[] = tableRow($row, $cols);
    }
    return strings.join($lines, "\n");
}

# Where a table sits in the source: its header's line (1-based), then the
# column each row's text starts at (the header's first; the delimiter has none).
def struct TableAt {
    line as int,
    cols as list of int
};

# --- prettify: align table source columns (exported) ---------------

# padCell pads `styled` (whose visible width is `plain`) to `width` per
# alignment.
func padCell(styled as string, plain as int, width as int, align as string) {
    def gap as int init $width - $plain;
    if ($gap <= 0) {
        return $styled;
    }
    if ($align == "right") {
        return strings.replicate(" ", $gap) + $styled;
    }
    if ($align == "center") {
        def left as int init $gap // 2;
        return strings.replicate(" ", $left) + $styled + strings.replicate(" ", $gap - $left);
    }
    return $styled + strings.replicate(" ", $gap);
}

# srcLen is a cell's re-emitted source width (pipes re-escaped, newline to
# space).
func srcLen(cell as string) {
    return len(cellText($cell));
}

# sourceWidths is the per-column source width: the widest cell, at least 3 (so
# the delimiter has room for a colon and dashes).
func sourceWidths(headings as list of string, rows as list of list of string, cols as int) {
    def widths as list of int init [];
    def i as int init 0;
    while ($i < $cols) {
        def w as int init 3;
        if ($i < len($headings)) {
            $w = math.max($w, srcLen($headings[$i]));
        }
        for (def row in $rows) {
            if ($i < len($row)) {
                $w = math.max($w, srcLen($row[$i]));
            }
        }
        $widths[] = $w;
        $i = $i + 1;
    }
    return $widths;
}

# delimCell renders one aligned delimiter cell filling `width`.
func delimCell(width as int, align as string) {
    if ($align == "left") {
        return ":" + strings.replicate("-", $width - 1);
    }
    if ($align == "right") {
        return strings.replicate("-", $width - 1) + ":";
    }
    if ($align == "center") {
        return ":" + strings.replicate("-", $width - 2) + ":";
    }
    return strings.replicate("-", $width);
}

# prettyRow renders one padded `| a | b |` source row to the column widths;
# cells past the last column, which a reader ignores, follow as they are.
func prettyRow(
    cells as list of string,
    widths as list of int,
    aligns as list of string,
    cols as int) {
    def parts as list of string init ["|"];
    for (def i in 0..math.max($cols, len($cells))) {
        def text as string init "";
        if ($i < len($cells)) {
            $text = cellText($cells[$i]);
        }
        if ($i < $cols) {
            $text = padCell($text, len($text), $widths[$i], alignOf($aligns, $i));
        }
        $parts[] = " " + $text + " |";
    }
    return strings.join($parts, "");
}

# prettyDelim renders the padded `| :--- | ---: |` delimiter row.
func prettyDelim(widths as list of int, aligns as list of string, cols as int) {
    def parts as list of string init ["|"];
    def i as int init 0;
    while ($i < $cols) {
        $parts[] = " " + delimCell($widths[$i], alignOf($aligns, $i)) + " |";
        $i = $i + 1;
    }
    return strings.join($parts, "");
}

# tablesUnder adds the tables under a block to `out`.
func tablesUnder( # lint-disable: L205
    n as doctree.Node,
    out as list of TableAt) as list of TableAt {
    for (def c in $n.children) {
        if ($c.kind == "table") {
            def cols as list of int init [];
            for (def row in $c.children) {
                $cols[] = $row.col;
            }
            $out[] = TableAt{line: $c.line, cols: $cols};
        } else {
            $out = tablesUnder($c, $out);
        }
    }
    return $out;
}

# linePrefix is what stands before column `col` of a source line: the
# indentation and the markers of the blocks around it (tabs at 4 columns).
func linePrefix(line as string, col as int) {
    def c as int init 1;
    for (def k in 0..len($line)) {
        if ($c >= $col) {
            return $line[..$k];
        }
        if ($line[$k..$k + 1] == "\t") {
            $c = $c + 4 - ($c - 1) % 4;
        } else {
            $c = $c + 1;
        }
    }
    return $line;
}

# prettyTable aligns the table at `t` in the source lines, in place: each line
# keeps its prefix, and a row without a pipe stays as written.
func prettyTable(lines as list of string, t as TableAt) as list of string { # lint-disable: L205
    def h as int init $t.line - 1;
    def pre as list of string init [linePrefix($lines[$h], $t.cols[0])];
    def headings as list of string init splitCells($lines[$h][len($pre[0])..]);
    def aligns as list of string init parseAligns(regex.replace('^[ \t>]*', $lines[$h + 1], ""));
    def rows as list of list of string init [];
    for (def r in 1..len($t.cols)) {
        def line as string init $lines[$h + 1 + $r];
        $pre[] = linePrefix($line, $t.cols[$r]);
        if (strings.contains($line, "|")) {
            $rows[] = splitCells($line[len($pre[$r])..]);
        } else {
            $rows[] = [];
        }
    }
    def cols as int init len($headings);
    def widths as list of int init sourceWidths($headings, $rows, $cols);
    $lines[$h] = $pre[0] + prettyRow($headings, $widths, $aligns, $cols);
    $lines[$h + 1] = regex.find('^[ \t>]*', $lines[$h + 1]).text +
        prettyDelim($widths, $aligns, $cols);
    for (def r in 0..len($rows)) {
        if (len($rows[$r]) > 0) {
            $lines[$h + 2 + $r] = $pre[$r + 1] + prettyRow($rows[$r], $widths, $aligns, $cols);
        }
    }
    return $lines;
}

/**
 * Reformat every GFM table in Markdown text so its source columns line up
 * (padded cells, aligned delimiters), leaving all other lines exactly as
 * written. A table is what `parse` reads as one, so text in a code block is
 * left alone; a table's lines keep their indentation, quote markers, line
 * endings and cells past the last column. The handcraft-then-prettify
 * workflow, in one call.
 * @param md {string} the Markdown source
 * @return {string} the source with its tables aligned
 * @throws {Error} kind "limit" for a document over the depth or node budget of
 *   `parse`
 * @throws {Error} kind "markdown" for a heading `parse` refuses
 */
export func tablePretty(md as string) as string {
    if (not strings.contains($md, "|")) {
        return $md;
    }
    def bom as string init "";
    def src as string init $md;
    if (strings.startsWith($src, "\uFEFF")) {
        $bom = "\uFEFF";
        $src = $src[1..];
    }
    def lines as list of string init [];
    def ends as list of string init [];
    def pieces as list of string init strings.split($src, "\n");
    for (def k in 0..len($pieces)) {
        def subs as list of string init strings.split($pieces[$k], "\r");
        def end as string init "\n";
        if ($k == len($pieces) - 1) {
            $end = "";
        } elseif (len($subs) > 1 and $subs[len($subs) - 1] == "") {
            $end = "\r\n";
            $subs = $subs[..len($subs) - 1];
        }
        for (def j in 0..len($subs)) {
            $lines[] = $subs[$j];
            $ends[] = "\r";
        }
        $ends[len($ends) - 1] = $end;
    }
    def st as BP init blockParse($src, false, 0);
    def tables as list of TableAt init tablesUnder(
        withKidsOf(nodeOf("document"), $st.open[0].kids),
        []);
    for (def key in maps.keys($st.notes)) {
        $tables = tablesUnder($st.notes[$key], $tables);
    }
    for (def t in $tables) {
        $lines = prettyTable($lines, $t);
    }
    def out as list of string init [$bom];
    for (def k in 0..len($lines)) {
        $out[] = $lines[$k];
        $out[] = $ends[$k];
    }
    return strings.join($out, "");
}

# --- writing a tree as Markdown (M31.5) -------------------------------

include "./markdown_write.inc.j";

# mwKc is what a writer expresses of one kind: `fields`, `attrs`, and the
# attributes whose names match `pattern` ("" for none).
func mwKc(
    fields as list of string,
    attrs as list of string,
    pattern as string) as doctree.KindCaps {
    return doctree.KindCaps{
        fields: $fields,
        attrs: $attrs,
        attrPattern: $pattern,
        inner: [],
        unwrapped: false
    };
}

/**
 * What `write` expresses: CommonMark with the extensions `parse` reads. A
 * heading, link or image writes any attribute (as an attribute list), a code
 * block its language and `info`, a list its `start`, a task item its flags,
 * a footnote and its references the label and ids `parse` gives them, a
 * document's metadata as YAML front matter (read back with
 * `ParseOptions.frontMatter`), maths as `$` / `$$` (read back with
 * `ParseOptions.math`). A heading's `number` (`doctree.number`) is one of
 * its attributes and reads back. There is no line block, citation, figure,
 * topic, rubric, container, contents list, span, citation, abbreviation,
 * underline or cross-reference, no table title or header-row count, and no
 * attribute on any other node (a table's `number` among them).
 */
export def const WRITE_CAPS as doctree.Caps init doctree.Caps{
    name: "markdown",
    extensions: "",
    kinds: {
        "document": mwKc(
            [
                "meta/title",
                "meta/subtitle",
                "meta/authors",
                "meta/date",
                "meta/lang",
                "meta/keywords",
                "meta/extra"
            ],
            [],
            ""),
        "heading": mwKc(["level"], [], MW_ATTR_NAME),
        "paragraph": mwKc([], [], ""),
        "code": mwKc(["text", "lang"], ["info"], ""),
        "list": mwKc(["ordered"], ["start"], ""),
        "item": mwKc([], ["task", "checked"], ""),
        "definition_list": mwKc([], [], ""),
        "def_term": mwKc([], [], ""),
        "def_desc": mwKc([], [], ""),
        "table": mwKc([], [], ""),
        "row": mwKc([], [], ""),
        "cell": mwKc(["align"], [], ""),
        "quote": mwKc([], [], ""),
        "admonition": mwKc(["lang", "title"], [], ""),
        "thematic_break": mwKc([], [], ""),
        "html_block": mwKc(["text"], [], ""),
        "page_break": mwKc([], [], ""),
        "footnote": mwKc([], ["label", "id", "backref"], ""),
        "math": mwKc(["text"], [], ""),
        "text": mwKc(["text"], [], ""),
        "codespan": mwKc(["text"], [], ""),
        "strong": mwKc([], [], ""),
        "emphasis": mwKc([], [], ""),
        "strikethrough": mwKc([], [], ""),
        "highlight": mwKc([], [], ""),
        "subscript": mwKc([], [], ""),
        "superscript": mwKc([], [], ""),
        "link": mwKc(["url", "title"], [], MW_ATTR_NAME),
        "image": mwKc(["text", "url", "title"], [], MW_ATTR_NAME),
        "line_break": mwKc([], [], ""),
        "html_inline": mwKc(["text"], [], ""),
        "footnote_ref": mwKc(["text", "url"], ["id"], ""),
        "math_inline": mwKc(["text"], [], "")
    }
};

/**
 * Options for `write`. `WriteOptions{}` is the default.
 * @field width {int} the line width paragraphs are wrapped to, at the spaces
 *   of their text (0, the default: one line per paragraph); a word longer
 *   than the line stays whole
 * @field bullet {string} an unordered list's bullet: "-" (the default),
 *   "*" or "+"; a list right after another takes another bullet so
 *   the two stay apart
 * @field emphasis {string} the emphasis delimiter: "*" (the default) or
 *   "_"; the other is used where the preferred one cannot open or close
 * @field strong {string} the strong delimiter: "**" (the default) or
 *   "__", with the same fallback
 * @field headingStyle {string} "atx" (the default): `#` to `######`;
 *   "setext": levels 1 and 2 underlined with `===` / `---` (the rest ATX)
 * @field onLoss {string} "refuse" (the default): what Markdown cannot express
 *   is a `"doctree"` error naming the node; "drop": it is left out
 * @field extension {func(doctree.Node) as string} writes an extension node
 *   (see `doctree.extensionName`), which is otherwise a loss: a block's
 *   Markdown text or an inline's, used as it is. Output holding one is not
 *   read back
 */
export def struct WriteOptions {
    width as int,
    bullet as string init "-",
    emphasis as string init "*",
    strong as string init "**",
    headingStyle as string init "atx",
    onLoss as string init "refuse",
    extension as func(doctree.Node) as string
};

# mwReread reads written Markdown back for the check that ends a write.
func mwReread(src as string, math as bool, meta as bool) as doctree.Node {
    try {
        return parse($src, ParseOptions{math: $math, frontMatter: $meta});
    } catch (e) {
        if ($e.kind != "markdown") {
            throw $e;
        }
        throw Error{
            kind: "doctree",
            message: "markdown.write: the output does not read back: " + $e.message
        };
    }
}

/**
 * Write a document tree (or a single block) as Markdown that `parse`
 * reads back as the same tree. What Markdown cannot express (`WRITE_CAPS`,
 * and shapes the table cannot say, such as an emphasis no delimiter can
 * open where it stands) is refused, or left out with `onLoss` "drop". Every
 * character of text that markup could take is escaped. The output is read
 * back before it is returned (with `ParseOptions.math` when the tree has
 * maths and `frontMatter` when it has metadata) and must hold the whole
 * tree, less what "drop" left out (the part a loss names: a node, an
 * attribute, a field); what the reader adds of its own, such as a code
 * block's `info`, is allowed (`doctree.difference`). A tree `parse` built
 * writes back as the tree itself.
 * @param tree {doctree.Node} the document (or block) to write
 * @param opts? {WriteOptions} the options (`WriteOptions{}` when left out)
 * @return {string} the Markdown, ending in a newline (empty for an empty
 *   document)
 * @throws {Error} kind "doctree": a bad option; under "refuse", a loss or a
 *   construct Markdown cannot write, naming its JSON Pointer in the tree's
 *   normal form (`markdown.write: /root/children/2: markdown has no
 *   line_block (onLoss "refuse")`); under either, output that reads back
 *   differently
 * @throws {Error} kind "limit": a tree deeper than 200 nodes or of more than
 *   500,000
 * @example
 * def o as markdown.WriteOptions;
 * io.printf("%s", markdown.write(rst.parse("Some *text*.\n"), $o));
 * # Some *text*.
 */
export func write(tree as doctree.Node, opts? as WriteOptions) as string {
    def o as MwOpts init MwOpts{
        width: $opts.width,
        bullet: $opts.bullet,
        emphasis: $opts.emphasis,
        strong: $opts.strong,
        headingStyle: $opts.headingStyle,
        onLoss: $opts.onLoss,
        hook: $opts.extension
    };
    return mwWrite($tree, WRITE_CAPS, $o, false, "markdown.write");
}
