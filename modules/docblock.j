# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.29.0

# A hand-rolled doc-comment parser: its body parser legitimately runs past the
# L201 statement-count limit. Every other lint check stays active.
# lint-disable-file: L201

/**
 * A Jennifer doc-comment parser. Read Jennifer source and return the
 * documentation embedded in it as structured, typed values. It produces data;
 * it does not render (turning docs into HTML is a separate consumer). A doc
 * comment opens with a doc-block marker, and its body is a summary line, an
 * optional description, and tag lines; it immediately precedes the construct it
 * documents (`func`, `def struct`, `def enum`, `def const`) or, when it carries
 * a module tag, is the file preamble. `export` is read from the construct keyword, not a
 * tag. Types are written verbatim in Jennifer syntax inside braces. The module
 * reports, never enforces: signature mismatches (a documented name that names
 * no real parameter, a parameter with no doc) and orphaned comments surface as
 * Diagnostic values, and the caller decides what is fatal.
 * @module docblock
 * @note Reports, never enforces: drift and orphaned comments are `Diagnostic`s;
 *   an unknown tag is ignored.
 * @example
 * import "docblock.j" as db;
 * def doc as db.FileDoc init db.parse(fs.readString("mymod.j"));
 * io.printf("funcs=%d diagnostics=%d\n", len($doc.funcs), len($doc.diagnostics));
 */
use encoding;
use regex;
use strings;
use maps;
use binary;

# NEWLINE is the one-byte needle the comment scanner searches for.
def const NEWLINE as bytes init encoding.encode("utf-8", "\n");
# The other delimiters it jumps between.
def const HASH as bytes init encoding.encode("utf-8", "#");
def const DQUOTE as bytes init encoding.encode("utf-8", "\"");
def const SQUOTE as bytes init encoding.encode("utf-8", "'");
def const BLOCK_OPEN as bytes init encoding.encode("utf-8", "/*");
def const BLOCK_CLOSE as bytes init encoding.encode("utf-8", "*/");

# ===== result types (all exported; a FileDoc is a tree of these) =====

/**
 * A reported documentation problem (a mismatch or an orphaned comment).
 * @field severity {string} the level, currently always "warning"
 * @field line {int} the source line the doc comment documents
 * @field message {string} the human-readable description of the problem
 */
export def struct Diagnostic {
    severity as string,
    line as int,
    message as string
};
/**
 * One documented parameter or struct field.
 * @field name {string} the parameter or field name
 * @field type {string} the declared type, verbatim in Jennifer syntax
 * @field description {string} the prose description
 * @field default {string} a struct field's declared default as source
 *   (`init ","` gives `","`), "" when it declares none or for a parameter
 * @field optional {bool} an optional last parameter, tagged `@param opts? {T}`
 * @field variadic {bool} a variadic last parameter, tagged `@param ...xs {list of T}`
 */
export def struct ParamDoc {
    name as string,
    type as string,
    description as string,
    default as string,
    optional as bool,
    variadic as bool
};
/**
 * A documented return value.
 * @field type {string} the returned type, verbatim in Jennifer syntax
 * @field description {string} the prose description
 */
export def struct ReturnDoc {
    type as string,
    description as string
};
/**
 * A documented thrown error.
 * @field type {string} the thrown type, verbatim in Jennifer syntax
 * @field description {string} the prose description
 */
export def struct ThrowDoc {
    type as string,
    description as string
};
/**
 * The module preamble documentation (the doc comment carrying a module tag).
 * @field summary {string} the summary (its first paragraph)
 * @field description {string} the description (the paragraphs after the summary)
 * @field author {string} the documented author
 * @field version {string} the documented version
 * @field license {string} the documented license
 * @field deprecated {string} the deprecation note, or "" if the module is not deprecated
 * @field see {list of string} the cross-references
 * @field note {string} the `@note` text: a short note on a trap or convention,
 *   which JENNIFER.md's module index prints after the module's names; ""
 *   when there is none
 */
export def struct ModuleDoc {
    summary as string,
    description as string,
    author as string,
    version as string,
    license as string,
    deprecated as string,
    see as list of string,
    note as string
};
/**
 * The documentation of one constant.
 * @field name {string} the constant name
 * @field exported {bool} whether the constant is exported
 * @field type {string} the declared type, verbatim in Jennifer syntax
 * @field summary {string} the summary (its first paragraph)
 * @field description {string} the description (the paragraphs after the summary)
 * @field since {string} the documented since-version
 * @field deprecated {string} the deprecation note, or "" if not deprecated
 * @field see {list of string} the cross-references
 * @field internal {bool} whether the constant is marked internal
 */
export def struct ConstDoc {
    name as string,
    exported as bool,
    type as string,
    summary as string,
    description as string,
    since as string,
    deprecated as string,
    see as list of string,
    internal as bool
};
/**
 * The documentation of one struct.
 * @field name {string} the struct name
 * @field exported {bool} whether the struct is exported
 * @field summary {string} the summary (its first paragraph)
 * @field description {string} the description (the paragraphs after the summary)
 * @field fields {list of ParamDoc} the documented fields
 * @field since {string} the documented since-version
 * @field deprecated {string} the deprecation note, or "" if not deprecated
 * @field see {list of string} the cross-references
 * @field internal {bool} whether the struct is marked internal
 */
export def struct StructDoc {
    name as string,
    exported as bool,
    summary as string,
    description as string,
    fields as list of ParamDoc,
    since as string,
    deprecated as string,
    see as list of string,
    internal as bool
};
/**
 * The documentation of one enum (sum type). Enum variants are described in the
 * summary / description prose rather than with per-variant tags, so an `EnumDoc`
 * carries no field list.
 * @field name {string} the enum name
 * @field exported {bool} whether the enum is exported
 * @field summary {string} the summary (its first paragraph)
 * @field description {string} the description (the paragraphs after the summary)
 * @field since {string} the documented since-version
 * @field deprecated {string} the deprecation note, or "" if not deprecated
 * @field see {list of string} the cross-references
 * @field internal {bool} whether the enum is marked internal
 */
export def struct EnumDoc {
    name as string,
    exported as bool,
    summary as string,
    description as string,
    since as string,
    deprecated as string,
    see as list of string,
    internal as bool
};
/**
 * The documentation of one function.
 * @field name {string} the function name
 * @field exported {bool} whether the function is exported
 * @field summary {string} the summary (its first paragraph)
 * @field description {string} the description (the paragraphs after the summary)
 * @field typeParams {list of string} the type parameters of a generic function ("T ordered")
 * @field params {list of ParamDoc} the documented parameters
 * @field returns {ReturnDoc} the documented return value
 * @field throws {list of ThrowDoc} the documented thrown errors
 * @field examples {list of string} the documented examples
 * @field since {string} the documented since-version
 * @field deprecated {string} the deprecation note, or "" if not deprecated
 * @field see {list of string} the cross-references
 * @field internal {bool} whether the function is marked internal
 */
export def struct FuncDoc {
    name as string,
    exported as bool,
    summary as string,
    description as string,
    typeParams as list of string,
    params as list of ParamDoc,
    returns as ReturnDoc,
    throws as list of ThrowDoc,
    examples as list of string,
    since as string,
    deprecated as string,
    see as list of string,
    internal as bool
};
/**
 * The full documentation extracted from one source file.
 * @field module {ModuleDoc} the module preamble documentation
 * @field funcs {list of FuncDoc} the documented functions
 * @field structs {list of StructDoc} the documented structs
 * @field enums {list of EnumDoc} the documented enums (sum types)
 * @field consts {list of ConstDoc} the documented constants
 * @field diagnostics {list of Diagnostic} the reported documentation problems
 */
export def struct FileDoc {
    module as ModuleDoc,
    funcs as list of FuncDoc,
    structs as list of StructDoc,
    enums as list of EnumDoc,
    consts as list of ConstDoc,
    diagnostics as list of Diagnostic
};

# ===== private intermediates =====

def struct RawDoc {
    body as string,
    after as int,
    line as int
};

# A tag's gathered body (inline text plus continuation lines) and the line
# index just past it.
def struct TagBody {
    text as string,
    next as int
};

# tagBody joins a tag's inline `rest` with any following non-tag continuation
# lines (wrapped description prose), so a multi-line @param / @return / @throws
# / @see description is not truncated to its first line. `start` is the line
# after the tag line.
func tagBody(lines as list of string, rest as string, start as int, cnt as int) {
    def parts as list of string init [];
    if (not ($rest == "")) {
        $parts[] = $rest;
    }
    def j as int init $start;
    while ($j < $cnt and not isTag($lines[$j])) {
        def cont as string init strings.trim($lines[$j]);
        if (not ($cont == "")) {
            $parts[] = $cont;
        }
        $j = $j + 1;
    }
    return TagBody{text: strings.join($parts, " "), next: $j};
}
def struct Parsed {
    summary as string,
    description as string,
    params as list of ParamDoc,
    returns as ReturnDoc,
    throws as list of ThrowDoc,
    examples as list of string,
    see as list of string,
    since as string,
    deprecated as string,
    internal as bool,
    author as string,
    version as string,
    license as string,
    note as string,
    isModule as bool
};

# WINDOW is the number of bytes after a doc comment its construct is looked for
# in.
def const WINDOW as int init 4096;
# MAX_STRUCT_BYTES bounds the source read for one struct's fields: past it the
# struct is reported, so a hostile file cannot make every struct read the rest.
def const MAX_STRUCT_BYTES as int init 65536;

# windowEnd is the end of the window of `size` bytes from `from`, backed off a
# trailing continuation byte (0x80..0xBF) so it does not split a UTF-8 sequence.
func windowEnd(b as bytes, from as int, size as int) as int {
    def end as int init $from + $size;
    if ($end >= len($b)) {
        return len($b);
    }
    while ($end > $from and ($b[$end] & 0xC0) == 0x80) {
        $end = $end - 1;
    }
    return $end;
}

# ===== the entry point =====

/**
 * Read Jennifer source and return a FileDoc: the module preamble, one doc per
 * func / struct / const, and any diagnostics (mismatched or orphaned doc
 * comments). It reports; it does not fail on a documentation error.
 * @param source {string} the Jennifer source text to parse
 * @return {FileDoc} the extracted documentation tree
 */
export func parse(source as string) as FileDoc {
    # scanDocs reports byte offsets; the tail window below slices the source as
    # bytes so a multi-byte UTF-8 rune ahead of a doc comment cannot misalign the
    # rune-indexed string ops.
    def sb as bytes init encoding.encode("utf-8", $source);
    def raws as list of RawDoc init scanDocs($source);
    def module as ModuleDoc init ModuleDoc{
        summary: "",
        description: "",
        author: "",
        version: "",
        license: "",
        deprecated: "",
        see: [],
        note: ""
    };
    def funcs as list of FuncDoc init [];
    def structs as list of StructDoc init [];
    def enums as list of EnumDoc init [];
    def consts as list of ConstDoc init [];
    def diags as list of Diagnostic init [];
    # Set once a struct had no closing brace up to the end of the source: that is
    # read once, not again for every struct after it.
    def unclosed as bool init false;

    for (def raw in $raws) {
        def p as Parsed init parseBody($raw.body);
        if ($p.isModule) {
            $module = buildModule($p);
        } elseif ($p.note != "") {
            $diags[] = Diagnostic{
                severity: "warning",
                line: $raw.line,
                message: "@note belongs in the module doc comment (the one with @module)"
            };
        }
        if (not $p.isModule) {
            # Match against a bounded window past the doc comment, not the whole
            # remaining source: a per-block `substring(... len(source))` copy is
            # O(doc-count * file-size). The window clears any construct's head; a
            # struct whose fields run past it reads them from wider ones below.
            def tailEnd as int init windowEnd($sb, $raw.after, WINDOW);
            def window as bytes init $sb[$raw.after..$tailEnd];
            def rawTail as string init encoding.decode("utf-8", $window);
            def tail as string init strings.trimLeft($rawTail);
            # The construct sits after the whitespace trimmed above; advance the
            # reported line past those newlines so it points at the documented
            # construct rather than the comment's closing line. trimLeft strips
            # Unicode whitespace, which can be multi-byte, so the trimmed byte
            # span (not the rune count) bounds the newline scan.
            def trimmedBytes as int init len($window) - len(encoding.encode("utf-8", $tail));
            def line as int init $raw.line + countNewlineBytes($window, 0, $trimmedBytes);
            # Type parameters may follow the name (`func f[T ordered](...)`).
            # The parameter list may hold `func(...)` signature types (one level
            # of parentheses), and a declared return type may follow it.
            def fm as regex.Match init regex.find(
                '^(export\s+)?func\s+([A-Za-z][A-Za-z0-9]*)\s*(?:\[([^\]]*)\]\s*)?' +
                    '\(((?:[^()]|\([^()]*\))*)\)\s*(?:as\s+([^{]*?))?\s*\{',
                $tail);
            def sm as regex.Match init regex.find(
                '^(export\s+)?def\s+struct\s+([A-Za-z][A-Za-z0-9]*)\s*\{',
                $tail);
            def cm as regex.Match init regex.find(
                "^(export\\s+)?def\\s+const\\s+([A-Z][A-Z0-9]*(?:_[A-Z][A-Z0-9]*)*)\\s+as\\s+([A-" +
                    "Za-z][A-Za-z0-9., ()?]*?)\\s+init",
                $tail);
            # An enum's variants (which may carry `{ ... }` payloads) are not
            # tag-documented, so we only match the name - no field cross-check.
            def em as regex.Match init regex.find(
                "^(export\\s+)?def\\s+enum\\s+([A-Za-z][A-Za-z0-9]*)",
                $tail);
            if (not ($fm.start == -1)) {
                $funcs[] = buildFunc(
                    $p,
                    $fm.groups[1],
                    not ($fm.groups[0] == ""),
                    strings.trim($fm.groups[4]),
                    declParts($fm.groups[2]));
                for (def d in crossCheck(
                    "param",
                    $fm.groups[1],
                    $line,
                    $p.params,
                    declNames($fm.groups[3]))) {
                    $diags[] = $d;
                }
            } elseif (not ($sm.start == -1)) {
                def found as Fields init fieldParts($tail[$sm.end..]);
                def size as int init WINDOW;
                while (not $found.closed and not $found.cut and not $unclosed and
                    $tailEnd < len($sb) and $size < MAX_STRUCT_BYTES) {
                    # The struct runs past the window: read it from a wider one.
                    $size = $size * 4;
                    $tailEnd = windowEnd($sb, $raw.after, $size);
                    def wide as string init strings.trimLeft(
                        encoding.decode("utf-8", $sb[$raw.after..$tailEnd]));
                    $found = fieldParts($wide[$sm.end..]);
                }
                if (not $found.closed) {
                    def why as string init "has no closing brace before the next declaration";
                    if (not $found.cut and $tailEnd < len($sb)) {
                        $why = "has no closing brace within {$size} bytes; the fields after them " +
                            "are not read";
                    } elseif (not $found.cut) {
                        $why = "has no closing brace";
                        $unclosed = true;
                    }
                    $diags[] = Diagnostic{
                        severity: "warning",
                        line: $line,
                        message: "struct " + $sm.groups[1] + " " + $why
                    };
                }
                def fields as list of string init $found.parts;
                $structs[] = buildStruct($p, $sm.groups[1], not ($sm.groups[0] == ""), $fields);
                for (def d in crossCheck(
                    "field",
                    $sm.groups[1],
                    $line,
                    $p.params,
                    fieldNames($fields))) {
                    $diags[] = $d;
                }
            } elseif (not ($em.start == -1)) {
                $enums[] = buildEnum($p, $em.groups[1], not ($em.groups[0] == ""));
                # An enum documents its variants in prose, not with `@field` /
                # `@param` / `@return`. A stray one usually means a struct's doc
                # comment was mis-attached to the enum below it (the construct and
                # its doc drifted apart) - flag it rather than silently drop it.
                if (len($p.params) > 0 or not ($p.returns.type == "")) {
                    $diags[] = Diagnostic{
                        severity: "warning",
                        line: $line,
                        message: "enum " + $em.groups[1] +
                            " has @param/@field/@return tags (enums document variants in prose; " +
                            "is a struct's doc mis-attached?)"
                    };
                }
            } elseif (not ($cm.start == -1)) {
                $consts[] = buildConst(
                    $p,
                    $cm.groups[1],
                    not ($cm.groups[0] == ""),
                    strings.trim($cm.groups[2]));
            } else {
                $diags[] = Diagnostic{
                    severity: "warning",
                    line: $line,
                    message: "doc comment precedes no documentable construct (orphaned)"
                };
            }
        }
    }
    return FileDoc{
        module: $module,
        funcs: $funcs,
        structs: $structs,
        enums: $enums,
        consts: $consts,
        diagnostics: $diags
    };
}

# ===== struct builders (Parsed -> the public shapes) =====

# buildFunc takes the returned type from the declaration when the function
# declares one (`func f() as T`), keeping the tag's description.
func buildFunc(
    p as Parsed,
    name as string,
    exported as bool,
    declared as string,
    typeParams as list of string) {
    def returns as ReturnDoc init $p.returns;
    if ($declared != "") {
        $returns.type = $declared;
    }
    return FuncDoc{
        name: $name,
        exported: $exported,
        summary: $p.summary,
        description: $p.description,
        typeParams: $typeParams,
        params: $p.params,
        returns: $returns,
        throws: $p.throws,
        examples: $p.examples,
        since: $p.since,
        deprecated: $p.deprecated,
        see: $p.see,
        internal: $p.internal
    };
}

# buildStruct adds each documented field's declared default (`init ...`) from
# the declaration's fields.
func buildStruct(p as Parsed, name as string, exported as bool, decl as list of string) {
    def declared as map of string to string init {};
    for (def part in $decl) {
        $declared[firstWord($part)] = $part;
    }
    def fields as list of ParamDoc init $p.params;
    for (def k in 0..len($fields)) {
        if (maps.has($declared, $fields[$k].name)) {
            $fields[$k].default = fieldDefault($declared[$fields[$k].name]);
        }
    }
    return StructDoc{
        name: $name,
        exported: $exported,
        summary: $p.summary,
        description: $p.description,
        fields: $fields,
        since: $p.since,
        deprecated: $p.deprecated,
        see: $p.see,
        internal: $p.internal
    };
}

func buildEnum(p as Parsed, name as string, exported as bool) {
    return EnumDoc{
        name: $name,
        exported: $exported,
        summary: $p.summary,
        description: $p.description,
        since: $p.since,
        deprecated: $p.deprecated,
        see: $p.see,
        internal: $p.internal
    };
}

func buildConst(p as Parsed, name as string, exported as bool, ctype as string) {
    return ConstDoc{
        name: $name,
        exported: $exported,
        type: $ctype,
        summary: $p.summary,
        description: $p.description,
        since: $p.since,
        deprecated: $p.deprecated,
        see: $p.see,
        internal: $p.internal
    };
}

func buildModule(p as Parsed) {
    return ModuleDoc{
        summary: $p.summary,
        description: $p.description,
        author: $p.author,
        version: $p.version,
        license: $p.license,
        deprecated: $p.deprecated,
        see: $p.see,
        note: $p.note
    };
}

# ===== comment scanner =====

# scanDocs walks the source and returns each `/** ... */` doc comment with the
# byte offset just past its close and the source line of the construct. It skips
# string literals and `#` line comments, so a `/**` inside a string is not a
# doc comment, and nests `/* */` correctly. A cooked "..." string honours its
# escapes and its `{...}` interpolation slots, whose code may hold strings of
# its own (`"n={count("a\"b", "\"")}"`); a raw '...' string is literal.
# Byte-indexed (the delimiters scanned here are all single ASCII bytes): it jumps
# from one delimiter to the next with `binary.indexOf`, which scans in native
# code, rather than looking at every byte.
func scanDocs(source as string) {
    def b as bytes init encoding.encode("utf-8", $source);
    def n as int init len($b);
    def out as list of RawDoc init [];
    def i as int init 0;
    # The line of offset `at`, advanced as doc comments are found.
    def at as int init 0;
    def line as int init 1;
    # The next `#`, `"`, `'` and `/*` at or after `i` (-1 when there is none),
    # each searched again only once `i` has passed it.
    def nextHash as int init -2;
    def nextCooked as int init -2;
    def nextRaw as int init -2;
    def nextBlock as int init -2;
    while ($i < $n) {
        if ($nextHash != -1 and $nextHash < $i) {
            $nextHash = binary.indexOf($b, HASH, $i);
        }
        if ($nextCooked != -1 and $nextCooked < $i) {
            $nextCooked = binary.indexOf($b, DQUOTE, $i);
        }
        if ($nextRaw != -1 and $nextRaw < $i) {
            $nextRaw = binary.indexOf($b, SQUOTE, $i);
        }
        if ($nextBlock != -1 and $nextBlock < $i) {
            $nextBlock = binary.indexOf($b, BLOCK_OPEN, $i);
        }
        def p as int init earliest(
            earliest($nextHash, $nextCooked),
            earliest($nextRaw, $nextBlock));
        if ($p < 0) {
            break;
        }
        if ($p == $nextHash) {
            $i = binary.indexOf($b, NEWLINE, $p);
            if ($i < 0) {
                $i = $n;
            }
        } elseif ($p == $nextCooked) {
            $i = cookedEnd($b, $n, $p + 1);
        } elseif ($p == $nextRaw) {
            $i = rawEnd($b, $n, $p + 1);
        } else {
            def isDoc as bool init ($p + 2 < $n and $b[$p + 2] == 42 and
                not ($p + 3 < $n and $b[$p + 3] == 47));
            def openLen as int init 2;
            if ($isDoc) {
                $openLen = 3;
            }
            def end as int init blockNestEnd($b, $n, $p, $openLen);
            if ($isDoc) {
                # Slice off the trailing `*/` only when the comment is actually
                # terminated; an unterminated comment ends at EOF, and a blind
                # `-2` would drop the last two characters of the file.
                def bodyEnd as int init $end;
                if ($end - $p >= $openLen + 2 and $b[$end - 2] == 42 and $b[$end - 1] == 47) {
                    $bodyEnd = $end - 2;
                }
                def body as string init encoding.decode("utf-8", $b[$p + $openLen..$bodyEnd]);
                $line = $line + countNewlineBytes($b, $at, $end);
                $at = $end;
                $out[] = RawDoc{body: $body, after: $end, line: $line};
            }
            $i = $end;
        }
    }
    return $out;
}

# earliest is the smaller of two offsets, where -1 means none.
func earliest(a as int, b as int) as int {
    if ($a < 0 or ($b >= 0 and $b < $a)) {
        return $b;
    }
    return $a;
}

# rawEnd returns the offset just past the quote closing a raw '...' string
# whose content starts at `i` (n when it is unterminated).
func rawEnd(b as bytes, n as int, i as int) as int {
    def q as int init binary.indexOf($b, SQUOTE, $i);
    if ($q < 0) {
        return $n;
    }
    return $q + 1;
}

# cookedEnd returns the offset just past the quote closing a cooked "..."
# string whose content starts at `i` (n when it is unterminated). A backslash
# escapes the next byte; an unescaped `{` opens an interpolation slot.
func cookedEnd(b as bytes, n as int, i as int) as int {
    def k as int init $i;
    while ($k < $n) {
        def c as int init $b[$k];
        if ($c == 34) {
            return $k + 1;
        }
        if ($c == 92) {
            $k = $k + 2;
        } elseif ($c == 123) {
            $k = slotEnd($b, $n, $k + 1);
        } else {
            $k = $k + 1;
        }
    }
    return $n;
}

# slotEnd returns the offset just past the `}` closing an interpolation slot
# whose code starts at `i` (n when it is unterminated). The code's own braces
# nest, and its strings are skipped whole, so a quote or brace inside one does
# not end the slot.
func slotEnd(b as bytes, n as int, i as int) as int {
    def k as int init $i;
    def depth as int init 1;
    while ($k < $n) {
        def c as int init $b[$k];
        if ($c == 34) {
            $k = cookedEnd($b, $n, $k + 1);
        } elseif ($c == 39) {
            $k = rawEnd($b, $n, $k + 1);
        } elseif ($c == 123) {
            $depth = $depth + 1;
            $k = $k + 1;
        } elseif ($c == 125) {
            $depth = $depth - 1;
            $k = $k + 1;
            if ($depth == 0) {
                return $k;
            }
        } else {
            $k = $k + 1;
        }
    }
    return $n;
}

# blockNestEnd returns the offset just past the `*/` that closes the block
# comment opened at `start` (openLen 2 for `/*`, 3 for `/**`), honouring nested
# `/* */`. Returns n on an unterminated comment.
func blockNestEnd(b as bytes, n as int, start as int, openLen as int) as int {
    def i as int init $start + $openLen;
    def depth as int init 1;
    # The next `*/`, searched again only once the walk has passed it.
    def close as int init -1;
    while ($i < $n) {
        if ($close < $i) {
            $close = binary.indexOf($b, BLOCK_CLOSE, $i);
        }
        if ($close < 0) {
            return $n;
        }
        # An opener starting before the closer comes first, even one whose `*`
        # is the closer's (`/*/`), as a left-to-right scan meets it.
        def open as int init binary.indexOf($b, BLOCK_OPEN, $i, $close + 1);
        if ($open >= 0) {
            $depth = $depth + 1;
            $i = $open + 2;
        } else {
            $depth = $depth - 1;
            $i = $close + 2;
            if ($depth == 0) {
                return $i;
            }
        }
    }
    return $n;
}

# countNewlineBytes counts the `\n` bytes within `b[lo..hi)`.
func countNewlineBytes(b as bytes, lo as int, hi as int) {
    def cnt as int init 0;
    def k as int init binary.indexOf($b, NEWLINE, $lo, $hi);
    while ($k >= 0) {
        $cnt = $cnt + 1;
        $k = binary.indexOf($b, NEWLINE, $k + 1, $hi);
    }
    return $cnt;
}

# ===== body / tag parser =====

# parseBody turns a doc comment body into a Parsed: summary (first line),
# description (up to the first tag), and the typed tag collections.
func parseBody(body as string) {
    def norm as string init strings.replace($body, "\r", "");
    def rawLines as list of string init strings.split($norm, "\n");
    def lines as list of string init [];
    for (def ln in $rawLines) {
        $lines[] = cleanLine($ln);
    }

    def summary as string init "";
    def descLines as list of string init [];
    def params as list of ParamDoc init [];
    def throws as list of ThrowDoc init [];
    def examples as list of string init [];
    def see as list of string init [];
    def returns as ReturnDoc init ReturnDoc{type: "", description: ""};
    def since as string init "";
    def deprecated as string init "";
    def author as string init "";
    def version as string init "";
    def license as string init "";
    def note as string init "";
    def internal as bool init false;
    def isModule as bool init false;

    def cnt as int init len($lines);
    def i as int init 0;
    while ($i < $cnt and $lines[$i] == "") {
        $i = $i + 1;
    }
    # The summary is the first paragraph - consecutive non-blank, non-tag lines joined
    # with a space - not just the first line, so a wrapped opening sentence stays whole
    # instead of splitting at the source line break (which rendered a module / function
    # intro as a broken line-1 paragraph plus a separate rest-paragraph). The
    # description is the remaining paragraphs, after the blank line that ends the
    # summary (internal blank lines are kept, so multi-paragraph descriptions survive).
    def sumLines as list of string init [];
    while ($i < $cnt and $lines[$i] != "" and not isTag($lines[$i])) {
        $sumLines[] = $lines[$i];
        $i = $i + 1;
    }
    $summary = strings.join($sumLines, " ");
    while ($i < $cnt and $lines[$i] == "") {
        $i = $i + 1;
    }
    while ($i < $cnt and not isTag($lines[$i])) {
        $descLines[] = $lines[$i];
        $i = $i + 1;
    }
    while ($i < $cnt) {
        def line as string init $lines[$i];
        if (not isTag($line)) {
            $i = $i + 1;
        } else {
            def tm as regex.Match init regex.find("^@([A-Za-z]+)\\s*(.*)$", $line);
            if ($tm.start == -1) {
                $i = $i + 1;
            } else {
                def tag as string init $tm.groups[0];
                def rest as string init $tm.groups[1];
                match ($tag) {
                    when "param", "field" {
                        def tb as TagBody init tagBody($lines, $rest, $i + 1, $cnt);
                        $params[] = parseParam($tb.text);
                        $i = $tb.next;
                    }
                    when "return", "returns" {
                        def tb as TagBody init tagBody($lines, $rest, $i + 1, $cnt);
                        $returns = parseTyped($tb.text);
                        $i = $tb.next;
                    }
                    when "throws" {
                        def tb as TagBody init tagBody($lines, $rest, $i + 1, $cnt);
                        def t as ReturnDoc init parseTyped($tb.text);
                        $throws[] = ThrowDoc{type: $t.type, description: $t.description};
                        $i = $tb.next;
                    }
                    when "example" {
                        def exLines as list of string init [];
                        if (not ($rest == "")) {
                            $exLines[] = $rest;
                        }
                        def j as int init $i + 1;
                        while ($j < $cnt and not isTag($lines[$j])) {
                            $exLines[] = $lines[$j];
                            $j = $j + 1;
                        }
                        $examples[] = strings.trimRight(strings.join($exLines, "\n"));
                        $i = $j;
                    }
                    when "since" {
                        def tb as TagBody init tagBody($lines, $rest, $i + 1, $cnt);
                        $since = $tb.text;
                        $i = $tb.next;
                    }
                    when "deprecated" {
                        def tb as TagBody init tagBody($lines, $rest, $i + 1, $cnt);
                        $deprecated = $tb.text;
                        if ($tb.text == "") {
                            $deprecated = "deprecated";
                        }
                        $i = $tb.next;
                    }
                    when "see" {
                        def tb as TagBody init tagBody($lines, $rest, $i + 1, $cnt);
                        $see[] = $tb.text;
                        $i = $tb.next;
                    }
                    when "internal" {
                        $internal = true;
                        $i = $i + 1;
                    }
                    when "module" {
                        $isModule = true;
                        $i = $i + 1;
                    }
                    when "author" {
                        def tb as TagBody init tagBody($lines, $rest, $i + 1, $cnt);
                        $author = $tb.text;
                        $i = $tb.next;
                    }
                    when "version" {
                        def tb as TagBody init tagBody($lines, $rest, $i + 1, $cnt);
                        $version = $tb.text;
                        $i = $tb.next;
                    }
                    when "license" {
                        def tb as TagBody init tagBody($lines, $rest, $i + 1, $cnt);
                        $license = $tb.text;
                        $i = $tb.next;
                    }
                    when "note" {
                        def tb as TagBody init tagBody($lines, $rest, $i + 1, $cnt);
                        $note = $tb.text;
                        $i = $tb.next;
                    }
                    else { $i = $i + 1; }
                }
            }
        }
    }
    return Parsed{
        summary: $summary,
        description: strings.trim(strings.join($descLines, "\n")),
        params: $params,
        returns: $returns,
        throws: $throws,
        examples: $examples,
        see: $see,
        since: $since,
        deprecated: $deprecated,
        internal: $internal,
        author: $author,
        version: $version,
        license: $license,
        note: $note,
        isModule: $isModule
    };
}

# cleanLine strips a line's leading doc decoration (optional whitespace + `*` +
# one space) and trailing whitespace. Hand-rolled so a per-line regex is not run
# over every line of every doc comment.
func cleanLine(line as string) {
    # Byte-indexed: the decoration stripped here (spaces, tabs, an optional `*`)
    # is all ASCII, so scanning bytes avoids building a per-rune list of every
    # doc line. The trim boundaries land on ASCII (rune) boundaries, so the
    # sliced remainder stays valid UTF-8.
    def b as bytes init encoding.encode("utf-8", $line);
    def n as int init len($b);
    def i as int init 0;
    while ($i < $n and ($b[$i] == 32 or $b[$i] == 9)) {
        $i = $i + 1;
    }
    if ($i < $n and $b[$i] == 42) {
        $i = $i + 1;
        if ($i < $n and ($b[$i] == 32 or $b[$i] == 9)) {
            $i = $i + 1;
        }
    }
    def j as int init $n - 1;
    while ($j >= $i and ($b[$j] == 32 or $b[$j] == 9)) {
        $j = $j - 1;
    }
    return encoding.decode("utf-8", $b[$i..$j + 1]);
}

func isTag(line as string) {
    return strings.startsWith($line, "@");
}

# parseParam parses `name {type} desc`, `name? {type} desc` for an optional
# parameter or `...name {type} desc` for a variadic one. Without a `{type}` the type stays empty and the text is kept.
func parseParam(rest as string) {
    def m as regex.Match init regex.find(
        '^((?:\.\.\.)?[A-Za-z][A-Za-z0-9]*\??)\s+\{([^}]*)\}\s*(.*)$',
        $rest);
    if ($m.start == -1) {
        def word as string init firstWord($rest);
        return ParamDoc{
            name: bareName($word),
            type: "",
            description: strings.trim(strings.trim($rest)[len($word)..]),
            default: "",
            optional: strings.endsWith($word, "?"),
            variadic: strings.startsWith($word, "...")
        };
    }
    return ParamDoc{
        name: bareName($m.groups[0]),
        type: strings.trim($m.groups[1]),
        description: strings.trim($m.groups[2]),
        default: "",
        optional: strings.endsWith($m.groups[0], "?"),
        variadic: strings.startsWith($m.groups[0], "...")
    };
}

# bareName drops the `?` of an optional parameter and the `...` of a variadic one.
func bareName(word as string) as string {
    if (strings.startsWith($word, "...")) {
        return $word[3..];
    }
    if (strings.endsWith($word, "?")) {
        return $word[0..len($word) - 1];
    }
    return $word;
}

func paramKind(optional as bool, variadic as bool) as string {
    if ($optional) {
        return "optional";
    }
    if ($variadic) {
        return "variadic";
    }
    return "required";
}

# parseTyped parses `{type} desc` (for @return / @throws).
func parseTyped(rest as string) {
    def m as regex.Match init regex.find('^\{([^}]*)\}\s*(.*)$', $rest);
    if ($m.start == -1) {
        return ReturnDoc{type: "", description: strings.trim($rest)};
    }
    return ReturnDoc{type: strings.trim($m.groups[0]), description: strings.trim($m.groups[1])};
}

# topLevelParts splits s on the commas outside parentheses.
func topLevelParts(s as string) {
    def out as list of string init [];
    def depth as int init 0;
    def start as int init 0;
    def chars as list of string init strings.chars($s);
    for (def k in 0..len($chars)) {
        def c as string init $chars[$k];
        if ($c == "(") {
            $depth = $depth + 1;
        } elseif ($c == ")") {
            $depth = $depth - 1;
        } elseif ($c == "," and $depth == 0) {
            $out[] = strings.join($chars[$start..$k], "");
            $start = $k + 1;
        }
    }
    $out[] = strings.join($chars[$start..len($chars)], "");
    return $out;
}

func firstWord(s as string) {
    def t as string init strings.trim($s);
    if ($t == "") {
        return "";
    }
    return strings.split($t, " ")[0];
}

# stripComments drops the `#` line comments and `/* */` block comments a
# multi-line field or parameter list may carry, so their words are not taken
# for names.
func stripComments(sig as string) as string {
    if (not strings.contains($sig, "#") and not strings.contains($sig, "/*")) {
        return $sig;
    }
    return regex.replace('#[^\n]*|/\*(?s:.)*?\*/', $sig, " ");
}

# Fields is a struct body's field declarations; `closed` is false when the
# source ended before the closing brace, `cut` true when another declaration
# starts before it.
def struct Fields {
    parts as list of string,
    closed as bool,
    cut as bool
};

# FIELD_TOKEN is what matters between a struct's braces: a string, a comment
# (either may be cut off by the end of the text), a bracket, a comma, or a word
# no field declaration holds.
def const FIELD_TOKEN as string init '"(?:[^"\\]|\\(?s:.)?)*(?:"|$)|' + "'[^']*(?:'|$)|" +
    '#[^\n]*|/\*(?s:.)*?(?:\*/|$)|[(){}\[\],]|' +
    '\b(?:def\s+struct|def|export|import)\b';

# fieldParts splits a struct body, the source after its `{`, into its field
# declarations up to the closing `}` ("level as int init 6"), comments
# dropped. A default may hold brackets, braces, strings and commas of its own
# (`init ["a", "b"]`, `init Inner{name: "}"}`), so only a comma or brace
# outside all of them counts. A declaration that can only stand at the top level
# ends the body: its closing brace is missing.
func fieldParts(body as string) as Fields {
    def out as list of string init [];
    def closed as bool init false;
    def cut as bool init false;
    def cur as list of string init [];
    def from as int init 0; # the text up to here is in cur or dropped
    def depth as int init 0;
    for (def m in regex.findAll(FIELD_TOKEN, $body)) {
        def t as string init $m.text;
        if ($t == "(" or $t == "[" or $t == '{') {
            $depth = $depth + 1;
        } elseif ($t == ")" or $t == "]" or $t == '}') {
            if ($depth == 0) {
                $closed = true;
                $cur[] = $body[$from..$m.start];
                break;
            }
            $depth = $depth - 1;
        } elseif ($t == ",") {
            if ($depth == 0) {
                $cur[] = $body[$from..$m.start];
                $out[] = strings.trim(strings.join($cur, ""));
                $cur = [];
                $from = $m.end;
            }
        } elseif (strings.startsWith($t, "#") or strings.startsWith($t, "/*")) {
            $cur[] = $body[$from..$m.start];
            $from = $m.end;
        } elseif (not strings.startsWith($t, "\"") and not strings.startsWith($t, "'")) {
            # A lone `def` may stand in a function literal, and a word at the
            # end of the text may be the start of a longer one.
            if (($depth == 0 or $t != "def") and $m.end < len($body)) {
                $cut = true;
                $cur[] = $body[$from..$m.start];
                break;
            }
        }
    }
    if (not $closed and not $cut) {
        $cur[] = $body[$from..];
    }
    def last as string init strings.trim(strings.join($cur, ""));
    if ($last != "") {
        $out[] = $last;
    }
    return Fields{parts: $out, closed: $closed, cut: $cut};
}

# fieldNames is the declared name of each field declaration.
func fieldNames(parts as list of string) as list of string {
    def out as list of string init [];
    for (def part in $parts) {
        $out[] = firstWord($part);
    }
    return $out;
}

# fieldDefault is a field declaration's default, the source after ` init `
# ("" when it has none). The type before it never contains the word.
func fieldDefault(part as string) as string {
    def m as regex.Match init regex.find('\sinit\s+((?s:.)*)$', $part);
    if ($m.start == -1) {
        return "";
    }
    return strings.trim(regex.replace('\s*\n\s*', $m.groups[0], " "));
}

# declParts splits a parameter / field signature or a list of type parameters
# ("a as int, b as string") into its declarations, trimmed. Only commas outside
# parentheses separate: a `func(int, string)` signature type carries its own.
func declParts(sig as string) as list of string {
    def out as list of string init [];
    def trimmed as string init strings.trim(stripComments($sig));
    if ($trimmed == "") {
        return $out;
    }
    for (def part in topLevelParts($trimmed)) {
        def pt as string init strings.trim($part);
        if ($pt != "") {
            $out[] = $pt;
        }
    }
    return $out;
}

# declNames is the declared names (["a", "b"]) of a signature's declarations.
func declNames(sig as string) as list of string {
    def out as list of string init [];
    for (def part in declParts($sig)) {
        $out[] = firstWord($part);
    }
    return $out;
}

# crossCheck matches documented names against the real declaration, producing a
# Diagnostic for each documented name that is not real and each real name that
# is undocumented.
func crossCheck(
    kind as string,
    cname as string,
    line as int,
    docParams as list of ParamDoc,
    realNames as list of string) {
    def diags as list of Diagnostic init [];
    def documented as map of string to bool init {};
    for (def d in $docParams) {
        $documented[$d.name] = true;
    }
    # A declared `opts?` is an optional parameter and `...xs` a variadic one:
    # the tag must say the same, `@param opts? {T}`, `@param ...xs {list of T}`.
    def bare as list of string init [];
    def firstAt as map of string to int init {};
    for (def rn in $realNames) {
        def name as string init bareName($rn);
        if (not maps.has($firstAt, $name)) {
            $firstAt[$name] = len($bare);
        }
        $bare[] = $name;
    }
    for (def d in $docParams) {
        if (not maps.has($firstAt, $d.name)) {
            continue;
        }
        def at as int init $firstAt[$d.name];
        def said as string init paramKind($d.optional, $d.variadic);
        def decl as string init paramKind(
            strings.endsWith($realNames[$at], "?"),
            strings.startsWith($realNames[$at], "..."));
        if ($said != $decl) {
            $diags[] = Diagnostic{
                severity: "warning",
                line: $line,
                message: "@" + $kind + " \"" + $d.name + "\" of " + $cname + " is tagged " + $said +
                    " but declared " + $decl
            };
        }
    }
    for (def d in $docParams) {
        def dn as string init $d.name;
        if (not maps.has($firstAt, $dn)) {
            $diags[] = Diagnostic{
                severity: "warning",
                line: $line,
                message: "@" + $kind + " \"" + $dn + "\" is not a " + $kind + " of " + $cname
            };
        }
    }
    for (def rn in $bare) {
        if (not maps.has($documented, $rn)) {
            $diags[] = Diagnostic{
                severity: "warning",
                line: $line,
                message: $kind + " \"" + $rn + "\" of " + $cname + " has no @" + $kind
            };
        }
    }
    return $diags;
}
